#!/usr/bin/env python3
"""Fail when docs point at files, or quote pins, that the repo does not have.

Three checks, each against the source that owns the fact:

* links: a relative Markdown link in a tracked .md file must resolve to a
  tracked file or directory.
* paths: a repo path in backticks in a repo-internal agent doc (AGENTS.md,
  CLAUDE.md, CONTRIBUTING.md, .agents/skills/) must exist.
* pins: a quoted tool version (golangci-lint, gremlins, govulncheck, ripgrep,
  syft) must equal the Makefile pin; every workflow Go version must equal the
  go.mod go line; "Go X.Y" in current docs must match go.mod.

Historical records (CHANGELOG.md, docs/superpowers/, docs/archive/,
docs/dogfood/) state what was true then and are not checked for pins or links.
Fix a failure by correcting the doc to the owning source, not the reverse.
"""

from __future__ import annotations

import os
import re
import subprocess
import sys
from pathlib import Path

HISTORICAL = ("CHANGELOG.md", "docs/superpowers/", "docs/archive/", "docs/dogfood/")
AGENT_DOCS = ("AGENTS.md", "CLAUDE.md", "CONTRIBUTING.md")
AGENT_DIRS = (".agents/skills/",)
TOOL_PINS = {
    "golangci-lint": "GOLANGCI_LINT_VERSION",
    "gremlins": "GREMLINS_VERSION",
    "govulncheck": "GOVULNCHECK_VERSION",
    "ripgrep": "RIPGREP_VERSION",
    "syft": "SYFT_VERSION",
}
TOOL_QUOTE = re.compile(
    r"(?i)(?<![A-Za-z0-9])(" + "|".join(re.escape(t) for t in TOOL_PINS) + r")(?:@|\s+|-|_)v?(\d+\.\d+\.\d+)\b"
)
LINK = re.compile(r"(?<!!)\[[^\]\n]*\]\(<?([^)\s>]+)>?(?:\s+\"[^\"]*\")?\)")
REPO_PATH = re.compile(r"(?<![A-Za-z0-9_./-])((?:\./)?(?:scripts|internal|cmd|docs|\.agents|\.github)/[A-Za-z0-9_./-]*[A-Za-z0-9_-])")
FENCE = re.compile(r"(?ms)^\s*```.*?^\s*```")
INLINE_CODE = re.compile(r"`([^`\n]+)`")


def tracked(root: Path) -> list[str]:
    out = subprocess.run(["git", "-C", str(root), "ls-files", "-z"], check=True, capture_output=True)
    return [p for p in out.stdout.decode().split("\0") if p]


def known_paths(files: list[str]) -> set[str]:
    known = set(files)
    for f in files:
        parts = f.split("/")
        for i in range(1, len(parts)):
            known.add("/".join(parts[:i]))
    return known


def historical(rel: str) -> bool:
    return rel.startswith(HISTORICAL)


def read(root: Path, rel: str) -> str | None:
    try:
        return (root / rel).read_text(encoding="utf-8")
    except (UnicodeDecodeError, IsADirectoryError, FileNotFoundError):
        return None


def line_of(text: str, index: int) -> int:
    return text.count("\n", 0, index) + 1


def link_problems(rel: str, text: str, known: set[str]) -> list[str]:
    problems = []
    body = FENCE.sub(lambda m: "\n" * m.group(0).count("\n"), text)
    body = INLINE_CODE.sub(lambda m: " " * len(m.group(0)), body)
    for m in LINK.finditer(body):
        target = m.group(1).split("#", 1)[0]
        if not target or re.match(r"^[A-Za-z][A-Za-z0-9+.-]*:", target):
            continue
        if target.startswith("/"):
            resolved = target.lstrip("/")
        else:
            resolved = os.path.normpath(os.path.join(os.path.dirname(rel), target))
        if resolved not in known:
            problems.append(f"FAIL: {rel}:{line_of(body, m.start())}: link {m.group(1)!r} does not resolve ({resolved})")
    return problems


