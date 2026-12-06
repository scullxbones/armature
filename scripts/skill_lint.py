#!/usr/bin/env python3

import os
import re
import shlex
import subprocess
import sys
from pathlib import Path

_COMPOUND_OPS = {";", "&&", "||", "|"}
_REDIRECT_OPS = {">", ">>", "<"}


MANDATORY_FLAGS = {
    "claim": ["--worktree"],
    "transition": ["--to"],
    "dag-transition": ["--issue"],
    "assign": ["--worker"],
    "accept-citation": ["--rationale"],
    "source-link": ["--source-id"],
    "decompose-revert": ["--plan"],
    "dag-apply": ["--plan"],
    "dag-context": [],
    "dag-revert": ["--plan"],
    "dag-summary": [],
    "link": ["--source", "--dep"],
    "unlink": ["--source", "--dep"],
    "decision": ["--topic", "--choice"],
    "merged": ["--issue"],
    "land": ["--pr"],
    "promotion-stop clear": ["--issue", "--msg"],
    "create": ["--title"],
    "context-history": ["--issue"],
    "reparent": ["--issue", "--parent"],
    "apply": ["--plan"],
    "context": [],
    "revert": ["--plan"],
    "summary": [],
    "dag apply": ["--plan"],
    "dag context": [],
    "dag revert": ["--plan"],
    "dag transition": ["--issue"],
    "transition dag": ["--issue"],
    "dag summary": [],
    "sources accept-citation": ["--rationale"],
    "sources link": ["--source-id"],
    "sources add": ["--url", "--type"],
    "quarantine": ["--log", "--line"],
    "doctor quarantine": ["--log", "--line"],
    "snapshot": ["--output"],
    "ops-backup snapshot": ["--output"],
    "restore-plan": ["--from"],
    "ops-backup restore-plan": ["--from"],
}

ARM_BIN = os.environ.get("ARM_BIN", "arm")

PERSISTENT_BOOL_FLAGS = {"--debug", "--non-interactive", "--help", "-h"}
PERSISTENT_VALUE_FLAGS = {"--format", "--repo"}


CANONICAL_DOCS = (
    "README.md",
    "docs/getting-started.md",
    "docs/use-cases.md",
    "docs/commands.md",
    "docs/harness-hook.md",
    "docs/sensitive-environments.md",
    "docs/design/architecture.md",
    "docs/design/roles.md",
)


def find_lint_files(root_dir):
    """Find shipped skills and canonical public documentation to lint.

    Documentation is intentionally an allowlist: historical and archived
    material records old CLI surfaces and is not presented as copyable current
    workflow guidance.
    """
    skills_dir = Path(root_dir) / "internal" / "skillsembed" / "skills"
    lint_files = []
    if skills_dir.exists():
        lint_files.extend(path for path in skills_dir.rglob("*.md") if path.is_file())

    agents_skills = Path(root_dir) / ".agents" / "skills"
    if agents_skills.exists():
        lint_files.extend(path for path in agents_skills.rglob("*.md") if path.is_file())

    root = Path(root_dir)
    lint_files.extend(path for relative_path in CANONICAL_DOCS
                      if (path := root / relative_path).is_file())
    return sorted(lint_files)


FENCE_RE = re.compile(r"^\s*```(\w*)\s*$")


def extract_code_blocks(content):
    """Extract fenced code blocks whose language is bash, sh, or unspecified.

    Walks the file line by line rather than using a single regex, because a
    regex like ``` ```(?:bash|sh)?\\n(.*?)\\n``` ``` mis-pairs fences: a
    non-bash fenced block (e.g. ```json) earlier in the file doesn't match at
    its own opening fence (its language token isn't bash/sh/empty), so the
    regex engine instead matches starting at that block's *closing* fence
    (read as an opening fence with an empty language token), swallowing the
    next block's real opening fence as content. That silently drops bash
    blocks that follow a non-bash block from extraction.
    """
    blocks = []
    lines = content.split("\n")
    in_block = False
    block_lang = None
    current_lines = []

    for line in lines:
        if not in_block:
            m = FENCE_RE.match(line)
            if m:
                in_block = True
                block_lang = m.group(1)
                current_lines = []
        else:
            if line.strip() == "```":
                if block_lang in ("", "bash", "sh"):
                    blocks.append("\n".join(current_lines))
                in_block = False
                block_lang = None
                current_lines = []
            else:
                current_lines.append(line)

    return blocks


