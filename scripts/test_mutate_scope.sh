#!/bin/sh
# Prove changed-file scoping against gremlins v0.6.0.
#
# Two Go files, one edited. The unedited file is excluded from unleash.
# Its mutants must not appear in the gremlins report at all.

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

func A(x int) int {
	if x > 0 {
		return x + 1
	}
	return x - 1
}
EOF
cat > b.go << 'EOF'
package probe

func B(x int) int {
	if x > 0 {
		return x + 1
	}
	return x - 1
}
EOF
cat > a_test.go << 'EOF'
package probe

import "testing"

func TestAB(t *testing.T) {
	if A(2) != 3 || B(2) != 3 {
		t.Fatal()
	}
}
EOF
git add .
git commit -q -m init
python3 - << 'PY'
from pathlib import Path
p = Path("a.go")
p.write_text(p.read_text().replace("x > 0", "x >= 0"))
PY
git add a.go
git commit -q -m change

gremlins unleash --dry-run --exclude-files '^b\.go$' --output "$probe/scoped.json" . >/dev/null

python3 - "$probe/scoped.json" << 'PY'
import json
import sys

data = json.loads(open(sys.argv[1], encoding="utf-8").read())
files = {src["file_name"] for src in data["files"]}
if "b.go" in files:
    raise SystemExit(f"FAIL: unchanged file was generated: {sorted(files)}")
if "a.go" not in files:
    raise SystemExit(f"FAIL: changed file produced no mutants: {sorted(files)}")
print("OK: an unchanged file is not generated into the mutation set")
PY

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