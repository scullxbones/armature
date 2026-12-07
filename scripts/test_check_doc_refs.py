#!/usr/bin/env python3
"""Fixture proof that check_doc_refs fails on each drift it owns."""

from __future__ import annotations

import importlib.util
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

MODULE_PATH = Path(__file__).with_name("check_doc_refs.py")
SPEC = importlib.util.spec_from_file_location("check_doc_refs", MODULE_PATH)
check_doc_refs = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
sys.modules["check_doc_refs"] = check_doc_refs
SPEC.loader.exec_module(check_doc_refs)

MAKEFILE = """GOLANGCI_LINT_VERSION := v2.14.0
GREMLINS_VERSION      := v0.6.0
GOVULNCHECK_VERSION   := v1.1.4
RIPGREP_VERSION       := 15.2.0
SYFT_VERSION          := v1.55.0
"""

BASE = {
    "Makefile": MAKEFILE,
    "go.mod": "module fixture\n\ngo 1.26.11\n",
    "CONTRIBUTING.md": "- Go 1.26 or later\n",
    "docs/a.md": "See [b](b.md) and [top](../CONTRIBUTING.md#x) and [web](https://example.com).\n",
    "docs/b.md": "b\n",
    ".agents/skills/s/SKILL.md": "Run `.agents/skills/s/run.sh drive` and read `docs/b.md`.\n",
    ".agents/skills/s/run.sh": "#!/bin/sh\n",
    ".github/workflows/ci.yml": 'env:\n  GO_VERSION: "1.26.11"\njobs:\n  a:\n    steps:\n      - with:\n          go-version: ${{ env.GO_VERSION }}\n',
    "scripts/hint.sh": "echo go install example/gremlins@v0.6.0\n",
}


def run(overrides: dict[str, str | None]) -> list[str]:
    files = dict(BASE)
    files.update(overrides)
    with tempfile.TemporaryDirectory() as tmp:
        root = Path(tmp)
        for rel, body in files.items():
            if body is None:
                continue
            path = root / rel
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_text(body, encoding="utf-8")
        subprocess.run(["git", "init", "-q", str(root)], check=True)
        subprocess.run(["git", "-C", str(root), "add", "-A"], check=True)
        return check_doc_refs.problems(root)


class DocRefs(unittest.TestCase):
    def test_clean_fixture_passes(self):
        self.assertEqual(run({}), [])

    def test_link_written_from_repo_root_fails(self):
        # #563: docs/harness-hook.md linked docs/sensitive-environments.md.
        found = run({"docs/a.md": "[b](docs/b.md)\n"})
        self.assertEqual(len(found), 1)
        self.assertIn("docs/a.md:1: link 'docs/b.md' does not resolve (docs/docs/b.md)", found[0])

    def test_links_in_code_and_historical_docs_are_skipped(self):
        found = run({
            "docs/a.md": "```md\n[x](missing.md)\n```\n`[y](missing.md)`\n",
            "docs/dogfood/raw.md": "[x](missing.md)\n",
            "CHANGELOG.md": "[x](missing.md)\n",
        })
        self.assertEqual(found, [])

    def test_moved_agent_script_path_fails(self):
        # #563: the verify skill still named scripts/arm-verify.sh after it moved.
        found = run({".agents/skills/s/SKILL.md": "Preconditions: `scripts/run.sh launch` succeeded.\n"})
        self.assertEqual(len(found), 1)
        self.assertIn(".agents/skills/s/SKILL.md:1: `scripts/run.sh` does not exist", found[0])

    def test_package_symbol_reference_passes(self):
        found = run({".agents/skills/s/SKILL.md": "Use `docs/b.Thing` here.\n", "docs/b/x.md": "x\n"})
        self.assertEqual(found, [])

    def test_stale_tool_quote_fails(self):
        # Split so this file does not quote a stale pin itself.
        stale = "gremlins@" + "v0.5.1"
        found = run({"scripts/hint.sh": f"echo go install example/{stale}\n"})
        self.assertEqual(len(found), 1)
        self.assertIn("quotes gremlins " + "0.5.1; the Makefile pins GREMLINS_VERSION at 0.6.0", found[0])

    def test_tool_quote_forms_match_pin(self):
        body = "golangci-lint v2.14.0\ngolangci-lint-2.14.0-linux-amd64.tar.gz\nGremlins v0.6.0\nsyft_1.55.0\n"
        self.assertEqual(run({"docs/tools.md": body}), [])
        self.assertEqual(len(run({"docs/tools.md": body.replace("2.14.0", "2.13.0")})), 2)

    def test_workflow_go_version_must_match_go_mod(self):
        stale = BASE[".github/workflows/ci.yml"].replace('"1.26.11"', '"1.26.10"')
        found = run({".github/workflows/ci.yml": stale, ".github/workflows/release.yml": "go-version: '1.26.9'\n"})
        self.assertEqual(len(found), 2)
        self.assertIn("ci.yml:2: GO_VERSION '1.26.10' is not go.mod's go 1.26.11", found[0])
        self.assertIn("release.yml:1: go-version '1.26.9'", found[1])

    def test_doc_go_minor_must_match_go_mod(self):
        found = run({"CONTRIBUTING.md": "- Go 1.25 or later\n"})
        self.assertEqual(len(found), 1)
        self.assertIn("'Go 1.25' is not go.mod's go 1.26.11", found[0])

    def test_missing_owner_fails_closed(self):
        self.assertEqual(run({"Makefile": MAKEFILE.replace("SYFT_VERSION", "X")}), ["FAIL: Makefile has no SYFT_VERSION"])
        self.assertEqual(run({"go.mod": "module fixture\n"}), ["FAIL: go.mod has no go line"])


if __name__ == "__main__":
    unittest.main()