def join_continued_lines(code_block):
    return re.sub(r"\\\n[ \t]*", " ", code_block)


def tokenize_shell_line(line):
    """Tokenize a shell line quote-awarely, keeping operators as tokens.

    Returns None if the line contains unterminated quoting shlex can't
    tokenize (rather than raising). Callers must fail that line. Skipping
    it green-lights a fence the shell would not run.
    """
    lexer = shlex.shlex(line, posix=True, punctuation_chars=True)
    lexer.whitespace_split = True
    lexer.commenters = "#"
    try:
        return list(lexer)
    except ValueError:
        return None


def _split_on_compound_ops(tokens):
    groups = [[]]
    for tok in tokens:
        if tok in _COMPOUND_OPS:
            groups.append([])
        else:
            groups[-1].append(tok)
    return [g for g in groups if g]


def _find_arm_invocation(tokens):
    """Find where an `arm` invocation starts within a token group.

    Returns the sub-list of tokens starting at `arm`, or None if this group
    isn't an arm invocation (a bare command, e.g. `arm claim ...`) or a
    command substitution / prefix-assignment invocation (e.g.
    `FILES=$(arm ready ...)`).
    """
    if not tokens:
        return None

    if tokens[0] == "arm":
        return list(tokens)

    # Look for `$( arm ...` — a command substitution or prefix-assignment
    # invocation. Require the token immediately before `arm` to be `(` and
    # the token before that to end in `$`, so a bare word that happens to
    # equal "arm" mid-sentence isn't mistaken for an invocation.
    for i, tok in enumerate(tokens):
        if tok != "arm" or i < 2:
            continue
        if tokens[i - 1] == "(" and tokens[i - 2].endswith("$"):
            command_tokens = tokens[i:]
            while command_tokens and command_tokens[-1] == ")":
                command_tokens = command_tokens[:-1]
            return command_tokens

    return None


def strip_redirects(tokens):
    """Drop redirection operator tokens and their target token.

    Operates on already-tokenized input rather than the raw string, so a
    redirect target like `<old-path>` (three tokens: `<`, `old-path`, `>`)
    can't be mistaken for a redirect immediately followed by another
    redirect — each `_REDIRECT_OPS` token consumes exactly the one token
    after it.
    """
    result = []
    skip_next = False
    for tok in tokens:
        if skip_next:
            skip_next = False
            continue
        if tok in _REDIRECT_OPS:
            skip_next = True
            continue
        result.append(tok)
    return result


_SHELL_SPECIAL_RE = re.compile(r"[\s;&|<>'\"$()#]")


def display_join(tokens):
    """Rejoin tokens into a string that re-tokenizes back to the same tokens.

    A plain `" ".join` would corrupt a token that itself contains whitespace
    or a shell operator character (e.g. a quoted argument value like
    "a;b" or "contains --not-a-real-flag inside a string") by letting it
    re-split or be mistaken for an operator on a later tokenize_shell_line()
    pass. Any token containing such a character is re-quoted; plain operator
    tokens (`>`, `<`, `;`, ...) and ordinary words contain none of these
    characters as a *whole token* match target (they're single/short
    multi-char operators, not embedded inside a longer word) so they round
    trip as bare tokens and remain recognizable operators on re-tokenization.
    """
    parts = []
    for tok in tokens:
        if tok in _COMPOUND_OPS or tok in _REDIRECT_OPS:
            parts.append(tok)
        elif _SHELL_SPECIAL_RE.search(tok):
            parts.append("'" + tok.replace("'", "'\\''") + "'")
        else:
            parts.append(tok)
    return " ".join(parts)


def has_angle_bracket_placeholder(tokens):
    """Detect a `<placeholder>` synopsis token sequence.

    An unquoted `<name>` span tokenizes (via shlex punctuation_chars) as
    three adjacent tokens: `<`, `name`, `>`. That is also, not coincidentally,
    exactly the shell shape of "redirect stdin from a file named `name`,
    then open an ambiguous empty output redirect" — never a sensible real
    command. Must run on the pre-redirect-strip token list.
    """
    for i in range(len(tokens) - 2):
        if tokens[i] == "<" and tokens[i + 2] == ">":
            return True
    return False


