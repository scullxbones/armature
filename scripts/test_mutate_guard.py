#!/usr/bin/env python3

from __future__ import annotations

import importlib.util
import io
import json
import os
import stat
import subprocess
import sys
import tempfile
import unittest
from contextlib import redirect_stdout
from pathlib import Path


MODULE_PATH = Path(__file__).with_name("mutate_guard.py")
SPEC = importlib.util.spec_from_file_location("mutate_guard", MODULE_PATH)
mutate_guard = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
sys.modules["mutate_guard"] = mutate_guard
SPEC.loader.exec_module(mutate_guard)

SHIM = Path(__file__).with_name("mutate_go_guard.sh")

CONFIG = """
unleash:
  workers: 4
  # efficacy stays put
  threshold:
    mutant-coverage: 92
    efficacy: 99
"""


def inv(kind: str, status: int, signature: str = "") -> mutate_guard.Invocation:
    return mutate_guard.Invocation(kind=kind, status=status, signature=signature)


class AssessInvocationsTest(unittest.TestCase):
    def test_baseline_failure_trips(self):
        decision = mutate_guard.assess_invocations(
            [inv("baseline", 1, "--- FAIL: TestSkillLint_REQ_TOPTIER_S1_T1")]
        )
        self.assertFalse(decision.ok)
        self.assertIn("baseline go test run under the mutation tool failed", decision.message)
        self.assertIn("TestSkillLint_REQ_TOPTIER_S1_T1", decision.message)

    def test_missing_baseline_trips(self):
        decision = mutate_guard.assess_invocations(
            [inv("mutant", 1, "")]
        )
        self.assertFalse(decision.ok)
        self.assertIn("was not observed", decision.message)

    def test_every_mutant_same_flag_error_trips(self):
        sig = "flag provided but not defined: -cpu 1"
        decision = mutate_guard.assess_invocations(
            [
                inv("baseline", 0),
                inv("mutant", 1, sig),
                inv("mutant", 1, sig),
            ]
        )
        self.assertFalse(decision.ok)
        self.assertIn("every mutant died with the same flag or usage error", decision.message)
        self.assertIn(sig, decision.message)

    def test_every_mutant_same_missing_package_trips(self):
        sig = "no required module provides package github.com/scullxbones/armature; to add it:"
        decision = mutate_guard.assess_invocations(
            [
                inv("baseline", 0),
                inv("mutant", 1, sig),
                inv("mutant", 1, sig),
            ]
        )
        self.assertFalse(decision.ok)
        self.assertIn("every mutant died with the same go test invocation error", decision.message)

    def test_one_flag_error_among_real_failures_trips(self):
        decision = mutate_guard.assess_invocations(
            [
                inv("baseline", 0),
                inv("mutant", 1, ""),
                inv("mutant", 1, "flag provided but not defined: -cpu 1"),
            ]
        )
        self.assertFalse(decision.ok)
        self.assertIn("would be scored as killed", decision.message)

    def test_real_test_failures_do_not_trip(self):
        decision = mutate_guard.assess_invocations(
            [
                inv("baseline", 0),
                inv("mutant", 1, ""),
                inv("mutant", 0, ""),
            ]
        )
        self.assertTrue(decision.ok)


class EfficacyDecisionTest(unittest.TestCase):
    def test_reads_threshold_unchanged(self):
        self.assertEqual(mutate_guard.read_efficacy_threshold(CONFIG), 99.0)

    def test_equal_to_threshold_fails(self):
        decision = mutate_guard.assess_report(
            _report(killed=99, lived=1, timed_out=0), 99.0
        )
        self.assertEqual(decision.gate_efficacy, 99.0)
        self.assertFalse(decision.ok)

    def test_below_threshold_fails(self):
        decision = mutate_guard.assess_report(
            _report(killed=18, lived=5, timed_out=0), 99.0
        )
        self.assertAlmostEqual(decision.gate_efficacy, 78.260869, places=4)
        self.assertFalse(decision.ok)
        self.assertEqual(decision.lived, 5)

    def test_above_threshold_passes(self):
        decision = mutate_guard.assess_report(
            _report(killed=100, lived=0, timed_out=0), 99.0
        )
        self.assertEqual(decision.gate_efficacy, 100.0)
        self.assertTrue(decision.ok)

    def test_timeouts_do_not_inflate_efficacy(self):
        # Gremlins' own ratio ignores timeouts: 99/(99+0) = 100.
        # The gate counts them as not killed: 99/100 = 99, which does not clear 99.
        data = _report(killed=99, lived=0, timed_out=1, gremlins=100.0)
        decision = mutate_guard.assess_report(data, 99.0)
        self.assertEqual(decision.gremlins_efficacy, 100.0)
        self.assertEqual(decision.gate_efficacy, 99.0)
        self.assertEqual(decision.timed_out, 1)
        self.assertFalse(decision.ok)
        text = mutate_guard.format_report("internal", decision, data)
        self.assertIn("timed_out=1", text)
        self.assertIn("not kills", text)


