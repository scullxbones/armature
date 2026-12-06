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


if __name__ == "__main__":
    unittest.main()
