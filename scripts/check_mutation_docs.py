#!/usr/bin/env python3
"""Fail when the mutation-gate numbers and the running config disagree.

The integers are stated in the mutation-gate-numbers block of
docs/design/quality-controls.md. This script checks that block against
.gremlins.yaml, the mutate-changed.sh defaults, and timeout-minutes on
every job in .github/workflows. The block also names the gate's scope:
strict_roots and advisory_roots must match the mutate-changed.sh diff
pathspec and its advisory case. Agent-facing docs must not restate the cmd
cap or the retired whole-repo percent bar, and neither they nor the mutation
scripts may describe a retired scope (#558 scored every mutant in a changed
file; #562 scores added lines only).
"""

from __future__ import annotations

import re
import sys
from pathlib import Path

BLOCK_START = "<!-- mutation-gate-numbers"
BLOCK_END = "-->"

AGENT_DOCS = (
    "CONTRIBUTING.md",
    "AGENTS.md",
    "docs/conventions.md",
    "Makefile",
    "docs/design/gate-efficiency.md",
    "docs/design/quality-controls.md",
    "docs/dogfood/findings/themes/quality-gap-crosswalk.md",
)

RETIRED_BAR = ("92% mcover", "99% efficacy", "92% mutant-coverage")

# Scope statements #562 retired. The gate scores added lines, through a
# zero-context --diff, not every mutant of a changed file.
RETIRED_SCOPE = (
    re.compile(r"(?i)--diff`?\s+is\s+not\s+(used|the\s+scope)"),
    re.compile(r"(?i)every\s+mutant\s+in\s+a\s+changed\s+file"),
    re.compile(r"(?i)\bmutates\s+changed\s+files\b"),
)

# Files that describe the gate in comments or docstrings. They may restate
# the defaults they set, so only the retired bar and scope are checked here.
MUTATION_SCRIPTS = (
    ".gremlins.yaml",
    "scripts/mutate-changed.sh",
    "scripts/mutate-tree.sh",
    "scripts/mutate_git_diff.sh",
    "scripts/mutate_go_guard.sh",
    "scripts/mutate_guard.py",
)


def parse_block(text: str) -> dict[str, object]:
    start = text.find(BLOCK_START)
    end = text.find(BLOCK_END, start + 1) if start >= 0 else -1
    if start < 0 or end < 0:
        raise ValueError("mutation-gate-numbers block not found")
    body = text[start + len(BLOCK_START) : end]
    values: dict[str, object] = {}
    jobs: dict[tuple[str, str], int] = {}
    in_jobs = False
    for raw in body.splitlines():
        line = raw.split("#", 1)[0].rstrip()
        if not line.strip():
            continue
        if line.strip() == "job_timeout_minutes:":
            in_jobs = True
            continue
        if in_jobs:
            if not raw.startswith("  "):
                in_jobs = False
            else:
                path_job, _, minutes = line.strip().partition(":")
                file_name, job = path_job.rsplit(" ", 1)
                jobs[(file_name, job)] = int(minutes.strip())
                continue
        key, _, rest = line.strip().partition(":")
        value = rest.strip()
        if value:
            values[key] = int(value) if value.isdigit() else value
    values["jobs"] = jobs
    return values


def _strip_block(text: str) -> str:
    start = text.find(BLOCK_START)
    end = text.find(BLOCK_END, start + 1) if start >= 0 else -1
    if start < 0 or end < 0:
        return text
    return text[:start] + text[end + len(BLOCK_END) :]


def _yaml_thresholds(text: str) -> tuple[int, int]:
    efficacy = re.search(r"(?m)^    efficacy:\s*(\d+)\s*$", text)
    cover = re.search(r"(?m)^    mutant-coverage:\s*(\d+)\s*$", text)
    if not efficacy or not cover:
        raise ValueError("unleash.threshold efficacy or mutant-coverage missing")
    return int(efficacy.group(1)), int(cover.group(1))