class ShimGuardTest(unittest.TestCase):
    def test_shim_flag_error_trips_the_guard(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            logdir = root / "log"
            logdir.mkdir()
            fake = root / "go-real"
            fake.write_text(
                "#!/bin/sh\n"
                "for arg in \"$@\"; do\n"
                "  case \"$arg\" in\n"
                "    -cover) exit 0 ;;\n"
                "  esac\n"
                "done\n"
                "echo 'flag provided but not defined: -cpu 1' >&2\n"
                "exit 1\n",
                encoding="utf-8",
            )
            fake.chmod(fake.stat().st_mode | stat.S_IEXEC)
            env = os.environ.copy()
            env["ARMATURE_REAL_GO"] = str(fake)
            env["ARMATURE_MUTATE_GUARD_DIR"] = str(logdir)
            subprocess.run([str(SHIM), "test", "-cover", "./..."], env=env, check=True)
            subprocess.run(
                [str(SHIM), "test", "-failfast", "-cpu 1", "./pkg"],
                env=env,
                check=False,
            )
            subprocess.run(
                [str(SHIM), "test", "-failfast", "-cpu 1", "./pkg"],
                env=env,
                check=False,
            )
            decision = mutate_guard.assess_invocations(
                mutate_guard.load_invocations(logdir)
            )
            self.assertFalse(decision.ok)
            self.assertIn("every mutant died with the same flag or usage error", decision.message)
            self.assertIn("flag provided but not defined: -cpu 1", decision.message)

    def test_shim_rewrites_module_path_to_current_package(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            logdir = root / "log"
            logdir.mkdir()
            seen = root / "args"
            fake = root / "go-real"
            fake.write_text(
                "#!/bin/sh\n"
                "printf '%s\\n' \"$@\" > \"$ARMATURE_SEEN_ARGS\"\n"
                "exit 0\n",
                encoding="utf-8",
            )
            fake.chmod(fake.stat().st_mode | stat.S_IEXEC)
            env = os.environ.copy()
            env["ARMATURE_REAL_GO"] = str(fake)
            env["ARMATURE_MUTATE_GUARD_DIR"] = str(logdir)
            env["ARMATURE_MODULE_PATH"] = "github.com/scullxbones/armature"
            env["ARMATURE_SEEN_ARGS"] = str(seen)
            subprocess.run(
                [
                    str(SHIM),
                    "test",
                    "-timeout",
                    "1s",
                    "-failfast",
                    "github.com/scullxbones/armature",
                ],
                env=env,
                cwd=root,
                check=True,
            )
            self.assertEqual(
                seen.read_text(encoding="utf-8").splitlines(),
                ["test", "-count=1", "-timeout", "1s", "-failfast", "."],
            )

    def test_shim_rewrites_module_path_to_cmd_armature_at_module_root(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            logdir = root / "log"
            logdir.mkdir()
            (root / "go.mod").write_text("module github.com/scullxbones/armature\n", encoding="utf-8")
            (root / "cmd" / "armature").mkdir(parents=True)
            seen = root / "args"
            fake = root / "go-real"
            fake.write_text(
                "#!/bin/sh\n"
                "printf '%s\\n' \"$@\" > \"$ARMATURE_SEEN_ARGS\"\n"
                "exit 0\n",
                encoding="utf-8",
            )
            fake.chmod(fake.stat().st_mode | stat.S_IEXEC)
            env = os.environ.copy()
            env["ARMATURE_REAL_GO"] = str(fake)
            env["ARMATURE_MUTATE_GUARD_DIR"] = str(logdir)
            env["ARMATURE_MODULE_PATH"] = "github.com/scullxbones/armature"
            env["ARMATURE_SEEN_ARGS"] = str(seen)
            subprocess.run(
                [str(SHIM), "test", "-failfast", "github.com/scullxbones/armature"],
                env=env,
                cwd=root,
                check=True,
            )
            self.assertEqual(
                seen.read_text(encoding="utf-8").splitlines()[-1],
                "./cmd/armature",
            )

    def test_shim_copies_testmain_arm_build_into_bin(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            logdir = root / "log"
            logdir.mkdir()
            (root / "go.mod").write_text("module example.com/probe\n", encoding="utf-8")
            out = root / "tmp-arm"
            fake = root / "go-real"
            fake.write_text(
                "#!/bin/sh\n"
                "out=\n"
                "prev=\n"
                "for arg in \"$@\"; do\n"
                "  if [ \"$prev\" = \"-o\" ]; then out=$arg; fi\n"
                "  prev=$arg\n"
                "done\n"
                "printf 'built\\n' > \"$out\"\n"
                "exit 0\n",
                encoding="utf-8",
            )
            fake.chmod(fake.stat().st_mode | stat.S_IEXEC)
            env = os.environ.copy()
            env["ARMATURE_REAL_GO"] = str(fake)
            env["ARMATURE_MUTATE_GUARD_DIR"] = str(logdir)
            subprocess.run(
                [str(SHIM), "build", "-o", str(out), "./cmd/armature"],
                env=env,
                cwd=root,
                check=True,
            )
            self.assertEqual((root / "bin" / "arm").read_text(encoding="utf-8"), "built\n")


def _report(*, killed: int, lived: int, timed_out: int, gremlins: float | None = None) -> dict:
    mutations = []
    for _ in range(killed):
        mutations.append(_mutation("KILLED"))
    for i in range(lived):
        mutations.append(_mutation("LIVED", line=10 + i))
    for _ in range(timed_out):
        mutations.append(_mutation("TIMED OUT"))
    if gremlins is None:
        denom = killed + lived
        gremlins = (100.0 * killed / denom) if denom else 0.0
    return {
        "test_efficacy": gremlins,
        "mutations_coverage": 100.0,
        "mutants_killed": killed,
        "mutants_lived": lived,
        "mutants_not_covered": 0,
        "files": [
            {
                "file_name": "internal/oporder/locate.go",
                "mutations": mutations,
            }
        ],
    }


def _mutation(status: str, line: int = 1) -> dict:
    return {
        "line": line,
        "column": 2,
        "type": "CONDITIONALS_BOUNDARY",
        "status": status,
    }


DIFF = """diff --git a/internal/oporder/locate.go b/internal/oporder/locate.go
--- a/internal/oporder/locate.go
+++ b/internal/oporder/locate.go
@@ -10 +10 @@
-	if x > 0 {
+	if x >= 0 {
@@ -20 +20 @@
-	return x + 1
+	return x + 2
"""


class PlatformExcludeTest(unittest.TestCase):
    def test_platform_patterns_match_unbuilt_files(self):
        windows, other = mutate_guard.PLATFORM_EXCLUDE
        self.assertRegex("net_windows.go", windows)
        self.assertRegex("filelock_other.go", other)
        self.assertNotRegex("net_windows.go", r"_windows\\.go$")
        self.assertNotRegex("filelock_other.go", r"filelock_other\\.go$")


class ChangedFileScopeTest(unittest.TestCase):
    def test_test_doubles_are_outside_the_gate(self):
        self.assertFalse(mutate_guard.gate_go_change("internal/portfake/disk.go"))
        self.assertFalse(mutate_guard.gate_go_change("internal/gittest/gitport.go"))
        self.assertTrue(mutate_guard.gate_go_change("internal/adapters/git.go"))
        self.assertTrue(mutate_guard.gate_go_change("internal/ports/version.go"))


    def test_parser_keeps_added_lines_only(self):
        lines = mutate_guard.changed_lines(DIFF)
        self.assertEqual(
            lines,
            {("internal/oporder/locate.go", 10), ("internal/oporder/locate.go", 20)},
        )

    def test_untouched_survivor_in_a_touched_file_does_not_count(self):
        data = {
            "files": [
                {
                    "file_name": "locate.go",
                    "mutations": [
                        _mutation("KILLED", line=10),
                        _mutation("LIVED", line=58),
                    ],
                }
            ]
        }
        changed = mutate_guard.changed_lines(DIFF)
        decision = mutate_guard.assess_changed(data, changed, "internal/oporder", set())
        self.assertTrue(decision.ok)
        self.assertEqual(decision.killed, 1)
        self.assertEqual(decision.lived, 0)
        self.assertEqual(decision.blockers, ())
        # Counting the untouched line would fail the strict gate.
        with_untouched = set(changed) | {("internal/oporder/locate.go", 58)}
        counted = mutate_guard.assess_changed(data, with_untouched, "internal/oporder", set())
        self.assertFalse(counted.ok)
        self.assertEqual(counted.lived, 1)

    def test_two_edits_in_one_hunk_skip_the_context_line(self):
        diff = """diff --git a/internal/oporder/locate.go b/internal/oporder/locate.go
+++ b/internal/oporder/locate.go
@@ -4,3 +4,3 @@
-	if x > 0 {
+	if x >= 0 {
 		return x + 1
-	return x - 1
+	return x - 2
"""
        lines = mutate_guard.changed_lines(diff)
        self.assertEqual(
            lines,
            {("internal/oporder/locate.go", 4), ("internal/oporder/locate.go", 6)},
        )
        self.assertNotIn(("internal/oporder/locate.go", 5), lines)

    def test_strict_gate_rejects_lived_timeout_and_uncovered(self):
        changed = {("internal/oporder/locate.go", 10)}
        for status in ("LIVED", "TIMED OUT", "NOT COVERED"):
            data = {"files": [{"file_name": "locate.go", "mutations": [_mutation(status, line=10)]}]}
            decision = mutate_guard.assess_changed(data, changed, "internal/oporder", set())
            self.assertFalse(decision.ok, status)
            self.assertIn("locate.go:10", decision.message("oporder"))
            self.assertIn("CONDITIONALS_BOUNDARY", decision.message("oporder"))

    def test_cmd_lived_is_advisory_and_internal_lived_fails(self):
        changed = {("cmd/armature/ready.go", 10), ("internal/oporder/locate.go", 10)}
        data = {
            "files": [
                {"file_name": "ready.go", "mutations": [_mutation("LIVED", line=10)]},
            ]
        }
        cmd = mutate_guard.assess_changed(data, changed, "cmd/armature", set())
        self.assertFalse(cmd.ok)
        self.assertIn("ready.go:10", cmd.message("cmd/armature", advisory=True))
        self.assertIn("ADVISORY:", cmd.message("cmd/armature", advisory=True))
        internal = mutate_guard.assess_changed(
            {"files": [{"file_name": "locate.go", "mutations": [_mutation("LIVED", line=10)]}]},
            changed,
            "internal/oporder",
            set(),
        )
        self.assertFalse(internal.ok)
        self.assertIn("FAIL:", internal.message("internal/oporder"))

    def test_all_killed_passes_and_uncompilable_is_excluded(self):
        changed = {("internal/oporder/locate.go", 10), ("internal/oporder/locate.go", 20)}
        data = {
            "files": [
                {
                    "file_name": "locate.go",
                    "mutations": [
                        _mutation("KILLED", line=10),
                        _mutation("KILLED", line=20),
                    ],
                }
            ]
        }
        decision = mutate_guard.assess_changed(
            data, changed, "internal/oporder", {("locate.go", 20)}
        )
        self.assertTrue(decision.ok)
        self.assertEqual(decision.killed, 1)
        self.assertEqual(decision.excluded, 1)
        self.assertEqual(decision.timed_out, 0)


class ReportCommandTest(unittest.TestCase):
    def test_check_diff_lists_the_survivor_and_fails(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            report = root / "report.json"
            diff = root / "diff.txt"
            logdir = root / "log"
            logdir.mkdir()
            report.write_text(json.dumps(_report(killed=1, lived=1, timed_out=0)), encoding="utf-8")
            diff.write_text(
                "diff --git a/internal/oporder/locate.go b/internal/oporder/locate.go\n"
                "+++ b/internal/oporder/locate.go\n"
                "@@ -10,5 +10,5 @@\n"
                "+	if x >= 0 {\n"
                " 	return 1\n"
                "+	return 2\n"
                "+	return 3\n"
                "+	return 4\n"
                "+	return 5\n",
                encoding="utf-8",
            )
            buf = io.StringIO()
            with redirect_stdout(buf):
                code = mutate_guard.check_diff(report, "oporder", diff, "internal/oporder", logdir)
            self.assertEqual(code, 1)
            self.assertIn("locate.go:10", buf.getvalue())
            self.assertIn("LIVED", buf.getvalue())

    def test_check_diff_cmd_lived_exits_zero(self):
        with tempfile.TemporaryDirectory() as td:
            root = Path(td)
            report = root / "report.json"
            diff = root / "diff.txt"
            logdir = root / "log"
            logdir.mkdir()
            report.write_text(
                json.dumps(
                    {
                        "files": [
                            {
                                "file_name": "ready.go",
                                "mutations": [
                                    {
                                        "line": 10,
                                        "column": 2,
                                        "type": "CONDITIONALS_NEGATION",
                                        "status": "LIVED",
                                    }
                                ],
                            }
                        ]
                    }
                ),
                encoding="utf-8",
            )
            diff.write_text(
                "diff --git a/cmd/armature/ready.go b/cmd/armature/ready.go\n"
                "+++ b/cmd/armature/ready.go\n"
                "@@ -10 +10 @@\n"
                "+	if assignedTo != \"\" {\n",
                encoding="utf-8",
            )
            buf = io.StringIO()
            with redirect_stdout(buf):
                code = mutate_guard.check_diff(report, "cmd/armature", diff, "cmd/armature", logdir)
            self.assertEqual(code, 0)
            self.assertIn("ADVISORY:", buf.getvalue())
            self.assertIn("ready.go:10", buf.getvalue())
            self.assertIn("LIVED", buf.getvalue())


class MutantProgressTest(unittest.TestCase):
    def test_counts_report_and_log_lines(self):
        data = {"files": [{"file_name": "a.go", "mutations": [{}, {}, {}]}]}
        self.assertEqual(mutate_guard.count_report_mutants(data), 3)
        text = (
            "Starting...\n"
            "      KILLED CONDITIONALS_BOUNDARY at a.go:1:1\n"
            "      NOT COVERED CONDITIONALS_NEGATION at a.go:2:1\n"
            "Killed: 1, Lived: 0, Not covered: 1\n"
        )
        self.assertEqual(mutate_guard.count_mutant_log(text), 2)


class RelativizeDiffTest(unittest.TestCase):
    def test_keeps_only_the_package_and_strips_its_prefix(self):
        text = (
            "diff --git a/internal/probe/a.go b/internal/probe/a.go\n"
            "--- a/internal/probe/a.go\n"
            "+++ b/internal/probe/a.go\n"
            "@@ -7 +7 @@\n"
            "-	if x > 0 {\n"
            "+	if x >= 0 {\n"
            "diff --git a/internal/other/b.go b/internal/other/b.go\n"
            "--- a/internal/other/b.go\n"
            "+++ b/internal/other/b.go\n"
            "@@ -1 +1 @@\n"
            "-	return 1\n"
            "+	return 2\n"
        )
        got = mutate_guard.relativize_package_diff(text, "internal/probe")
        self.assertIn("+++ b/a.go\n", got)
        self.assertIn("diff --git a/a.go b/a.go\n", got)
        self.assertNotIn("internal/other", got)
        self.assertNotIn("internal/probe", got)

    def test_rename_into_the_package_strips_only_the_new_path(self):
        text = (
            "diff --git a/internal/old/a.go b/internal/new/a.go\n"
            "similarity index 81%\n"
            "rename from internal/old/a.go\n"
            "rename to internal/new/a.go\n"
            "--- a/internal/old/a.go\n"
            "+++ b/internal/new/a.go\n"
            "@@ -6 +6 @@\n"
            "-	return x + 1\n"
            "+	return x + 2\n"
        )
        got = mutate_guard.relativize_package_diff(text, "internal/new")
        self.assertIn("rename to a.go\n", got)
        self.assertIn("rename from internal/old/a.go\n", got)
        self.assertIn("+++ b/a.go\n", got)
        self.assertIn("--- a/internal/old/a.go\n", got)
        self.assertNotIn("rename to internal/new/a.go", got)

    def test_prefix_does_not_match_a_longer_directory_name(self):
        text = (
            "diff --git a/internal/probeextra/a.go b/internal/probeextra/a.go\n"
            "--- a/internal/probeextra/a.go\n"
            "+++ b/internal/probeextra/a.go\n"
            "@@ -1 +1 @@\n"
            "+	return 1\n"
        )
        self.assertEqual(mutate_guard.relativize_package_diff(text, "internal/probe"), "")


if __name__ == "__main__":
    unittest.main()
