#!/usr/bin/env python3
"""Refuse mutation results that did not come from real test runs.

Gremlins v0.6.0 treats every `go test` exit code 1 as a killed mutant. A bad
invocation (unknown flag, usage text, a single argv such as `-cpu 1`, or the
module path used for `package main`) therefore looks like perfect efficacy.
`scripts/mutate_go_guard.sh` records each `go test` the mutation tool runs.
This module fails the target when the baseline run fails, or when every mutant
dies on the same invocation error, before it reports efficacy.

The gate scores only lines added versus the merge base. Gremlins v0.6.0 gets
a zero-context diff (relativize_package_diff), because its default diff keeps
hunk context and spans the added lines from the first one. On internal/ every
mutant on an added line must be KILLED: lived, timed out, and not covered each
fail the gate, and a timeout is not a kill. cmd/ reports the same counts and is
advisory. A mutant that does not compile is excluded, not a failure.
"""

from __future__ import annotations

import json
import re
import sys
from dataclasses import dataclass
from pathlib import Path


@dataclass(frozen=True)
class Invocation:
    kind: str
    status: int
    signature: str


@dataclass(frozen=True)
class GuardDecision:
    ok: bool
    message: str


@dataclass(frozen=True)
class MutantSite:
    file: str
    line: int
    column: int
    operator: str
    status: str


@dataclass(frozen=True)
class EfficacyDecision:
    killed: int
    lived: int
    not_covered: int
    timed_out: int
    gremlins_efficacy: float
    gate_efficacy: float
    threshold: float
    ok: bool
    sites: tuple[MutantSite, ...]

    @property
    def message(self) -> str:
        return (
            f"killed={self.killed} lived={self.lived} "
            f"not_covered={self.not_covered} timed_out={self.timed_out} "
            f"gremlins_efficacy={self.gremlins_efficacy:.2f}% "
            f"gate_efficacy={self.gate_efficacy:.2f}% "
            f"threshold={self.threshold:g} "
            "(timed out mutants are not kills; "
            "gate efficacy is killed/(killed+lived+timed_out) "
            "and fails when it is <= threshold)"
        )


def assess_invocations(records: list[Invocation]) -> GuardDecision:
    """Decide whether recorded go test runs may be scored as mutation results."""
    baselines = [r for r in records if r.kind == "baseline"]
    if not baselines:
        return GuardDecision(
            False,
            "FAIL: baseline go test run under the mutation tool was not observed",
        )
    failed = [r for r in baselines if r.status != 0]
    if failed:
        sig = next((r.signature for r in failed if r.signature), "")
        extra = f": {sig}" if sig else ""
        return GuardDecision(
            False,
            "FAIL: baseline go test run under the mutation tool failed "
            f"(exit {failed[0].status}){extra}",
        )

    mutants = [r for r in records if r.kind == "mutant"]
    flagged = [r for r in mutants if r.signature]
    if not flagged:
        return GuardDecision(True, "OK: mutation go test runs had no flag or usage error")
    sigs = sorted({r.signature for r in flagged})
    if len(flagged) == len(mutants) and len(sigs) == 1:
        kind = "flag or usage error" if _is_flag_or_usage(sigs[0]) else "go test invocation error"
        return GuardDecision(
            False,
            f"FAIL: every mutant died with the same {kind} "
            f"({len(mutants)} runs): {sigs[0]}",
        )
    if any(sig == "untied build failure" for sig in sigs):
        return GuardDecision(
            False,
            "FAIL: a mutant failed to compile and the compiler named no file:line; "
            "refusing to score it as killed",
        )
    if any(_is_flag_or_usage(sig) for sig in sigs):
        return GuardDecision(
            False,
            "FAIL: a go test flag or usage error would be scored as killed "
            f"({len(flagged)} of {len(mutants)} mutant runs): {sigs[0]}",
        )
    return GuardDecision(True, "OK: mutation go test runs had no flag or usage error")


def _is_flag_or_usage(signature: str) -> bool:
    return signature.startswith("flag ") or signature.startswith("spaced flag argv:")


def load_invocations(logdir: Path) -> list[Invocation]:
    records: list[Invocation] = []
    if not logdir.is_dir():
        return records
    for path in sorted(logdir.iterdir()):
        if not path.is_file() or not path.name.startswith("rec."):
            continue
        lines = path.read_text(encoding="utf-8").splitlines()
        kind = lines[0] if lines else ""
        status = int(lines[1]) if len(lines) > 1 and lines[1] else 1
        signature = lines[2] if len(lines) > 2 else ""
        records.append(Invocation(kind=kind, status=status, signature=signature))
    return records