def _shell_default(text: str, name: str) -> int:
    match = re.search(rf"{name}=\"?\${{[^}}]+:-(\d+)}}\"?", text)
    if not match:
        raise ValueError(f"{name} default not found")
    return int(match.group(1))


# A job that calls a reusable workflow cannot set timeout-minutes; the called
# workflow's own jobs carry the timeouts.
CALLER = "caller"


def _workflow_jobs(text: str) -> dict[str, int | str | None]:
    """Top-level jobs mapped to timeout-minutes, CALLER, or None when unset."""
    jobs: dict[str, int | str | None] = {}
    callers: set[str] = set()
    in_jobs = False
    current: str | None = None
    for raw in text.splitlines():
        if raw == "jobs:":
            in_jobs = True
            current = None
            continue
        if not in_jobs:
            continue
        if raw.startswith("  ") and not raw.startswith("   ") and raw.rstrip().endswith(":"):
            name = raw.strip()[:-1]
            if name and " " not in name and not name.startswith("#"):
                current = name
                jobs[name] = None
            continue
        if current is None:
            continue
        if re.match(r"^    uses:\s*\S", raw):
            callers.add(current)
        match = re.match(r"^    timeout-minutes:\s*(\d+)\s*$", raw)
        if match:
            jobs[current] = int(match.group(1))
    for name in callers:
        jobs[name] = CALLER if jobs[name] is None else -1
    return jobs


def _scope_problems(block: dict[str, object], script: str) -> list[str]:
    strict = str(block.get("strict_roots", "")).split()
    advisory = str(block.get("advisory_roots", "")).split()
    if not strict or not advisory:
        return ["FAIL: block must name strict_roots and advisory_roots"]
    problems: list[str] = []
    pathspec = re.search(r"(?m)^git diff -U0 [^\n]*?--merge-base \"\$base\" -- ([^>\n]+?)\s*>", script)
    if not pathspec:
        problems.append("FAIL: mutate-changed.sh diff pathspec not found")
    elif sorted(pathspec.group(1).split()) != sorted(strict + advisory):
        problems.append(
            f"FAIL: mutate-changed.sh scores {pathspec.group(1).split()} != block roots {strict + advisory}"
        )
    case = re.search(r"(?m)^\s*([^\n)]+)\) advisory=1 ;;", script)
    want = sorted(p for root in advisory for p in (root, root + "/*"))
    if not case:
        problems.append("FAIL: mutate-changed.sh advisory case not found")
    elif sorted(p.strip() for p in case.group(1).split("|")) != want:
        problems.append(f"FAIL: mutate-changed.sh advisory case {case.group(1).strip()!r} != advisory_roots {advisory}")
    return problems


def _retired_scope(rel: str, text: str) -> list[str]:
    return [
        f"FAIL: {rel} describes retired scope {m.group(0)!r}; the gate scores added lines only"
        for pattern in RETIRED_SCOPE
        for m in [pattern.search(text)]
        if m
    ]


