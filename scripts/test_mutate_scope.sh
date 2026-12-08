#!/bin/sh
# Prove changed-line scoring against a real gremlins run.
#
# One file has a pre-existing survivor on an untouched line and two edited
# lines whose mutants are killed. The gate passes. Counting the untouched
# survivor fails it. The context line between the two edits is not scored.

set -eu

script_root=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)

# Scenarios set their own mutation env. CI push exports
# ARMATURE_MUTATE_BASE=<pre-push sha>, which no scratch repo here contains,
# and `git rev-parse --verify` accepts a full sha that is absent.
unset ARMATURE_MUTATE_BASE GITHUB_BASE_REF ARMATURE_MUTATE_SKIP_WITHOUT_BASE \
	ARMATURE_MUTATE_CMD_CAP_SEC ARMATURE_MUTATE_KILL_GRACE_SEC \
	ARMATURE_MUTATE_INTERNAL_BUDGET_SEC ARMATURE_MUTATE_CONFIG

# Stock macOS has no timeout(1); Homebrew coreutils installs gtimeout.
if command -v timeout >/dev/null 2>&1; then
	timeout_bin=timeout
elif command -v gtimeout >/dev/null 2>&1; then
	timeout_bin=gtimeout
else
	echo "FAIL: timeout(1) or gtimeout is required to prove the mutate caps" >&2
	exit 1
fi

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

# A gremlins that is already running is killed when the cap elapses.
# The skip is advisory: the script still exits 0.
live_repo=$(mktemp -d)
git -C "$live_repo" init -q
git -C "$live_repo" config user.email scope@example.com
git -C "$live_repo" config user.name scope
mkdir -p "$live_repo/cmd/armature"
printf 'module example.com/probe\n\ngo 1.22\n' >"$live_repo/go.mod"
printf 'package main\nfunc F(x int) int {\n\tif x > 0 {\n\t\treturn 1\n\t}\n\treturn 0\n}\n' >"$live_repo/cmd/armature/a.go"
git -C "$live_repo" add .
git -C "$live_repo" commit -q -m init
printf 'package main\nfunc F(x int) int {\n\tif x >= 0 {\n\t\treturn 1\n\t}\n\treturn 0\n}\n' >"$live_repo/cmd/armature/a.go"
git -C "$live_repo" add .
git -C "$live_repo" commit -q -m change
live_base=$(git -C "$live_repo" rev-parse HEAD~1)
live_bin=$(mktemp -d)
cat >"$live_bin/gremlins" <<'EOF'
#!/bin/sh
sleep 30
EOF
chmod +x "$live_bin/gremlins"
live_start=$(date +%s)
if PATH="$live_bin:$PATH" ARMATURE_MUTATE_BASE="$live_base" ARMATURE_MUTATE_CMD_CAP_SEC=2 "$script_root/scripts/mutate-changed.sh" "$live_repo" >"$live_repo/out" 2>&1; then
	grep -q "cmd mutation skipped: wall-clock cap 2s" "$live_repo/out"
else
	echo "FAIL: a running cmd gremlins past the cap should be skipped and exit 0" >&2
	cat "$live_repo/out" >&2
	exit 1
fi
live_elapsed=$(( $(date +%s) - live_start ))
if [ "$live_elapsed" -ge 20 ]; then
	echo "FAIL: cmd cap did not bound the run (${live_elapsed}s)" >&2
	exit 1
fi
rm -rf "$live_repo" "$live_bin"
echo "OK: cmd wall-clock cap kills a running gremlins and exits 0 (${live_elapsed}s)"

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