def heredoc_words(line):
    """Return (word, strip_tabs) for each unquoted here-document operator on line."""
    words = []
    quote = None
    i = 0
    while i < len(line):
        c = line[i]
        if quote:
            if c == quote and (quote == "'" or i == 0 or line[i - 1] != "\\"):
                quote = None
            i += 1
            continue
        if c in "'\"":
            quote = c
            i += 1
            continue
        if line.startswith("<<", i):
            j = i + 2
            strip_tabs = False
            if j < len(line) and line[j] == "-":
                strip_tabs = True
                j += 1
            while j < len(line) and line[j] in " \t":
                j += 1
            q = None
            if j < len(line) and line[j] in "'\"":
                q = line[j]
                j += 1
            start = j
            while j < len(line) and (line[j].isalnum() or line[j] == "_"):
                j += 1
            if j > start and (q is None or (j < len(line) and line[j] == q)):
                words.append((line[start:j], strip_tabs))
                i = j + (1 if q else 0)
                continue
        i += 1
    return words


def strip_heredoc_bodies(text):
    """Drop here-document payloads. An unclosed operator leaves the line in place."""
    lines = text.split("\n")
    out = []
    i = 0
    n = len(lines)
    while i < n:
        words = heredoc_words(lines[i])
        if not words:
            out.append(lines[i])
            i += 1
            continue
        j = i + 1
        closed = True
        for word, strip_tabs in words:
            while j < n:
                check = lines[j].lstrip("\t") if strip_tabs else lines[j]
                j += 1
                if check == word:
                    break
            else:
                closed = False
                break
        if not closed:
            out.append(lines[i])
            i += 1
            continue
        out.append(lines[i])
        j = i + 1
        for word, strip_tabs in words:
            while j < n:
                body = lines[j]
                check = body.lstrip("\t") if strip_tabs else body
                j += 1
                if check == word:
                    out.append(body)
                    break
        i = j
    return "\n".join(out)


def logical_shell_lines(code_block):
    """Group physical lines into shell lines, joining while a quote stays open.

    A line shlex cannot tokenize is returned by itself so the caller can fail
    it. Prose without an `arm` token is not a command and is omitted.
    Here-document bodies are payload, not commands.
    """
    pending = []
    out = []
    for line in join_continued_lines(strip_heredoc_bodies(code_block)).split("\n"):
        if pending:
            pending.append(line)
            joined = " ".join(part.strip() for part in pending)
            if tokenize_shell_line(joined) is not None:
                out.append(joined)
                pending = []
            continue
        stripped = line.strip()
        if not stripped or stripped.startswith("#"):
            continue
        if tokenize_shell_line(stripped) is not None:
            out.append(stripped)
            continue
        if not re.search(r"\barm\b", stripped):
            # An apostrophe in prose is not an arm example.
            continue
        pending = [stripped]
    if pending:
        out.append(" ".join(part.strip() for part in pending))
    return out


def untokenized_shell_lines(code_block):
    bad = []
    for line in logical_shell_lines(code_block):
        if tokenize_shell_line(line) is None:
            bad.append(line)
    return bad


def extract_arm_commands(code_block):
    commands = []
    for line in logical_shell_lines(code_block):
        tokens = tokenize_shell_line(line)
        if tokens is None:
            continue

        for group in _split_on_compound_ops(tokens):
            arm_tokens = _find_arm_invocation(group)
            if arm_tokens is None:
                continue
            commands.append(display_join(arm_tokens))

    return commands


def get_valid_subcommands():
    try:
        result = subprocess.run(
            [ARM_BIN, "--help"],
            capture_output=True,
            text=True,
            timeout=5
        )

        if result.returncode != 0:
            print(f"ERROR: Failed to get arm help: {result.stderr}", file=sys.stderr)
            return None

        subcommands = set()
        lines = result.stdout.split("\n")
        in_command_section = False

        for line in lines:
            if line.endswith("Commands:"):
                in_command_section = True
                continue

            if in_command_section:
                if line.strip() == "":
                    continue
                if line.startswith("  "):
                    parts = line.strip().split()
                    if parts:
                        subcommands.add(parts[0])
                elif not line.startswith(" "):
                    in_command_section = False

        return subcommands
    except Exception as e:
        print(f"ERROR: Failed to get valid subcommands: {e}", file=sys.stderr)
        return None