def disagreements(root: Path) -> list[str]:
    problems: list[str] = []
    doc_path = root / "docs/design/quality-controls.md"
    try:
        block = parse_block(doc_path.read_text(encoding="utf-8"))
    except (OSError, ValueError) as exc:
        return [f"FAIL: {exc}"]

    script = (root / "scripts/mutate-changed.sh").read_text(encoding="utf-8")
    problems.extend(_scope_problems(block, script))
    try:
        cap = _shell_default(script, "cmd_cap")
        grace = _shell_default(script, "kill_grace")
        budget = _shell_default(script, "internal_budget")
    except ValueError as exc:
        problems.append(f"FAIL: {exc}")
        cap = grace = budget = None
    if cap is not None and cap != block["cmd_cap_sec"]:
        problems.append(
            f"FAIL: cmd cap default {cap} != block {block['cmd_cap_sec']}"
        )
    if grace is not None and grace != block["cmd_kill_grace_sec"]:
        problems.append(
            f"FAIL: kill grace default {grace} != block {block['cmd_kill_grace_sec']}"
        )
    if budget is not None and budget != block["internal_budget_sec"]:
        problems.append(
            f"FAIL: internal budget default {budget} != block {block['internal_budget_sec']}"
        )

    yaml_text = (root / ".gremlins.yaml").read_text(encoding="utf-8")
    try:
        efficacy, cover = _yaml_thresholds(yaml_text)
    except ValueError as exc:
        problems.append(f"FAIL: {exc}")
        efficacy = cover = None
    if efficacy is not None and efficacy != block["gremlins_threshold_efficacy"]:
        problems.append(
            f"FAIL: .gremlins.yaml efficacy {efficacy} != block {block['gremlins_threshold_efficacy']}"
        )
    if cover is not None and cover != block["gremlins_threshold_mutant_coverage"]:
        problems.append(
            f"FAIL: .gremlins.yaml mutant-coverage {cover} != block {block['gremlins_threshold_mutant_coverage']}"
        )

    jobs: dict[tuple[str, str], int] = block["jobs"]  # type: ignore[assignment]
    seen: set[tuple[str, str]] = set()
    workflow_dir = root / ".github/workflows"
    for path in sorted(workflow_dir.glob("*.yml")):
        rel = path.relative_to(root).as_posix()
        for job, minutes in _workflow_jobs(path.read_text(encoding="utf-8")).items():
            key = (rel, job)
            if minutes == CALLER:
                continue
            seen.add(key)
            if minutes == -1:
                problems.append(
                    f"FAIL: {rel} job {job} calls a reusable workflow and cannot set timeout-minutes"
                )
                continue
            if minutes is None:
                problems.append(f"FAIL: {rel} job {job} has no timeout-minutes")
                continue
            if key not in jobs:
                problems.append(f"FAIL: {rel} job {job} timeout {minutes} is not in the block")
                continue
            if minutes != jobs[key]:
                problems.append(
                    f"FAIL: {rel} job {job} timeout {minutes} != block {jobs[key]}"
                )
    for key in sorted(jobs):
        if key not in seen:
            problems.append(f"FAIL: block lists {key[0]} job {key[1]} but that job is absent")

    mutate_timeout = jobs.get((".github/workflows/ci.yml", "mutate"))
    if (
        isinstance(block.get("internal_budget_sec"), int)
        and isinstance(mutate_timeout, int)
        and block["internal_budget_sec"] >= mutate_timeout * 60
    ):
        problems.append(
            "FAIL: internal budget is not strictly below the mutate job timeout"
        )

    cap_token = str(block["cmd_cap_sec"])
    for rel in AGENT_DOCS:
        path = root / rel
        if not path.is_file():
            problems.append(f"FAIL: missing agent doc {rel}")
            continue
        text = path.read_text(encoding="utf-8")
        visible = _strip_block(text) if rel.endswith("quality-controls.md") else text
        for phrase in RETIRED_BAR:
            if phrase in visible:
                problems.append(f"FAIL: {rel} states retired bar {phrase!r}")
        problems.extend(_retired_scope(rel, visible))
        if re.search(rf"\b{re.escape(cap_token)}\b", visible):
            problems.append(f"FAIL: {rel} restates cmd cap {cap_token}")
        budget_token = str(block["internal_budget_sec"])
        if re.search(rf"\b{re.escape(budget_token)}\b", visible):
            problems.append(f"FAIL: {rel} restates internal budget {budget_token}")
    for rel in MUTATION_SCRIPTS:
        path = root / rel
        if not path.is_file():
            problems.append(f"FAIL: missing mutation script {rel}")
            continue
        text = path.read_text(encoding="utf-8")
        for phrase in RETIRED_BAR:
            if phrase in text:
                problems.append(f"FAIL: {rel} states retired bar {phrase!r}")
        problems.extend(_retired_scope(rel, text))
    return problems


def main(argv: list[str]) -> int:
    root = Path(argv[1]) if len(argv) > 1 else Path(__file__).resolve().parents[1]
    problems = disagreements(root)
    if problems:
        print("\n".join(problems))
        return 1
    print("OK: mutation gate docs match .gremlins.yaml, mutate-changed.sh, and workflow timeouts")
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv))
