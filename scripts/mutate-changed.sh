#!/bin/sh
# Changed-line mutation gate for internal/ and cmd/.
#
# Usage: scripts/mutate-changed.sh [code-root]
# Base:  ARMATURE_MUTATE_BASE (CI push uses the pre-push SHA), else
#        origin/$GITHUB_BASE_REF, else origin/main.
#
# Execution is the added lines of `git diff -U0 --find-renames --find-copies`.
# A move counts as added unless that detection says the line was unchanged.
# Gremlins is given that diff with paths relative to the unleashed package,
# because its default diff keeps hunk context and then spans LinesAdded lines
# from the first added line. internal/ is strict. Only the cmd mutant verdict
# is advisory: a red cmd baseline or a gremlins invocation error still fails
# the gate. cmd/ stops after ARMATURE_MUTATE_CMD_CAP_SEC (default 600):
# SIGTERM to the gremlins process group, then SIGKILL after
# ARMATURE_MUTATE_KILL_GRACE_SEC (default 5).
# internal/ fails (it is not skipped) when ARMATURE_MUTATE_INTERNAL_BUDGET_SEC
# (default 900) elapses. The message names the package and mutants done/left.

set -eu

code_root=${1:-.}
root=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
code_root=$(CDPATH= cd -- "$code_root" && pwd)
config=${ARMATURE_MUTATE_CONFIG:-$root/.gremlins.yaml}

zero_sha=0000000000000000000000000000000000000000
if [ -n "${ARMATURE_MUTATE_BASE:-}" ] && [ "$ARMATURE_MUTATE_BASE" != "$zero_sha" ]; then
	base=$ARMATURE_MUTATE_BASE
elif [ -n "${GITHUB_BASE_REF:-}" ]; then
	base="origin/${GITHUB_BASE_REF}"
else
	base=origin/main
fi

cd "$code_root"
# Plain --verify exits 0 for a full 40-hex sha that is not in the repo;
# ^{commit} requires the object to exist and to be a commit.
if ! git rev-parse --verify --quiet "$base^{commit}" >/dev/null; then
	# check-git-floor runs on a checkout that does not fetch origin/main.
	# The mutate CI job fetches its base and must not set this.
	if [ "${ARMATURE_MUTATE_SKIP_WITHOUT_BASE:-}" = "1" ]; then
		echo "changed-code mutation: base ${base} is absent; skipping"
		exit 0
	fi
	echo "FAIL: mutation base ${base} is not in this repo. Fetch it before make mutate." >&2
	exit 1
fi

if ! command -v gremlins >/dev/null 2>&1; then
	echo "gremlins not found. Install with:" >&2
	echo "  go install github.com/go-gremlins/gremlins/cmd/gremlins@v0.6.0" >&2
	exit 1
fi

start=$(date +%s)
guarddir=$(mktemp -d)
finish() {
	rm -rf "$guarddir"
	echo "changed-code mutation wall clock: $(($(date +%s) - start))s"
}
trap finish EXIT INT TERM

diff_file="$guarddir/diff.txt"
git diff -U0 --find-renames --find-copies --merge-base "$base" -- internal cmd >"$diff_file"
packages=$(python3 -c '
import sys
sys.path.insert(0, sys.argv[1])
from mutate_guard import changed_files
text = open(sys.argv[2], encoding="utf-8").read()
pkgs = sorted({path.rsplit("/", 1)[0] for path in changed_files(text)}, key=lambda p: (p.startswith("cmd"), p))
for pkg in pkgs:
    print(pkg)
' "$root/scripts" "$diff_file")

if [ -z "$packages" ]; then
	echo "changed-code mutation: no changed non-test Go lines under internal/ or cmd/"
	exit 0
fi

real_go=$(command -v go)
real_git=$(command -v git)
module_path=$(awk 'NR==1 && $1=="module" { print $2; exit }' "$code_root/go.mod")
cp "$root/scripts/mutate_go_guard.sh" "$guarddir/go"
cp "$root/scripts/mutate_git_diff.sh" "$guarddir/git"
printf '%s\n' "$real_git" >"$guarddir/git.real"
chmod +x "$guarddir/go" "$guarddir/git"
export ARMATURE_REAL_GO="$real_go"
export ARMATURE_REAL_GIT="$real_git"
export ARMATURE_MODULE_PATH="$module_path"
export ARMATURE_MUTATE_GUARD_DIR="$guarddir/log"
export ARMATURE_SCRIPTS="$root/scripts"
export ARMATURE_MUTATE_DIFF_FILE="$diff_file"
mkdir -p "$guarddir/log" "$code_root/mutesting-report"
export PATH="$guarddir:$PATH"

# Do not export ARM_BIN. cmd/armature TestMain rebuilds arm from the module
# it finds by walking up to go.mod, which for a mutant is the gremlins copy.
# The go shim copies that binary onto bin/arm in the same tree. An ARM_BIN
# from the unmutated checkout would hide the mutant from tests that prefer it.
unset ARM_BIN || true
fail=0
# 600s is just above the 490s diff-mode ceiling measured on this 4-core VM.
cmd_cap=${ARMATURE_MUTATE_CMD_CAP_SEC:-600}
kill_grace=${ARMATURE_MUTATE_KILL_GRACE_SEC:-5}
internal_budget=${ARMATURE_MUTATE_INTERNAL_BUDGET_SEC:-900}
cmd_origin=""
internal_origin=""
gremlins_out=""

# kill -0 is true for a zombie. A dead gremlins must not burn the rest of the cap.
# ps -o stat= works on Linux and macOS; /proc does not exist on macOS.
proc_live() {
	_stat=$(ps -o stat= -p "$1" 2>/dev/null) || return 1
	# shellcheck disable=SC2086
	set -- $_stat
	case ${1:-} in
	'' | Z* | X*) return 1 ;;
	esac
	return 0
}