def get_subcommand_help(subcommands):
    try:
        cmd = [ARM_BIN] + subcommands + ["--help"]
        result = subprocess.run(
            cmd,
            capture_output=True,
            text=True,
            timeout=5
        )
        if result.returncode == 0:
            return result.stdout
        return None
    except Exception:
        return None


def extract_valid_flags_from_help(help_text):
    if not help_text:
        return set()

    flags = set()
    lines = help_text.split("\n")

    for line in lines:
        if not line.startswith("  "):
            continue

        line_stripped = line.lstrip()

        if line_stripped.startswith("--"):
            parts = line_stripped.split()
            if parts:
                flag = parts[0]
                flag = flag.rstrip(",")
                if flag.startswith("--"):
                    flags.add(flag)
        elif line_stripped.startswith("-") and not line_stripped.startswith("--"):
            parts = line_stripped.split(",")
            for part in parts:
                part = part.strip().split()[0]
                if part.startswith("-"):
                    flags.add(part)

    return flags


def strip_persistent_prefix(tokens):
    if not tokens:
        return tokens
    i = 0
    if tokens[0] == "arm":
        i = 1
    while i < len(tokens):
        tok = tokens[i]
        name = tok.split("=", 1)[0]
        if name in PERSISTENT_BOOL_FLAGS:
            i += 1
            continue
        if name in PERSISTENT_VALUE_FLAGS:
            if "=" in tok:
                i += 1
            elif i + 1 < len(tokens):
                i += 2
            else:
                i += 1
            continue
        break
    return tokens[i:]


def has_unquoted_bracketed_synopsis(command):
    """Detect `[optional]` synopsis notation outside quoted strings.

    Quoted JSON (e.g. `--acceptance '[{"type":"test_passes"}]'`) is a real
    argument, not a synopsis placeholder.
    """
    stripped = re.sub(r"'[^']*'", "", command)
    stripped = re.sub(r'"[^"]*"', "", stripped)
    return re.search(r"\[[^\]\n]+\]", stripped) is not None


def parse_command_line(tokens):
    """Split already-tokenized command tokens into subcommands and arguments.

    Example: ["claim", "TASK-01", "--worktree", "/tmp/wt"]
    Returns: (["claim"], ["TASK-01", "--worktree", "/tmp/wt"])

    For nested commands:
    ["sources", "add", "--url", "PATH"]
    Returns: (["sources", "add"], ["--url", "PATH"])

    `tokens` is expected to already have the leading "arm" and any
    redirection tokens/targets removed, and to come from quote-aware
    tokenization (tokenize_shell_line), so no hand-rolled quote tracking is
    needed here.
    """
    subcommands = []
    args = []
    started_args = False

    for tok in tokens:
        if not started_args and not (tok.startswith("-") or tok.startswith("$")):
            subcommands.append(tok)
        else:
            started_args = True
            args.append(tok)

    return subcommands, args


def extract_flags(args):
    """Extract flags from command arguments.

    Returns a set of flag names (without values).
    Example: ["TASK-01", "--worktree", "/tmp/wt"] -> {"--worktree"}

    A bare "-" is the documented stdin-sentinel positional argument (e.g.
    `arm review record --assessment -`), not a flag. A bare "--"
    end-of-options marker means every token after it is positional, so flag
    scanning stops there.
    """
    flags = set()
    stopped = False
    for arg in args:
        if stopped:
            continue
        if arg == "--":
            stopped = True
            continue
        if arg == "-":
            continue
        if arg.startswith("--"):
            flag_name = arg.split("=")[0]
            flags.add(flag_name)
        elif arg.startswith("-") and not arg[1:].replace("-", "").isdigit():
            flags.add(arg)
    return flags