# An ARMATURE_MUTATE_BASE that names a commit this repo does not have (a full
# sha, a short sha, or a ref) is a missing base too, not a later
# `fatal: bad object` from git diff.
absent_repo=$(mktemp -d)
git -C "$absent_repo" init -q
git -C "$absent_repo" config user.email scope@example.com
git -C "$absent_repo" config user.name scope
git -C "$absent_repo" commit -q --allow-empty -m init
for absent_base in ffffffffffffffffffffffffffffffffffffffff ffffffff nosuchref; do
	if ARMATURE_MUTATE_BASE="$absent_base" ARMATURE_MUTATE_SKIP_WITHOUT_BASE=1 "$script_root/scripts/mutate-changed.sh" "$absent_repo" >"$absent_repo/out" 2>&1; then
		grep -q "base ${absent_base} is absent; skipping" "$absent_repo/out" || {
			echo "FAIL: absent base ${absent_base} should skip when ARMATURE_MUTATE_SKIP_WITHOUT_BASE=1" >&2
			cat "$absent_repo/out" >&2
			exit 1
		}
	else
		echo "FAIL: absent base ${absent_base} should skip when ARMATURE_MUTATE_SKIP_WITHOUT_BASE=1" >&2
		cat "$absent_repo/out" >&2
		exit 1
	fi
	if ARMATURE_MUTATE_BASE="$absent_base" "$script_root/scripts/mutate-changed.sh" "$absent_repo" >"$absent_repo/out" 2>&1; then
		echo "FAIL: absent base ${absent_base} must fail when the skip flag is unset" >&2
		cat "$absent_repo/out" >&2
		exit 1
	fi
	if ! grep -q "mutation base ${absent_base} is not in this repo" "$absent_repo/out"; then
		echo "FAIL: absent base ${absent_base} did not take the missing-base error path" >&2
		cat "$absent_repo/out" >&2
		exit 1
	fi
	if grep -q "fatal: bad object" "$absent_repo/out"; then
		echo "FAIL: absent base ${absent_base} reached git diff (fatal: bad object)" >&2
		cat "$absent_repo/out" >&2
		exit 1
	fi
done
rm -rf "$absent_repo"
echo "OK: absent full sha, short sha, and ref bases take the missing-base path"

# A mutant on an untouched line of a changed file is not executed.
# The two edited lines are.
exec_repo=$(mktemp -d)
git -C "$exec_repo" init -q
git -C "$exec_repo" config user.email scope@example.com
git -C "$exec_repo" config user.name scope
mkdir -p "$exec_repo/internal/scopeprobe"
printf 'module example.com/probe\n\ngo 1.22\n' >"$exec_repo/go.mod"
cat >"$exec_repo/internal/scopeprobe/a.go" << 'EOF'
package scopeprobe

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
cat >"$exec_repo/internal/scopeprobe/a_test.go" << 'EOF'
package scopeprobe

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
git -C "$exec_repo" add .
git -C "$exec_repo" commit -q -m init
python3 - "$exec_repo" << 'PY'
import pathlib, sys
root = pathlib.Path(sys.argv[1])
p = root / "internal/scopeprobe/a.go"
p.write_text(p.read_text().replace("\tif x > 0 {\n", "\tif x >= 0 {\n", 1).replace("\treturn x - 1\n", "\treturn x - 2\n", 1))
t = root / "internal/scopeprobe/a_test.go"
t.write_text(t.read_text().replace("F(0) != -1", "F(0) != 1").replace("F(-1) != -2", "F(-1) != -3"))
PY
git -C "$exec_repo" add .
git -C "$exec_repo" commit -q -m change
exec_base=$(git -C "$exec_repo" rev-parse HEAD~1)
if ! ARMATURE_MUTATE_BASE="$exec_base" "$script_root/scripts/mutate-changed.sh" "$exec_repo" >"$exec_repo/out" 2>&1; then
	echo "FAIL: added-line execution fixture should pass" >&2
	cat "$exec_repo/out" >&2
	exit 1
fi
python3 - "$exec_repo/mutesting-report/changed-internal-scopeprobe.json" << 'PY'
import json, sys
data = json.loads(open(sys.argv[1], encoding="utf-8").read())
rows = []
for src in data["files"]:
    if not src["file_name"].endswith("a.go"):
        continue
    for mut in src["mutations"]:
        rows.append((mut["line"], mut["status"]))