def read_efficacy_threshold(text: str) -> float:
    """Read unleash.threshold.efficacy. Comments and other keys are ignored."""
    in_unleash = False
    in_threshold = False
    for raw in text.splitlines():
        line = raw.split("#", 1)[0].rstrip()
        if not line.strip():
            continue
        indent = len(line) - len(line.lstrip(" "))
        key, sep, rest = line.strip().partition(":")
        if not sep:
            continue
        if indent == 0 and key == "unleash":
            in_unleash = True
            in_threshold = False
            continue
        if indent == 0:
            in_unleash = False
            in_threshold = False
            continue
        if not in_unleash:
            continue
        if indent == 2 and key == "threshold":
            in_threshold = True
            continue
        if indent <= 2:
            in_threshold = False
            continue
        if in_threshold and indent == 4 and key == "efficacy":
            return float(rest.strip())
    raise ValueError("unleash.threshold.efficacy not found")


def gate_efficacy(killed: int, lived: int, timed_out: int) -> float:
    denom = killed + lived + timed_out
    if denom == 0:
        return 0.0
    return 100.0 * killed / denom


def clears_threshold(efficacy: float, threshold: float) -> bool:
    """Match gremlins: the run fails when efficacy <= threshold."""
    return efficacy > threshold


def assess_report(data: dict, threshold: float) -> EfficacyDecision:
    counts = {
        "KILLED": 0,
        "LIVED": 0,
        "NOT COVERED": 0,
        "TIMED OUT": 0,
    }
    sites: list[MutantSite] = []
    for src in data.get("files") or []:
        name = str(src.get("file_name", ""))
        for mutation in src.get("mutations") or []:
            status = str(mutation.get("status", ""))
            if status in counts:
                counts[status] += 1
            if status in ("LIVED", "TIMED OUT"):
                sites.append(
                    MutantSite(
                        file=name,
                        line=int(mutation.get("line") or 0),
                        column=int(mutation.get("column") or 0),
                        operator=str(mutation.get("type", "")),
                        status=status,
                    )
                )
    killed = counts["KILLED"]
    lived = counts["LIVED"]
    timed_out = counts["TIMED OUT"]
    # Prefer the file list. Fall back to summary fields if a report has no files.
    if not data.get("files"):
        killed = int(data.get("mutants_killed") or 0)
        lived = int(data.get("mutants_lived") or 0)
    efficacy = gate_efficacy(killed, lived, timed_out)
    gremlins = float(data.get("test_efficacy") or 0.0)
    sites.sort(key=lambda s: (s.file, s.line, s.column, s.operator, s.status))
    return EfficacyDecision(
        killed=killed,
        lived=lived,
        not_covered=counts["NOT COVERED"],
        timed_out=timed_out,
        gremlins_efficacy=gremlins,
        gate_efficacy=efficacy,
        threshold=threshold,
        ok=clears_threshold(efficacy, threshold),
        sites=tuple(sites),
    )


def package_counts(sites: tuple[MutantSite, ...], data: dict) -> list[tuple[str, dict[str, int]]]:
    """Per-directory killed/lived/not_covered/timed_out counts."""
    totals: dict[str, dict[str, int]] = {}

    def bucket(path: str) -> dict[str, int]:
        pkg = str(Path(path).parent) if path else "."
        if pkg == "":
            pkg = "."
        row = totals.setdefault(
            pkg, {"KILLED": 0, "LIVED": 0, "NOT COVERED": 0, "TIMED OUT": 0}
        )
        return row

    for src in data.get("files") or []:
        name = str(src.get("file_name", ""))
        row = bucket(name)
        for mutation in src.get("mutations") or []:
            status = str(mutation.get("status", ""))
            if status in row:
                row[status] += 1
    return sorted(totals.items())


def format_report(label: str, decision: EfficacyDecision, data: dict) -> str:
    lines = [f"{label}: {decision.message}"]
    if not decision.ok:
        lines.append(
            f"FAIL: {label} gate efficacy {decision.gate_efficacy:.2f}% "
            f"is <= {decision.threshold:g}"
        )
    for pkg, row in package_counts(decision.sites, data):
        if row["LIVED"] or row["TIMED OUT"]:
            lines.append(
                f"{label} {pkg}: killed={row['KILLED']} lived={row['LIVED']} "
                f"not_covered={row['NOT COVERED']} timed_out={row['TIMED OUT']}"
            )
    for site in decision.sites:
        if site.status == "LIVED":
            lines.append(
                f"LIVED {site.operator} {site.file}:{site.line}:{site.column}"
            )
    return "\n".join(lines)