# True while any non-zombie process is left in process group $1.
group_live() {
	ps -A -o pgid=,stat= 2>/dev/null |
		awk -v g="$1" '$1 == g && $2 !~ /^[ZX]/ { found = 1 } END { exit !found }'
}

# TERM the group, wait up to the grace for every member (not just the leader),
# then KILL the group. A leader that exits on TERM must not shield a member
# that ignores it.
stop_group() {
	_pid=$1
	kill -TERM "-$_pid" 2>/dev/null || true
	_deadline=$(( $(date +%s) + kill_grace ))
	while group_live "$_pid"; do
		if [ "$(date +%s)" -ge "$_deadline" ]; then
			break
		fi
		sleep 0.2
	done
	kill -KILL "-$_pid" 2>/dev/null || true
	wait "$_pid" 2>/dev/null || true
}

run_gremlins() {
	_deadline=$1
	shift
	_pidfile=$guarddir/gpid
	rm -f "$_pidfile"
	if [ -n "$gremlins_out" ]; then
		python3 - "$_pidfile" "$@" >"$gremlins_out" 2>&1 << 'PY' &
import os, sys
os.setpgid(0, 0)
with open(sys.argv[1], "w", encoding="utf-8") as fh:
    fh.write(str(os.getpid()))
os.execvp(sys.argv[2], sys.argv[2:])
PY
	else
		python3 - "$_pidfile" "$@" << 'PY' &
import os, sys
os.setpgid(0, 0)
with open(sys.argv[1], "w", encoding="utf-8") as fh:
    fh.write(str(os.getpid()))
os.execvp(sys.argv[2], sys.argv[2:])
PY
	fi
	_child=$!
	_spins=0
	while [ ! -s "$_pidfile" ]; do
		if ! proc_live "$_child"; then
			wait "$_child" 2>/dev/null || true
			status=$?
			timed_out=0
			return 0
		fi
		_spins=$((_spins + 1))
		if [ "$_spins" -gt 100 ]; then
			echo "FAIL: gremlins process group did not start" >&2
			kill -KILL "$_child" 2>/dev/null || true
			wait "$_child" 2>/dev/null || true
			status=1
			timed_out=0
			return 0
		fi
		sleep 0.05
	done
	gpid=$(cat "$_pidfile")
	timed_out=0
	while proc_live "$gpid"; do
		if [ -n "$_deadline" ] && [ "$(date +%s)" -ge "$_deadline" ]; then
			stop_group "$gpid"
			timed_out=1
			status=124
			return 0
		fi
		sleep 0.2
	done
	wait "$gpid"
	status=$?
}

