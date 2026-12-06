#!/bin/sh
# Changed-line mutation gate for internal/ and cmd/.
#
# Usage: scripts/mutate-changed.sh [code-root]
# Base:  ARMATURE_MUTATE_BASE (CI push uses the pre-push SHA), else
#        origin/$GITHUB_BASE_REF, else origin/main.
#
# Gremlins v0.6.0 --diff treats the added lines of one hunk as a contiguous
# span, so a context line between two edits is mutated and a later edit in
# that hunk is skipped. This gate mutates changed files instead: one unleash
# per changed package, with every other Go file in that package excluded.
# An unchanged file therefore produces no mutants.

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
if ! git rev-parse --verify --quiet "$base" >/dev/null; then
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
git diff -U0 --merge-base "$base" -- internal cmd >"$diff_file"
packages=$(python3 -c '
import sys
sys.path.insert(0, sys.argv[1])
from mutate_guard import changed_files
text = open(sys.argv[2], encoding="utf-8").read()
pkgs = sorted({path.rsplit("/", 1)[0] for path in changed_files(text)})
for pkg in pkgs:
    print(pkg)
' "$root/scripts" "$diff_file")

if [ -z "$packages" ]; then
	echo "changed-code mutation: no changed non-test Go lines under internal/ or cmd/"
	exit 0
fi

real_go=$(command -v go)
module_path=$(awk 'NR==1 && $1=="module" { print $2; exit }' "$code_root/go.mod")
cp "$root/scripts/mutate_go_guard.sh" "$guarddir/go"
chmod +x "$guarddir/go"
export ARMATURE_REAL_GO="$real_go"
export ARMATURE_MODULE_PATH="$module_path"
export ARMATURE_MUTATE_GUARD_DIR="$guarddir/log"
mkdir -p "$guarddir/log" "$code_root/mutesting-report"
export PATH="$guarddir:$PATH"

# Do not export ARM_BIN. cmd/armature TestMain rebuilds arm from the module
# it finds by walking up to go.mod, which for a mutant is the gremlins copy.
# The go shim copies that binary onto bin/arm in the same tree. An ARM_BIN
# from the unmutated checkout would hide the mutant from tests that prefer it.
unset ARM_BIN || true
fail=0
for pkg in $packages; do
	label=$(printf '%s' "$pkg" | tr '/' '-')
	report="$code_root/mutesting-report/changed-${label}.json"
	rm -f "$report"
	# Fresh invocation log so compile sites from one package do not exclude another.
	rm -rf "$guarddir/log"
	mkdir -p "$guarddir/log"
	echo "Running changed-file mutation on ${pkg}..."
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
	gremlins --config "$config" --silent unleash \
		--threshold-efficacy 0 --threshold-mcover 0 \
		--output "$report" \
		$excludes \
		"./$pkg"
	status=$?
	set -e
	if ! python3 "$root/scripts/mutate_guard.py" check-log "$guarddir/log"; then
		fail=1
		continue
	fi
	if [ ! -f "$report" ]; then
		echo "FAIL: ${pkg}: gremlins wrote no report (exit ${status})" >&2
		fail=1
		continue
	fi
	if ! python3 "$root/scripts/mutate_guard.py" check-diff "$report" "$pkg" "$diff_file" "$pkg" "$guarddir/log"; then
		fail=1
	fi
	if [ "$status" -ne 0 ]; then
		echo "FAIL: ${pkg}: gremlins exited ${status}" >&2
		fail=1
	fi
done

exit "$fail"