def changed_lines(diff_text: str) -> set[tuple[str, int]]:
    """Lines added by a unified diff, as repo-relative (path, line) pairs.

    Every `+` line is included, including both edits in one hunk. Context and
    deletions are not. This is not gremlins `--diff`: that walker treats the
    added lines of a hunk as one contiguous span.
    """
    found: set[tuple[str, int]] = set()
    path: str | None = None
    new_line: int | None = None
    for raw in diff_text.splitlines():
        if raw.startswith("+++ "):
            name = raw[4:].strip()
            if name.startswith("b/"):
                name = name[2:]
            path = None if name == "/dev/null" else name
            new_line = None
            continue
        if raw.startswith("@@"):
            parts = raw.split()
            if len(parts) < 3 or not parts[2].startswith("+"):
                new_line = None
                continue
            start = parts[2][1:].split(",", 1)[0]
            new_line = int(start)
            continue
        if path is None or new_line is None:
            continue
        if raw.startswith("+"):
            found.add((path, new_line))
            new_line += 1
        elif raw.startswith("-") or raw.startswith("\\"):
            continue
        else:
            new_line += 1
    return found


def gate_go_change(path: str) -> bool:
    """Non-test Go under internal/ or cmd/ is in the changed-line gate.

    The filesystem and git doubles mirror the concrete adapter so domain
    tests can stay off internal/adapters. Scoring every mutant in that copy
    repeats the adapter gate and deadlocks the append-log double, so the
    doubles are outside this gate. Adapter changes are still scored.
    """
    if not path.endswith(".go") or path.endswith("_test.go"):
        return False
    if path.startswith("internal/portfake/") or path.startswith("internal/gittest/"):
        return False
    return path.startswith("internal/") or path.startswith("cmd/")


def repo_path(prefix: str, name: str) -> str:
    name = name.replace("\\", "/").lstrip("./")
    prefix = prefix.strip("./")
    if prefix and not (name == prefix or name.startswith(prefix + "/")):
        return f"{prefix}/{name}"
    return name


def iter_sites(data: dict) -> list[MutantSite]:
    sites: list[MutantSite] = []
    for src in data.get("files") or []:
        name = str(src.get("file_name", ""))
        for mutation in src.get("mutations") or []:
            sites.append(
                MutantSite(
                    file=name,
                    line=int(mutation.get("line") or 0),
                    column=int(mutation.get("column") or 0),
                    operator=str(mutation.get("type", "")),
                    status=str(mutation.get("status", "")),
                )
            )
    return sites


def load_compile_sites(logdir: Path) -> set[tuple[str, int]]:
    sites: set[tuple[str, int]] = set()
    if not logdir.is_dir():
        return sites
    for path in logdir.iterdir():
        if not path.is_file() or not path.name.startswith("compile."):
            continue
        lines = path.read_text(encoding="utf-8").splitlines()
        if len(lines) >= 2 and lines[1].isdigit():
            sites.add((lines[0].lstrip("./"), int(lines[1])))
    return sites


def _compile_hit(site: MutantSite, prefix: str, compile_sites: set[tuple[str, int]]) -> bool:
    names = {site.file.replace("\\", "/").lstrip("./"), repo_path(prefix, site.file)}
    return any((name, site.line) in compile_sites for name in names)


@dataclass(frozen=True)
class ChangedDecision:
    killed: int
    lived: int
    not_covered: int
    timed_out: int
    excluded: int
    blockers: tuple[MutantSite, ...]

    @property
    def ok(self) -> bool:
        return not self.blockers

    def message(self, label: str, advisory: bool = False) -> str:
        lines = [
            f"{label}: killed={self.killed} lived={self.lived} "
            f"not_covered={self.not_covered} timed_out={self.timed_out} "
            f"excluded_uncompilable={self.excluded} "
            "(timeouts are not kills; not covered on a changed line fails internal; "
            "mutants that do not compile are excluded)"
        ]
        if advisory:
            lines.append(f"ADVISORY: {label} changed-line mutants do not fail the gate")
        elif self.ok:
            lines.append(f"OK: {label} every generated mutant on a changed line was killed")
        else:
            lines.append(
                f"FAIL: {label} changed-line mutation is strict: "
                "every generated mutant must be KILLED"
            )
        for site in self.blockers:
            lines.append(f"{repo_path('', site.file)}:{site.line} {site.operator} {site.status}")
        return "\n".join(lines)


def changed_files(diff_text: str) -> set[str]:
    """Repo-relative non-test Go files with at least one added line."""
    return {path for path, _line in changed_lines(diff_text) if gate_go_change(path)}


