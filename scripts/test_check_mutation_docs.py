#!/usr/bin/env python3
"""Fixture proof that the mutation-doc check fails closed."""

from __future__ import annotations

import importlib.util
import sys
import tempfile
import unittest
from pathlib import Path

MODULE_PATH = Path(__file__).with_name("check_mutation_docs.py")
SPEC = importlib.util.spec_from_file_location("check_mutation_docs", MODULE_PATH)
check_mutation_docs = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
sys.modules["check_mutation_docs"] = check_mutation_docs
SPEC.loader.exec_module(check_mutation_docs)

BLOCK = """<!-- mutation-gate-numbers
strict_roots: internal
advisory_roots: cmd
cmd_cap_sec: 600
cmd_kill_grace_sec: 5
internal_budget_sec: 900
gremlins_threshold_efficacy: 0
gremlins_threshold_mutant_coverage: 0
job_timeout_minutes:
  .github/workflows/ci.yml mutate: 30
-->
"""

SCRIPT = """#!/bin/sh
cmd_cap=${ARMATURE_MUTATE_CMD_CAP_SEC:-600}
kill_grace=${ARMATURE_MUTATE_KILL_GRACE_SEC:-5}
internal_budget=${ARMATURE_MUTATE_INTERNAL_BUDGET_SEC:-900}
git diff -U0 --find-renames --find-copies --merge-base "$base" -- internal cmd >"$diff_file"
	case "$pkg" in
	cmd | cmd/*) advisory=1 ;;
	esac
"""

YAML = """unleash:
  threshold:
    mutant-coverage: 0
    efficacy: 0
"""

WORKFLOW = """jobs:
  mutate:
    timeout-minutes: 30
    runs-on: ubuntu-latest
"""


def _tree(root: Path, *, contributing: str = "Changed lines only.\n") -> None:
    (root / "docs/design").mkdir(parents=True)
    (root / "docs/design/quality-controls.md").write_text(
        "The gate.\n" + BLOCK + "\nPoint at the block.\n", encoding="utf-8"
    )
    (root / "scripts").mkdir()
    (root / "scripts/mutate-changed.sh").write_text(SCRIPT, encoding="utf-8")
    (root / ".gremlins.yaml").write_text(YAML, encoding="utf-8")
    (root / ".github/workflows").mkdir(parents=True)
    (root / ".github/workflows/ci.yml").write_text(WORKFLOW, encoding="utf-8")
    docs = {
        "CONTRIBUTING.md": contributing,
        "AGENTS.md": "Verify changes with `make check`.\n",
        "docs/conventions.md": "See quality-controls.\n",
        "Makefile": "make mutate added lines\n",
        "docs/design/gate-efficiency.md": "added lines only\n",
        "docs/dogfood/findings/themes/quality-gap-crosswalk.md": "see quality-controls\n",
    }
    for rel, text in docs.items():
        path = root / rel
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text, encoding="utf-8")
    for rel in check_mutation_docs.MUTATION_SCRIPTS:
        path = root / rel
        if not path.exists():
            path.write_text("# added lines only\n", encoding="utf-8")