untouched = [status for line, status in rows if line == 4]
edited = [status for line, status in rows if line in (7, 10)]
if not untouched or any(status != "SKIPPED" for status in untouched):
    raise SystemExit(f"FAIL: untouched line was executed: {rows}")
if not edited or any(status == "SKIPPED" for status in edited):
    raise SystemExit(f"FAIL: edited line was not executed: {rows}")
print("OK: untouched mutant was not executed; edited lines were")
PY
rm -rf "$exec_repo"

# A rename git can prove keeps the unchanged line out of execution.
# The edited line still runs.
move_repo=$(mktemp -d)
git -C "$move_repo" init -q
git -C "$move_repo" config user.email scope@example.com
git -C "$move_repo" config user.name scope
mkdir -p "$move_repo/internal/old"
printf 'module example.com/probe\n\ngo 1.22\n' >"$move_repo/go.mod"
cat >"$move_repo/internal/old/a.go" << 'EOF'
package scopeprobe

func F(x int) int {
	if x > 100 {
		return 0
	}
	return x + 1
}
EOF
cat >"$move_repo/internal/old/a_test.go" << 'EOF'
package scopeprobe

import "testing"

func TestF(t *testing.T) {
	if F(2) != 3 {
		t.Fatal()
	}
}
EOF
git -C "$move_repo" add .
git -C "$move_repo" commit -q -m init
mkdir -p "$move_repo/internal/kept"
git -C "$move_repo" mv internal/old/a.go internal/kept/a.go
git -C "$move_repo" mv internal/old/a_test.go internal/kept/a_test.go
python3 - "$move_repo" << 'PY'
import pathlib, sys
root = pathlib.Path(sys.argv[1])
p = root / "internal/kept/a.go"
p.write_text(p.read_text().replace("\treturn x + 1\n", "\treturn x + 2\n", 1))
t = root / "internal/kept/a_test.go"
t.write_text(t.read_text().replace("F(2) != 3", "F(2) != 4"))
PY
git -C "$move_repo" add .
git -C "$move_repo" commit -q -m move
move_base=$(git -C "$move_repo" rev-parse HEAD~1)
if ! ARMATURE_MUTATE_BASE="$move_base" "$script_root/scripts/mutate-changed.sh" "$move_repo" >"$move_repo/out" 2>&1; then
	echo "FAIL: renamed package with one edited line should pass" >&2
	cat "$move_repo/out" >&2
	exit 1
fi
python3 - "$move_repo/mutesting-report/changed-internal-kept.json" << 'PY'
import json, sys
data = json.loads(open(sys.argv[1], encoding="utf-8").read())
rows = []
for src in data["files"]:
    if not src["file_name"].endswith("a.go"):
        continue
    for mut in src["mutations"]:
        rows.append((mut["line"], mut["status"]))
untouched = [status for line, status in rows if line == 4]
edited = [status for line, status in rows if line == 7]
if not untouched or any(status != "SKIPPED" for status in untouched):
    raise SystemExit(f"FAIL: move detection still executed the untouched line: {rows}")
if not edited or any(status == "SKIPPED" for status in edited):
    raise SystemExit(f"FAIL: the edited line of a move was not executed: {rows}")
print("OK: detected move executes the edited line only")
PY
rm -rf "$move_repo"