def path_problems(rel: str, text: str, known: set[str]) -> list[str]:
    problems = []
    for code in INLINE_CODE.finditer(text):
        for m in REPO_PATH.finditer(code.group(1)):
            path = m.group(1).removeprefix("./")
            if path in known:
                continue
            head, _, symbol = path.rpartition(".")
            if head in known and symbol[:1].isupper():
                continue
            problems.append(f"FAIL: {rel}:{line_of(text, code.start())}: `{path}` does not exist")
    return problems


def makefile_pins(text: str) -> dict[str, str]:
    pins = {}
    for tool, var in TOOL_PINS.items():
        m = re.search(rf"(?m)^{var}\s*:=\s*(\S+)\s*$", text)
        if m:
            pins[tool] = m.group(1).removeprefix("v")
    return pins


def go_mod_version(text: str) -> str | None:
    m = re.search(r"(?m)^go\s+(\d+\.\d+(?:\.\d+)?)\s*$", text)
    return m.group(1) if m else None


def pin_problems(rel: str, text: str, pins: dict[str, str]) -> list[str]:
    problems = []
    for m in TOOL_QUOTE.finditer(text):
        tool = m.group(1).lower()
        if m.group(2) != pins[tool]:
            problems.append(
                f"FAIL: {rel}:{line_of(text, m.start())}: {m.group(0)!r} quotes {tool} {m.group(2)}; "
                f"the Makefile pins {TOOL_PINS[tool]} at {pins[tool]}"
            )
    return problems


def workflow_go_problems(rel: str, text: str, go: str) -> list[str]:
    problems = []
    for m in re.finditer(r"(?m)^\s*(GO_VERSION|go-version):\s*(.+?)\s*$", text):
        value = m.group(2).strip("'\"")
        if value in (go, "${{ env.GO_VERSION }}"):
            continue
        problems.append(f"FAIL: {rel}:{line_of(text, m.start())}: {m.group(1)} {value!r} is not go.mod's go {go}")
    return problems


def doc_go_problems(rel: str, text: str, go: str) -> list[str]:
    minor = ".".join(go.split(".")[:2])
    problems = []
    for m in re.finditer(r"\bGo (\d+\.\d+)(?:\.\d+)?\b", text):
        if m.group(1) != minor:
            problems.append(f"FAIL: {rel}:{line_of(text, m.start())}: {m.group(0)!r} is not go.mod's go {go}")
    return problems


def agent_doc(rel: str) -> bool:
    return rel in AGENT_DOCS or (rel.startswith(AGENT_DIRS) and rel.endswith(".md"))


def problems(root: Path) -> list[str]:
    files = tracked(root)
    known = known_paths(files)
    makefile = read(root, "Makefile") or ""
    pins = makefile_pins(makefile)
    out = [f"FAIL: Makefile has no {var}" for tool, var in TOOL_PINS.items() if tool not in pins]
    go = go_mod_version(read(root, "go.mod") or "")
    if go is None:
        out.append("FAIL: go.mod has no go line")
    if out:
        return out
    for rel in files:
        if historical(rel) or rel == "go.sum":
            continue
        text = read(root, rel)
        if text is None:
            continue
        out += pin_problems(rel, text, pins)
        if rel.startswith(".github/workflows/") and rel.endswith((".yml", ".yaml")):
            out += workflow_go_problems(rel, text, go)
        if rel.endswith(".md"):
            out += link_problems(rel, text, known)
            out += doc_go_problems(rel, text, go)
        if agent_doc(rel):
            out += path_problems(rel, text, known)
    return out


def main(argv: list[str]) -> int:
    root = Path(argv[1]) if len(argv) > 1 else Path(__file__).resolve().parents[1]
    found = problems(root)
    if found:
        print("\n".join(found))
        print("Fix the doc to match the owning source (Makefile pins, go.mod, the tracked tree).")
        return 1
    print("OK: doc links, agent-doc paths, and quoted pins match the repo")
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