class CheckMutationDocsTest(unittest.TestCase):
    def test_fixture_agrees(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            _tree(root)
            self.assertEqual(check_mutation_docs.disagreements(root), [])

    def test_retired_bar_fails(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            _tree(root, contributing="Minimum 92% mcover, 99% efficacy\n")
            problems = check_mutation_docs.disagreements(root)
            self.assertTrue(any("92% mcover" in item for item in problems))

    def test_cap_mismatch_fails(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            _tree(root)
            script = root / "scripts/mutate-changed.sh"
            script.write_text(script.read_text(encoding="utf-8").replace(":-600", ":-10"), encoding="utf-8")
            problems = check_mutation_docs.disagreements(root)
            self.assertTrue(any("cmd cap" in item for item in problems))

    def test_threshold_mismatch_fails(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            _tree(root)
            yaml = root / ".gremlins.yaml"
            yaml.write_text(yaml.read_text(encoding="utf-8").replace("efficacy: 0", "efficacy: 99"), encoding="utf-8")
            problems = check_mutation_docs.disagreements(root)
            self.assertTrue(any("efficacy" in item for item in problems))

    def test_missing_timeout_fails(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            _tree(root)
            wf = root / ".github/workflows/ci.yml"
            wf.write_text("jobs:\n  mutate:\n    runs-on: ubuntu-latest\n", encoding="utf-8")
            problems = check_mutation_docs.disagreements(root)
            self.assertTrue(any("no timeout-minutes" in item for item in problems))

    def test_reusable_caller_without_timeout_passes(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            _tree(root)
            (root / ".github/workflows/release.yml").write_text(
                "jobs:\n  test-os:\n    uses: ./.github/workflows/ci.yml\n", encoding="utf-8"
            )
            self.assertEqual(check_mutation_docs.disagreements(root), [])

    def test_reusable_caller_with_timeout_fails(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            _tree(root)
            (root / ".github/workflows/release.yml").write_text(
                "jobs:\n  test-os:\n    timeout-minutes: 20\n    uses: ./.github/workflows/ci.yml\n",
                encoding="utf-8",
            )
            problems = check_mutation_docs.disagreements(root)
            self.assertTrue(any("cannot set timeout-minutes" in item for item in problems))

    def test_restated_cap_fails(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            _tree(root, contributing="The cmd cap is 600 seconds.\n")
            problems = check_mutation_docs.disagreements(root)
            self.assertTrue(any("restates cmd cap" in item for item in problems))

    def test_retired_scope_in_script_docstring_fails(self):
        # #562 moved the gate to added lines and left mutate_guard.py saying
        # the gate mutates changed files and does not use --diff.
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            _tree(root)
            (root / "scripts/mutate_guard.py").write_text(
                '"""The gate mutates changed files. Gremlins --diff is not used. Every mutant in a\nchanged file must die."""\n',
                encoding="utf-8",
            )
            problems = check_mutation_docs.disagreements(root)
            self.assertEqual(len(problems), 3, problems)
            self.assertTrue(all(item.startswith("FAIL: scripts/mutate_guard.py describes retired scope") for item in problems))

    def test_retired_scope_in_agent_doc_fails(self):
        # #558's quality-controls.md said gremlins `--diff` is not the scope.
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            _tree(root, contributing="Gremlins `--diff` is not the scope.\n")
            problems = check_mutation_docs.disagreements(root)
            self.assertEqual(len(problems), 1, problems)
            self.assertIn("CONTRIBUTING.md describes retired scope", problems[0])

    def test_scored_roots_must_match_pathspec(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            _tree(root)
            script = root / "scripts/mutate-changed.sh"
            script.write_text(script.read_text(encoding="utf-8").replace("-- internal cmd >", "-- internal >"), encoding="utf-8")
            self.assertEqual(
                check_mutation_docs.disagreements(root),
                ["FAIL: mutate-changed.sh scores ['internal'] != block roots ['internal', 'cmd']"],
            )

    def test_advisory_roots_must_match_case(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            _tree(root)
            script = root / "scripts/mutate-changed.sh"
            script.write_text(script.read_text(encoding="utf-8").replace("cmd | cmd/*)", "internal | internal/*)"), encoding="utf-8")
            problems = check_mutation_docs.disagreements(root)
            self.assertEqual(len(problems), 1, problems)
            self.assertIn("advisory case 'internal | internal/*' != advisory_roots ['cmd']", problems[0])

    def test_missing_scope_roots_fail_closed(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            _tree(root)
            qc = root / "docs/design/quality-controls.md"
            qc.write_text(qc.read_text(encoding="utf-8").replace("advisory_roots: cmd\n", ""), encoding="utf-8")
            self.assertIn("FAIL: block must name strict_roots and advisory_roots", check_mutation_docs.disagreements(root))

    def test_missing_mutation_script_fails(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            _tree(root)
            (root / "scripts/mutate_git_diff.sh").unlink()
            self.assertEqual(check_mutation_docs.disagreements(root), ["FAIL: missing mutation script scripts/mutate_git_diff.sh"])


if __name__ == "__main__":
    unittest.main()