# A gremlins process that exits on its own is reaped and is not a cap skip.
# kill -0 stays true for a zombie; that must not burn the cmd cap.
fast_repo=$(mktemp -d)
git -C "$fast_repo" init -q
git -C "$fast_repo" config user.email scope@example.com
git -C "$fast_repo" config user.name scope
mkdir -p "$fast_repo/cmd/armature"
printf 'module example.com/probe\n\ngo 1.22\n' >"$fast_repo/go.mod"
printf 'package main\nfunc F(x int) int {\n\tif x > 0 {\n\t\treturn 1\n\t}\n\treturn 0\n}\n' >"$fast_repo/cmd/armature/a.go"
git -C "$fast_repo" add .
git -C "$fast_repo" commit -q -m init
printf 'package main\nfunc F(x int) int {\n\tif x >= 0 {\n\t\treturn 1\n\t}\n\treturn 0\n}\n' >"$fast_repo/cmd/armature/a.go"
git -C "$fast_repo" add .
git -C "$fast_repo" commit -q -m change
fast_base=$(git -C "$fast_repo" rev-parse HEAD~1)
fast_bin=$(mktemp -d)
cat >"$fast_bin/gremlins" << 'EOF'
#!/bin/sh
if [ -n "${ARMATURE_MUTATE_GUARD_DIR:-}" ]; then
	printf 'baseline\n0\n\n' >"$ARMATURE_MUTATE_GUARD_DIR/rec.fast"
fi
out=""
prev=""
for arg in "$@"; do
	if [ "$prev" = "--output" ]; then
		out=$arg
	fi
	prev=$arg
done
if [ -n "$out" ]; then
	printf '%s\n' '{"files":[]}' >"$out"
fi
exit 0
EOF
chmod +x "$fast_bin/gremlins"
fast_start=$(date +%s)
if ! PATH="$fast_bin:$PATH" \
	ARMATURE_MUTATE_BASE="$fast_base" \
	ARMATURE_MUTATE_CMD_CAP_SEC=8 \
	"$timeout_bin" 20 "$script_root/scripts/mutate-changed.sh" "$fast_repo" >"$fast_repo/out" 2>&1; then
	echo "FAIL: a gremlins process that exits 0 should not fail cmd" >&2
	cat "$fast_repo/out" >&2
	exit 1
fi
fast_elapsed=$(( $(date +%s) - fast_start ))
if [ "$fast_elapsed" -gt 4 ]; then
	echo "FAIL: exit-0 gremlins was treated as still running (${fast_elapsed}s)" >&2
	cat "$fast_repo/out" >&2
	exit 1
fi
if grep -q "cmd mutation skipped" "$fast_repo/out"; then
	echo "FAIL: exit-0 gremlins was reported as a cap skip" >&2
	cat "$fast_repo/out" >&2
	exit 1
fi
echo "OK: exit-0 gremlins is reaped and cmd is not skipped (${fast_elapsed}s)"
rm -rf "$fast_repo" "$fast_bin"

# A cmd child that ignores SIGTERM is killed with the process group, both when
# the leader also ignores TERM and when the leader exits on TERM first.
# The skip stays advisory and the script returns.
term_repo=$(mktemp -d)
git -C "$term_repo" init -q
git -C "$term_repo" config user.email scope@example.com
git -C "$term_repo" config user.name scope
mkdir -p "$term_repo/cmd/armature"
printf 'module example.com/probe\n\ngo 1.22\n' >"$term_repo/go.mod"
printf 'package main\nfunc F(x int) int {\n\tif x > 0 {\n\t\treturn 1\n\t}\n\treturn 0\n}\n' >"$term_repo/cmd/armature/a.go"
git -C "$term_repo" add .
git -C "$term_repo" commit -q -m init
printf 'package main\nfunc F(x int) int {\n\tif x >= 0 {\n\t\treturn 1\n\t}\n\treturn 0\n}\n' >"$term_repo/cmd/armature/a.go"
git -C "$term_repo" add .
git -C "$term_repo" commit -q -m change
term_base=$(git -C "$term_repo" rev-parse HEAD~1)
term_bin=$(mktemp -d)
term_child=$term_repo/child.pid
cat >"$term_bin/gremlins" << 'EOF'
#!/bin/sh
if [ -n "${ARMATURE_TEST_LEADER_EXITS:-}" ]; then
	trap 'exit 0' TERM
else
	trap '' TERM INT