def validate_command(arm_command, valid_subcommands, valid_flags_cache=None):
    if valid_flags_cache is None:
        valid_flags_cache = {}

    tokens = tokenize_shell_line(arm_command)
    if tokens is None:
        return False, f"Could not parse command (unterminated quoting) in: {arm_command}"

    # Square brackets in a command synopsis describe an optional argument to
    # the reader; a shell passes them literally. Shipped skill examples are
    # intended to be copyable, so reject this documentation notation rather
    # than silently accepting a command that will not run as shown. No
    # leading-whitespace requirement (unlike the old regex) so a fused
    # flag+bracket token like "--ttl[=N]" is also caught, and the span may
    # cross a token boundary (e.g. "[--ttl 120]" tokenizes as "[--ttl" and
    # "120]"), so this scans the whole command string rather than per-token.
    if has_unquoted_bracketed_synopsis(arm_command):
        return False, f"Command uses bracketed synopsis syntax in: {arm_command}"

    # Angle-bracket placeholders (e.g. "<old-path>") must be checked before
    # redirect-stripping, which would otherwise discard the very tokens that
    # make this a placeholder rather than a real redirect.
    if has_angle_bracket_placeholder(tokens):
        return False, f"Command uses angle-bracket synopsis syntax in: {arm_command}"

    tokens = strip_redirects(tokens)

    command_tokens = strip_persistent_prefix(tokens)

    # `--worktree` takes an optional value: bare for the canonical
    # `.worktrees/<issue-id>` path, or with an explicit path for a
    # caller-selected worktree. Both spellings are current guidance.
    # `claim --from` still requires a nonempty source and an explicit
    # new destination when `--worktree` is also present.
    def has_flag_value(flag):
        return any(
            token.startswith(flag + "=") and len(token) > len(flag) + 1
            or token == flag
            and index + 1 < len(command_tokens)
            and command_tokens[index + 1]
            and not command_tokens[index + 1].startswith("-")
            for index, token in enumerate(command_tokens)
        )

    is_claim = bool(command_tokens) and command_tokens[0] == "claim"
    has_from = any(token == "--from" or token.startswith("--from=") for token in command_tokens)
    from_value = has_flag_value("--from")
    worktree_value = has_flag_value("--worktree")
    has_worktree = any(
        token == "--worktree" or token.startswith("--worktree=") for token in command_tokens
    )
    if is_claim and has_from and not from_value:
        return False, f"claim --from requires a nonempty --from source in: {arm_command}"
    if is_claim and has_from and has_worktree and not worktree_value:
        return False, f"claim --from requires an explicit --worktree <new-path> in: {arm_command}"

    subcommands, args = parse_command_line(command_tokens)

    if not subcommands:
        return False, f"Invalid arm command syntax: {arm_command}"

    first_cmd = subcommands[0]
    if first_cmd not in valid_subcommands:
        return False, f"Unknown subcommand '{first_cmd}' in: {arm_command}"

    mandatory_key = first_cmd
    for prefix_len in range(len(subcommands), 0, -1):
        candidate = " ".join(subcommands[:prefix_len])
        if candidate in MANDATORY_FLAGS:
            mandatory_key = candidate
            break
    if mandatory_key in MANDATORY_FLAGS:
        flags = extract_flags(args)
        bypass_flags = {"--example", "--schema"}
        if not (flags & bypass_flags):
            missing_flags = []
            for mandatory_flag in MANDATORY_FLAGS[mandatory_key]:
                if mandatory_flag not in flags:
                    missing_flags.append(mandatory_flag)

            if missing_flags:
                return False, f"Command '{first_cmd}' missing mandatory flags: {', '.join(missing_flags)} in: {arm_command}"

    cache_key = " ".join(subcommands) if subcommands else ""

    if cache_key and cache_key not in valid_flags_cache:
        help_text = get_subcommand_help(subcommands)
        valid_flags_cache[cache_key] = extract_valid_flags_from_help(help_text)

    if cache_key in valid_flags_cache:
        valid_flags = valid_flags_cache[cache_key]
        if not valid_flags:
            cmd_name = " ".join(subcommands)
            return False, f"Could not determine valid flags for '{cmd_name}' (help text unavailable) in: {arm_command}"

        used_flags = extract_flags(args)
        invalid_flags = []

        for flag in used_flags:
            if not flag.startswith("-"):
                continue

            flag_name = flag.split("=")[0]

            global_flags = {"--debug", "--format", "--non-interactive", "--repo", "--help", "-h"}
            if flag_name in global_flags:
                continue

            if flag_name not in valid_flags:
                invalid_flags.append(flag_name)

        if invalid_flags:
            cmd_name = " ".join(subcommands)
            return False, f"Command '{cmd_name}' has invalid flags: {', '.join(invalid_flags)} in: {arm_command}"

    return True, None