for pkg in $packages; do
	label=$(printf '%s' "$pkg" | tr '/' '-')
	report="$code_root/mutesting-report/changed-${label}.json"
	rm -f "$report"
	# Fresh invocation log so compile sites from one package do not exclude another.
	rm -rf "$guarddir/log"
	mkdir -p "$guarddir/log"
	advisory=0
	case "$pkg" in
	cmd | cmd/*) advisory=1 ;;
	esac
	remain=""
	if [ "$advisory" -eq 1 ]; then
		now=$(date +%s)
		if [ -z "$cmd_origin" ]; then
			cmd_origin=$now
		fi
		used=$((now - cmd_origin))
		if [ "$used" -ge "$cmd_cap" ]; then
			echo "cmd mutation skipped: wall-clock cap ${cmd_cap}s"
			continue
		fi
		remain=$((cmd_cap - used))
	fi
	echo "Running changed-line mutation on ${pkg}..."
	excludes=$(python3 -c '
import os, sys
sys.path.insert(0, sys.argv[1])
from mutate_guard import PLATFORM_EXCLUDE, changed_files, exclude_regexp
root, pkg, diff_path = sys.argv[2], sys.argv[3], sys.argv[4]
changed = changed_files(open(diff_path, encoding="utf-8").read())
prefix = pkg.strip("./")
# CLI --exclude-files replaces the yaml list, so repeat the platform patterns.
args = []
for pattern in PLATFORM_EXCLUDE:
    args.extend(["--exclude-files", pattern])
for dirpath, _dirs, names in os.walk(os.path.join(root, prefix)):
    for name in names:
        if not name.endswith(".go") or name.endswith("_test.go"):
            continue
        full = os.path.relpath(os.path.join(dirpath, name), root).replace(os.sep, "/")
        if full in changed:
            continue
        rel = os.path.relpath(os.path.join(dirpath, name), os.path.join(root, prefix)).replace(os.sep, "/")
        args.extend(["--exclude-files", exclude_regexp(rel)])
print(" ".join(args))
' "$root/scripts" "$code_root" "$pkg" "$diff_file")
	set +e
	# Word-splitting is the argument list printed above. Patterns have no spaces.
	# shellcheck disable=SC2086
	export ARMATURE_MUTATE_PKG=$pkg
	if [ "$advisory" -eq 1 ]; then
		deadline=$(( $(date +%s) + remain ))
		gremlins_out=""
		run_gremlins "$deadline" \
			gremlins --config "$config" --silent unleash \
			--diff "$base" \
			--threshold-efficacy 0 --threshold-mcover 0 \
			--output "$report" \
			$excludes \
			"./$pkg"
	else
		now=$(date +%s)
		if [ -z "$internal_origin" ]; then
			internal_origin=$now
		fi
		used=$((now - internal_origin))
		if [ "$used" -ge "$internal_budget" ]; then
			echo "FAIL: internal mutation budget ${internal_budget}s exceeded on ${pkg}: mutants done=0 left=0" >&2
			exit 1
		fi
		deadline=$((internal_origin + internal_budget))
		dry="$guarddir/dry.json"
		rm -f "$dry"
		gremlins_out="$guarddir/gremlins.out"
		: >"$gremlins_out"
		run_gremlins "$deadline" \
			gremlins --config "$config" unleash --dry-run \
			--diff "$base" \
			--threshold-efficacy 0 --threshold-mcover 0 \
			--output "$dry" \
			$excludes \
			"./$pkg"
		if [ "$timed_out" -eq 1 ]; then
			echo "FAIL: internal mutation budget ${internal_budget}s exceeded on ${pkg}: mutants done=0 left=unknown" >&2
			exit 1
		fi
		if [ "$status" -ne 0 ]; then
			echo "FAIL: ${pkg}: gremlins dry-run exited ${status}" >&2
			if [ -s "$gremlins_out" ]; then
				tail -n 20 "$gremlins_out" >&2
			fi
			fail=1
			continue
		fi
		if [ -f "$dry" ]; then
			total=$(python3 "$root/scripts/mutate_guard.py" count-mutants "$dry")
		else
			total=0
		fi
		: >"$gremlins_out"
		run_gremlins "$deadline" \
			gremlins --config "$config" unleash \
			--diff "$base" \
			--threshold-efficacy 0 --threshold-mcover 0 \
			--output "$report" \
			$excludes \
			"./$pkg"
		if [ "$timed_out" -eq 1 ]; then
			done=$(python3 "$root/scripts/mutate_guard.py" count-log "$gremlins_out")
			left=$((total - done))
			if [ "$left" -lt 0 ]; then
				left=0
			fi
			echo "FAIL: internal mutation budget ${internal_budget}s exceeded on ${pkg}: mutants done=${done} left=${left}" >&2
			exit 1
		fi
	fi
	set -e
	if [ "$status" -eq 124 ]; then
		echo "cmd mutation skipped: wall-clock cap ${cmd_cap}s"
		continue
	fi
	if ! python3 "$root/scripts/mutate_guard.py" check-log "$guarddir/log"; then
		fail=1
		continue
	fi
	if [ ! -f "$report" ]; then
		echo "FAIL: ${pkg}: gremlins wrote no report (exit ${status})" >&2
		fail=1
		continue
	fi
	if [ "$advisory" -eq 1 ]; then
		python3 "$root/scripts/mutate_guard.py" check-diff "$report" "$pkg" "$diff_file" "$pkg" "$guarddir/log" || true
	else
		if ! python3 "$root/scripts/mutate_guard.py" check-diff "$report" "$pkg" "$diff_file" "$pkg" "$guarddir/log"; then
			fail=1
		fi
		if [ "$status" -ne 0 ]; then
			echo "FAIL: ${pkg}: gremlins exited ${status}" >&2
			fail=1
		fi
	fi
done

exit "$fail"