fi
python3 - << 'PY' &
import os, signal, time
signal.signal(signal.SIGTERM, signal.SIG_IGN)
signal.signal(signal.SIGINT, signal.SIG_IGN)
open(os.environ["ARMATURE_TEST_CHILD_PID"], "w").write(str(os.getpid()))
time.sleep(300)
PY
echo $$ >"$ARMATURE_TEST_LEADER_PID"
wait
EOF
chmod +x "$term_bin/gremlins"
term_leader=$term_repo/leader.pid
term_cap=1
term_grace=1
for term_mode in leader-ignores leader-exits; do
rm -f "$term_child" "$term_leader"
leader_exits=""
if [ "$term_mode" = leader-exits ]; then
	leader_exits=1
fi
term_start=$(date +%s)
if PATH="$term_bin:$PATH" \
	ARMATURE_MUTATE_BASE="$term_base" \
	ARMATURE_MUTATE_CMD_CAP_SEC=$term_cap \
	ARMATURE_MUTATE_KILL_GRACE_SEC=$term_grace \
	ARMATURE_TEST_CHILD_PID="$term_child" \
	ARMATURE_TEST_LEADER_PID="$term_leader" \
	ARMATURE_TEST_LEADER_EXITS="$leader_exits" \
	"$timeout_bin" 20 "$script_root/scripts/mutate-changed.sh" "$term_repo" >"$term_repo/out" 2>&1; then
	grep -q "cmd mutation skipped: wall-clock cap ${term_cap}s" "$term_repo/out"
else
	echo "FAIL: TERM-ignoring cmd gremlins should be skipped and exit 0" >&2
	cat "$term_repo/out" >&2
	exit 1
fi
term_elapsed=$(( $(date +%s) - term_start ))
term_limit=$((term_cap + term_grace + 3))
if [ "$term_elapsed" -gt "$term_limit" ]; then
	echo "FAIL: TERM-ignoring child outlived cap+grace (${term_elapsed}s > ${term_limit}s)" >&2
	exit 1
fi
python3 - "$term_child" "$term_leader" "$term_mode" << 'PY'
import os, sys
import subprocess
def alive(path):
    pid = open(path, encoding="utf-8").read().strip()
    out = subprocess.run(["ps", "-o", "stat=", "-p", pid], capture_output=True, text=True).stdout.strip()
    return out != "" and out[0] not in ("Z", "X")
child, leader = sys.argv[1], sys.argv[2]
if alive(child) or alive(leader):
    raise SystemExit(f"FAIL: TERM-ignoring process group is still alive ({sys.argv[3]})")
print(f"OK: TERM-ignoring process group was killed within cap+grace ({sys.argv[3]})")
PY
done
rm -rf "$term_repo" "$term_bin"

# A tiny internal budget fails the gate. It names the package and the
# mutants done/left, and it does not skip internal.
bud_repo=$(mktemp -d)
git -C "$bud_repo" init -q
git -C "$bud_repo" config user.email scope@example.com
git -C "$bud_repo" config user.name scope
mkdir -p "$bud_repo/internal/budgetprobe"
printf 'module example.com/probe\n\ngo 1.22\n' >"$bud_repo/go.mod"
printf 'package budgetprobe\nfunc F(x int) int {\n\treturn x + 1\n}\n' >"$bud_repo/internal/budgetprobe/a.go"
git -C "$bud_repo" add .
git -C "$bud_repo" commit -q -m init
printf 'package budgetprobe\nfunc F(x int) int {\n\treturn x + 2\n}\n' >"$bud_repo/internal/budgetprobe/a.go"
git -C "$bud_repo" add .
git -C "$bud_repo" commit -q -m change
bud_base=$(git -C "$bud_repo" rev-parse HEAD~1)
bud_bin=$(mktemp -d)
bud_child=$bud_repo/child.pid
cat >"$bud_bin/gremlins" << 'EOF'
#!/bin/sh
dry=0
out=""
prev=""
for arg in "$@"; do
	if [ "$arg" = "--dry-run" ]; then
		dry=1
	fi
	if [ "$prev" = "--output" ]; then
		out=$arg
	fi
	prev=$arg