def lint_show_cycle_recovery(code_block, skill_file_path="", block_idx=0):
    """Reject arm show | jq parsers that read notes at the envelope top level.

    Cycle recovery must use .issues[0].notes. A top-level .notes path is
    undefined on the Agent Output Contract envelope and silently resets
    remedia CYCLE to 0.
    """
    if "arm show" not in code_block:
        return []
    if not re.search(r"\|\s*jq\b", code_block):
        return []
    stripped = code_block.replace(".issues[0].notes", "")
    if re.search(r"\.notes\b", stripped):
        location = f"{skill_file_path}:block{block_idx}" if skill_file_path else "block"
        return [
            f"{location}: arm show | jq must read cycle notes from .issues[0].notes, "
            "not a top-level .notes parser"
        ]
    return []


# Target-repo git verbs that must be pinned with `git -C "$TARGET"` (or
# `$TARGET_REPO`) inside the verify-armature skill. Bare forms mutate or read
# whichever checkout the agent happens to be standing in — often the source
# tree.
_VERIFY_TARGET_GIT_VERBS = (
    "config",
    "worktree",
    "push",
    "for-each-ref",
    "remote",
    "update-ref",
)
_VERIFY_TARGET_GIT_ALT = "|".join(_VERIFY_TARGET_GIT_VERBS)
_VERIFY_UNPINNED_GIT_BACKTICK_RE = re.compile(
    rf"`git (?!-C\b)(?:{_VERIFY_TARGET_GIT_ALT})\b[^`]*`"
)
# Fenced / script lines: optional env PREFIX=val and/or `capture <label>` before git.
# Bare values exclude quotes. \S+ also matches " and ', so it overlaps the
# quoted alternatives and Python backtracks exponentially on CodeQL's
# py/redos witness (`env A=` followed by repeats of `"" A=`).
_VERIFY_UNPINNED_GIT_LINE_RE = re.compile(
    rf"^\s*(?:env(?:\s+[A-Za-z_][\w]*=(?:\"[^\"]*\"|'[^']*'|[^\s\"']+))+\s+)?"
    rf"(?:capture\s+\S+\s+)?git (?!-C\b)(?!--git-dir(?:\s|=))(?!init\b)"
)
# Drive/teardown arm invocations in fences must carry --repo. `version` is the
# binary identity check and runs against ./bin/arm with no repo.
_VERIFY_ARM_INVOKE_RE = re.compile(
    r"""^\s*(?:"\$ARM"|'\$ARM'|\$ARM|arm)\s+(?!version\b)"""
)


def is_verify_armature_path(path):
    parts = Path(path).parts
    for i in range(len(parts) - 2):
        if parts[i : i + 3] == (".agents", "skills", "verify-armature"):
            return True
    return False


def find_verify_armature_script_files(root_dir):
    """Shell helpers shipped with the verify-armature skill (not covered by *.md)."""
    scripts_dir = Path(root_dir) / ".agents" / "skills" / "verify-armature" / "scripts"
    if not scripts_dir.is_dir():
        return []
    return sorted(path for path in scripts_dir.glob("*.sh") if path.is_file())