def _split_diff_files(diff_text: str) -> list[str]:
    blocks: list[str] = []
    current: list[str] = []
    for line in diff_text.splitlines(keepends=True):
        if line.startswith("diff --git ") and current:
            blocks.append("".join(current))
            current = [line]
        else:
            current.append(line)
    if current and any(part.startswith("diff --git ") for part in current):
        blocks.append("".join(current))
    return blocks


def _diff_header_path(line: str, prefix: str) -> str | None:
    """Path after a diff header prefix, without a trailing newline."""
    if not line.startswith(prefix):
        return None
    rest = line[len(prefix) :].rstrip("\n")
    if rest.startswith('"') and rest.endswith('"') and len(rest) >= 2:
        rest = rest[1:-1]
    return rest


def _strip_pkg_prefix(path: str, prefix: str) -> str:
    if path == "/dev/null":
        return path
    lead = prefix + "/"
    if path.startswith(lead):
        return path[len(lead) :]
    return path


def relativize_package_diff(diff_text: str, prefix: str) -> str:
    """Package-relative copy of the files under prefix.

    Gremlins compares mutant filenames to paths in `git diff`, and those
    filenames are relative to the unleashed package. The diff must already
    be `-U0` so each hunk's added lines are exactly the span gremlins
    executes (`NewPosition + LeadingContext` for `LinesAdded` lines, and
    `-U0` makes `LeadingContext` zero with no context line inside the span).
    """
    prefix = prefix.strip("./").strip("/")
    if not prefix:
        return diff_text
    kept: list[str] = []
    for block in _split_diff_files(diff_text):
        new_path = None
        for raw in block.splitlines():
            renamed = _diff_header_path(raw, "rename to ")
            copied = _diff_header_path(raw, "copy to ")
            added = _diff_header_path(raw, "+++ ")
            if renamed is not None:
                new_path = renamed
            elif copied is not None:
                new_path = copied
            elif added is not None:
                name = added[2:] if added.startswith("b/") else added
                if name != "/dev/null":
                    new_path = name
        if new_path is None or not (
            new_path == prefix or new_path.startswith(prefix + "/")
        ):
            continue
        rewritten: list[str] = []
        for raw in block.splitlines(keepends=True):
            newline = "\n" if raw.endswith("\n") else ""
            body = raw[:-1] if newline else raw
            if body.startswith("diff --git "):
                payload = body[len("diff --git ") :]
                parts = payload.split(" ")
                # a/<path> b/<path> with no spaces in paths. Quoted paths are
                # left unchanged; this repo's Go paths are unquoted.
                if len(parts) == 2 and parts[0].startswith("a/") and parts[1].startswith("b/"):
                    old = _strip_pkg_prefix(parts[0][2:], prefix)
                    new = _strip_pkg_prefix(parts[1][2:], prefix)
                    body = f"diff --git a/{old} b/{new}"
            elif body.startswith("--- ") or body.startswith("+++ "):
                marker, _, name = body.partition(" ")
                ab = ""
                if name.startswith("a/") or name.startswith("b/"):
                    ab = name[:2]
                    name = name[2:]
                name = _strip_pkg_prefix(name, prefix)
                body = f"{marker} {ab}{name}" if ab else f"{marker} {name}"
            else:
                for header in ("rename from ", "rename to ", "copy from ", "copy to "):
                    if body.startswith(header):
                        body = header + _strip_pkg_prefix(body[len(header) :], prefix)
                        break
            rewritten.append(body + newline)
        kept.append("".join(rewritten))
    return "".join(kept)


# One backslash before the dot. Gremlins CLI flags replace the yaml list, and
# a second backslash makes the pattern look for a literal "\.go" that never
# matches. These files do not build on the Linux mutation runner.
PLATFORM_EXCLUDE = (r"_windows\.go$", r"filelock_other\.go$")


def exclude_regexp(rel_path: str) -> str:
    """Anchor a package-relative path so only that file is excluded."""
    escaped = re.escape(rel_path)
    return f"^{escaped}$"


def tree_is_advisory(prefix: str) -> bool:
    """cmd/ is reported and never fails the changed-line gate. internal/ does."""
    prefix = prefix.strip("./")
    return prefix == "cmd" or prefix.startswith("cmd/")