done
if [ "$dry" -eq 1 ]; then
	printf '%s\n' '{"files":[{"file_name":"a.go","mutations":[{},{},{}]}]}' >"$out"
	exit 0
fi
printf '%s\n' "      KILLED CONDITIONALS_BOUNDARY at a.go:1:1"
trap '' TERM INT
python3 - << 'PY' &
import os, signal, time
signal.signal(signal.SIGTERM, signal.SIG_IGN)
signal.signal(signal.SIGINT, signal.SIG_IGN)
open(os.environ["ARMATURE_TEST_CHILD_PID"], "w").write(str(os.getpid()))
time.sleep(300)
PY
wait
EOF
chmod +x "$bud_bin/gremlins"
bud_start=$(date +%s)
if PATH="$bud_bin:$PATH" \
	ARMATURE_MUTATE_BASE="$bud_base" \
	ARMATURE_MUTATE_INTERNAL_BUDGET_SEC=2 \
	ARMATURE_MUTATE_KILL_GRACE_SEC=1 \
	ARMATURE_TEST_CHILD_PID="$bud_child" \
	"$timeout_bin" 20 "$script_root/scripts/mutate-changed.sh" "$bud_repo" >"$bud_repo/out" 2>&1; then
	echo "FAIL: internal budget must exit non-zero" >&2
	cat "$bud_repo/out" >&2
	exit 1
fi
bud_elapsed=$(( $(date +%s) - bud_start ))
if ! grep -q "FAIL: internal mutation budget 2s exceeded on internal/budgetprobe: mutants done=1 left=2" "$bud_repo/out"; then
	echo "FAIL: internal budget message missing" >&2
	cat "$bud_repo/out" >&2
	exit 1
fi
if grep -q "internal mutation skipped" "$bud_repo/out"; then
	echo "FAIL: internal budget must not skip the phase" >&2
	exit 1
fi
if [ "$bud_elapsed" -gt 12 ]; then
	echo "FAIL: internal budget did not stop the run (${bud_elapsed}s)" >&2
	exit 1
fi
python3 - "$bud_child" << 'PY'
import os, sys
pid = open(sys.argv[1], encoding="utf-8").read().strip()
stat = f"/proc/{pid}/stat"
if not os.path.exists(stat):
    raise SystemExit(0)
data = open(stat, encoding="utf-8", errors="replace").read()
state = data[data.rfind(")") + 2 :].split()[0]
if state not in ("Z", "X"):
    raise SystemExit(f"FAIL: budget child still alive ({state})")
PY
echo "OK: internal budget fails closed and names mutants done/left (${bud_elapsed}s)"
rm -rf "$bud_repo" "$bud_bin"

# Package tests clear the environment and call git. The diff shim is on PATH
# for the whole unleash, so those calls must still reach real git.
shim_dir=$(mktemp -d)
real_git=$(command -v git)
cp "$script_root/scripts/mutate_git_diff.sh" "$shim_dir/git"
printf '%s\n' "$real_git" >"$shim_dir/git.real"
chmod +x "$shim_dir/git"
if ! env -u ARMATURE_REAL_GIT PATH="$shim_dir:$PATH" git rev-parse --is-inside-work-tree >"$shim_dir/out" 2>"$shim_dir/err"; then
	echo "FAIL: git shim broke a cleared-environment git command" >&2
	cat "$shim_dir/err" >&2
	exit 1
fi
if ! grep -qx true "$shim_dir/out"; then
	echo "FAIL: cleared-environment git did not run real git" >&2
	cat "$shim_dir/out" "$shim_dir/err" >&2
	exit 1
fi
echo "OK: diff shim forwards ordinary git calls when the environment is cleared"
rm -rf "$shim_dir"