#!/bin/sh
# Prove changed-line scoring against a real gremlins run.
#
# One file has a pre-existing survivor on an untouched line and two edited
# lines whose mutants are killed. The gate passes. Counting the untouched
# survivor fails it. The context line between the two edits is not scored.

set -eu

script_root=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)

if ! command -v gremlins >/dev/null 2>&1; then
	echo "FAIL: gremlins is required for the scope proof" >&2
	exit 1
fi

probe=$(mktemp -d)
trap 'rm -rf "$probe"' EXIT INT TERM
cd "$probe"
git init -q
git config user.email scope@example.com
git config user.name scope

cat > go.mod << 'EOF'
module example.com/probe

go 1.22
EOF
cat > a.go << 'EOF'
package probe

func F(x int) int {
	if x > 100 {
		return 0
	}
	if x > 0 {
		return x + 1
	}
	return x - 1
}
EOF
cat > a_test.go << 'EOF'
package probe

import "testing"

func TestF(t *testing.T) {
	if F(2) != 3 {
		t.Fatal()
	}
	if F(0) != -1 {
		t.Fatal()
	}
	if F(-1) != -2 {
		t.Fatal()
	}
}
EOF
git add .
git commit -q -m init
python3 - << 'PY'
from pathlib import Path
p = Path("a.go")
p.write_text(p.read_text().replace("\tif x > 0 {\n", "\tif x >= 0 {\n", 1).replace("\treturn x - 1\n", "\treturn x - 2\n", 1))
Path("a_test.go").write_text(Path("a_test.go").read_text().replace("F(0) != -1", "F(0) != 1").replace("F(-1) != -2", "F(-1) != -3"))
PY
git add .
git commit -q -m change

gremlins unleash --workers 2 --threshold-efficacy 0 --threshold-mcover 0 --output "$probe/out.json" . >/dev/null
diff_text=$(git diff -U0 HEAD~1 -- a.go)

python3 - "$script_root/scripts" "$probe/out.json" "$diff_text" << 'PY'
import json
import sys

sys.path.insert(0, sys.argv[1])
from mutate_guard import assess_changed, changed_lines

data = json.loads(open(sys.argv[2], encoding="utf-8").read())
changed = changed_lines(sys.argv[3])
if ("a.go", 7) not in changed or ("a.go", 10) not in changed:
    raise SystemExit(f"FAIL: both edits must be added lines, got {sorted(changed)}")
if ("a.go", 8) in changed or ("a.go", 4) in changed:
    raise SystemExit(f"FAIL: context or untouched line was treated as added: {sorted(changed)}")

raw = []
for src in data["files"]:
    for mut in src["mutations"]:
        raw.append((src["file_name"], mut["line"], mut["status"]))
if not any(line == 4 and status == "LIVED" for _f, line, status in raw):
    raise SystemExit(f"FAIL: fixture lost its untouched survivor: {raw}")

decision = assess_changed(data, changed, "", set())
if not decision.ok:
    raise SystemExit(f"FAIL: untouched survivor was counted: {decision.message('probe')}")
if decision.lived or decision.not_covered or decision.timed_out:
    raise SystemExit(f"FAIL: changed lines were not all killed: {decision.message('probe')}")

counted = assess_changed(data, set(changed) | {("a.go", 4)}, "", set())
if counted.ok or counted.lived < 1:
    raise SystemExit("FAIL: counting the untouched survivor should fail the gate")
print("OK: untouched survivor is ignored; both edits are scored; context is not")
PY

# cmd is advisory and capped. A zero cap skips before gremlins and exits 0.
cap_repo=$(mktemp -d)
git -C "$cap_repo" init -q
git -C "$cap_repo" config user.email scope@example.com
git -C "$cap_repo" config user.name scope
mkdir -p "$cap_repo/cmd/armature"
printf 'module example.com/probe\n\ngo 1.22\n' >"$cap_repo/go.mod"
printf 'package main\nfunc F(x int) int {\n\tif x > 0 {\n\t\treturn 1\n\t}\n\treturn 0\n}\n' >"$cap_repo/cmd/armature/a.go"
git -C "$cap_repo" add .
git -C "$cap_repo" commit -q -m init
printf 'package main\nfunc F(x int) int {\n\tif x >= 0 {\n\t\treturn 1\n\t}\n\treturn 0\n}\n' >"$cap_repo/cmd/armature/a.go"
git -C "$cap_repo" add .
git -C "$cap_repo" commit -q -m change
base=$(git -C "$cap_repo" rev-parse HEAD~1)
if ARMATURE_MUTATE_BASE="$base" ARMATURE_MUTATE_CMD_CAP_SEC=0 "$script_root/scripts/mutate-changed.sh" "$cap_repo" >"$cap_repo/out" 2>&1; then
	grep -q "cmd mutation skipped: wall-clock cap 0s" "$cap_repo/out"
else
	echo "FAIL: cmd cap 0 should skip and exit 0" >&2
	cat "$cap_repo/out" >&2
	exit 1
fi
rm -rf "$cap_repo"
echo "OK: cmd wall-clock cap skips instead of failing"

# check-git-floor does not fetch origin/main. Missing base skips only when
# asked; otherwise it fails before any mutant is scored.
skip_repo=$(mktemp -d)
git -C "$skip_repo" init -q
git -C "$skip_repo" config user.email scope@example.com
git -C "$skip_repo" config user.name scope
git -C "$skip_repo" commit -q --allow-empty -m init
if ARMATURE_MUTATE_SKIP_WITHOUT_BASE=1 "$script_root/scripts/mutate-changed.sh" "$skip_repo" >"$skip_repo/out" 2>&1; then
	grep -q "base origin/main is absent; skipping" "$skip_repo/out"
else
	echo "FAIL: missing origin/main should skip when ARMATURE_MUTATE_SKIP_WITHOUT_BASE=1" >&2
	cat "$skip_repo/out" >&2
	exit 1
fi
if ARMATURE_MUTATE_SKIP_WITHOUT_BASE= "$script_root/scripts/mutate-changed.sh" "$skip_repo" >"$skip_repo/out" 2>&1; then
	echo "FAIL: missing origin/main must fail when the skip flag is unset" >&2
	cat "$skip_repo/out" >&2
	exit 1
fi
grep -q "mutation base origin/main is not in this repo" "$skip_repo/out"
rm -rf "$skip_repo"
echo "OK: missing mutation base fails closed unless check-git-floor skips it"