def assess_changed(
    data: dict,
    changed: set[tuple[str, int]],
    prefix: str,
    compile_sites: set[tuple[str, int]],
) -> ChangedDecision:
    """Score mutants on added lines only.

    A mutant whose file and line are not in `changed` is not part of the gate.
    An old survivor on an untouched line of a touched file does not count.
    """
    killed = lived = not_covered = timed_out = excluded = 0
    blockers: list[MutantSite] = []
    for site in iter_sites(data):
        full = repo_path(prefix, site.file)
        if (full, site.line) not in changed:
            continue
        if site.status == "NOT VIABLE" or _compile_hit(site, prefix, compile_sites):
            excluded += 1
            continue
        if site.status == "KILLED":
            killed += 1
            continue
        if site.status == "LIVED":
            lived += 1
        elif site.status == "NOT COVERED":
            not_covered += 1
        elif site.status == "TIMED OUT":
            timed_out += 1
        blockers.append(
            MutantSite(
                file=full,
                line=site.line,
                column=site.column,
                operator=site.operator,
                status=site.status,
            )
        )
    blockers.sort(key=lambda s: (s.file, s.line, s.operator, s.status))
    return ChangedDecision(
        killed=killed,
        lived=lived,
        not_covered=not_covered,
        timed_out=timed_out,
        excluded=excluded,
        blockers=tuple(blockers),
    )


def check_log(logdir: Path) -> int:
    decision = assess_invocations(load_invocations(logdir))
    print(decision.message)
    return 0 if decision.ok else 1


def check_baseline(report_path: Path, label: str) -> int:
    """Print a full-tree measurement. Baselining does not apply a percent floor."""
    data = json.loads(report_path.read_text(encoding="utf-8"))
    decision = assess_report(data, 0)
    print(
        f"{label}: killed={decision.killed} lived={decision.lived} "
        f"not_covered={decision.not_covered} timed_out={decision.timed_out} "
        f"gremlins_efficacy={decision.gremlins_efficacy:.2f}% "
        f"gate_efficacy={decision.gate_efficacy:.2f}% "
        "(baseline; timeouts are not kills and this target does not fail on a percent floor)"
    )
    for site in decision.sites:
        if site.status == "LIVED":
            print(f"LIVED {site.operator} {site.file}:{site.line}:{site.column}")
    return 0


_ANSI = re.compile(r"\x1b\[[0-9;]*m")
_MUTANT_LINE = re.compile(
    r"^\s*(?:KILLED|LIVED|NOT COVERED|TIMED OUT|SKIPPED|NOT VIABLE|RUNNABLE)\s+\S+\s+at\s+\S+"
)


def count_report_mutants(data: dict) -> int:
    """Mutants in a gremlins JSON report, including skipped."""
    total = 0
    for src in data.get("files") or []:
        total += len(src.get("mutations") or [])
    return total


def count_mutant_log(text: str) -> int:
    """Mutant result lines gremlins prints while a run is in progress."""
    return sum(1 for line in text.splitlines() if _MUTANT_LINE.match(_ANSI.sub("", line)))


def check_diff(report_path: Path, label: str, diff_path: Path, prefix: str, logdir: Path) -> int:
    data = json.loads(report_path.read_text(encoding="utf-8"))
    changed = {
        pair
        for pair in changed_lines(diff_path.read_text(encoding="utf-8"))
        if gate_go_change(pair[0])
    }
    decision = assess_changed(data, changed, prefix, load_compile_sites(logdir))
    advisory = tree_is_advisory(prefix)
    print(decision.message(label, advisory=advisory))
    if advisory:
        return 0
    return 0 if decision.ok else 1


def main(argv: list[str]) -> int:
    usage = (
        "usage: mutate_guard.py check-log <dir> | "
        "check-baseline <report.json> <label> | "
        "check-diff <report.json> <label> <diff> <prefix> <logdir> | "
        "count-mutants <report.json> | count-log <file>"
    )
    if len(argv) < 2:
        print(usage, file=sys.stderr)
        return 2
    cmd = argv[1]
    if cmd == "check-log" and len(argv) == 3:
        return check_log(Path(argv[2]))
    if cmd == "check-baseline" and len(argv) == 4:
        return check_baseline(Path(argv[2]), argv[3])
    if cmd == "check-diff" and len(argv) == 7:
        return check_diff(Path(argv[2]), argv[3], Path(argv[4]), argv[5], Path(argv[6]))
    if cmd == "count-mutants" and len(argv) == 3:
        data = json.loads(Path(argv[2]).read_text(encoding="utf-8"))
        print(count_report_mutants(data))
        return 0
    if cmd == "count-log" and len(argv) == 3:
        print(count_mutant_log(Path(argv[2]).read_text(encoding="utf-8")))
        return 0
    print(usage, file=sys.stderr)
    return 2


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