def lint_verify_armature_pinning(content, skill_file_path=""):
    """Flag unpinned git/arm invocations in the verify-armature skill.

    Markdown: backtick spans and fenced bash lines. Shell scripts: non-comment
    lines only (capture helpers already wrap `arm` with --repo; git must still
    use -C / --git-dir / init-with-path).
    """
    location = skill_file_path or "verify-armature"
    errors = []
    is_shell = str(skill_file_path).endswith(".sh")

    for match in _VERIFY_UNPINNED_GIT_BACKTICK_RE.finditer(content):
        errors.append(
            f"{location}: unpinned git in verify-armature must use "
            f'`git -C "$TARGET"` (or "$TARGET_REPO"): {match.group(0)}'
        )

    if is_shell:
        for lineno, raw in enumerate(content.splitlines(), start=1):
            line = raw.strip()
            if not line or line.startswith("#"):
                continue
            if _VERIFY_UNPINNED_GIT_LINE_RE.match(raw):
                errors.append(
                    f"{location}:{lineno}: unpinned git in verify-armature must use "
                    f'`git -C "$TARGET_REPO"` (or --git-dir / init with path): {line}'
                )
        return errors

    code_blocks = extract_code_blocks(content)
    for block_idx, code_block in enumerate(code_blocks):
        for line in code_block.splitlines():
            stripped = line.strip()
            if not stripped or stripped.startswith("#"):
                continue
            if _VERIFY_UNPINNED_GIT_LINE_RE.match(line):
                errors.append(
                    f"{location}:block{block_idx}: unpinned git in verify-armature must use "
                    f'`git -C "$TARGET"` (or "$TARGET_REPO"): {stripped}'
                )
            if _VERIFY_ARM_INVOKE_RE.match(line) and "--repo" not in line:
                errors.append(
                    f"{location}:block{block_idx}: unpinned arm in verify-armature must use "
                    f'`arm --repo "$TARGET"` (or "$ARM" --repo "$TARGET"): {stripped}'
                )

    return errors


def lint_skill_file(skill_file_path, valid_subcommands, valid_flags_cache=None):
    if valid_flags_cache is None:
        valid_flags_cache = {}

    errors = []

    try:
        with open(skill_file_path, "r", encoding="utf-8") as f:
            content = f.read()
    except Exception as e:
        return [f"ERROR reading {skill_file_path}: {e}"]

    code_blocks = extract_code_blocks(content)

    for block_idx, code_block in enumerate(code_blocks):
        for line in untokenized_shell_lines(code_block):
            errors.append(
                f"{skill_file_path}:block{block_idx}: "
                f"Could not parse command (unterminated quoting) in: {line}"
            )

        commands = extract_arm_commands(code_block)

        for cmd_idx, command in enumerate(commands):
            is_valid, error_msg = validate_command(command, valid_subcommands, valid_flags_cache)

            if not is_valid:
                error_location = f"{skill_file_path}:block{block_idx}:cmd{cmd_idx}"
                errors.append(f"{error_location}: {error_msg}")

        errors.extend(lint_show_cycle_recovery(code_block, str(skill_file_path), block_idx))

    if is_verify_armature_path(skill_file_path):
        errors.extend(lint_verify_armature_pinning(content, str(skill_file_path)))

    return errors


def main(argv):
    root_dir = argv[1] if len(argv) > 1 else "."

    if not os.path.isdir(root_dir):
        print(f"ERROR: {root_dir} is not a directory", file=sys.stderr)
        return 1

    valid_subcommands = get_valid_subcommands()
    if valid_subcommands is None:
        print("ERROR: Cannot determine valid arm subcommands", file=sys.stderr)
        return 1

    skill_files = find_lint_files(root_dir)
    verify_scripts = find_verify_armature_script_files(root_dir)

    if not skill_files and not verify_scripts:
        return 0

    valid_flags_cache = {}
    all_errors = []
    for skill_file in skill_files:
        errors = lint_skill_file(skill_file, valid_subcommands, valid_flags_cache)
        all_errors.extend(errors)

    for script_file in verify_scripts:
        try:
            content = script_file.read_text(encoding="utf-8")
        except Exception as e:
            all_errors.append(f"ERROR reading {script_file}: {e}")
            continue
        all_errors.extend(lint_verify_armature_pinning(content, str(script_file)))

    if all_errors:
        for error in all_errors:
            print(f"FAIL: {error}", file=sys.stderr)
        return 1

    print(
        f"Skill lint passed: validated {len(skill_files)} skill/documentation files"
        + (f" and {len(verify_scripts)} verify-armature scripts" if verify_scripts else "")
    )
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
