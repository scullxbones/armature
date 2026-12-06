#!/bin/sh
# Run gremlins on one tree and refuse results that are not real test kills.
#
# Usage: scripts/mutate-tree.sh <label> <package>
# Example: scripts/mutate-tree.sh internal ./internal

set -eu

if [ "$#" -ne 2 ]; then
	echo "usage: mutate-tree.sh <label> <package>" >&2
	exit 2
fi

label="$1"
pkg="$2"
root=$(CDPATH= cd -- "$(dirname "$0")/.." && pwd)
cd "$root"

if ! command -v gremlins >/dev/null 2>&1; then
	echo "gremlins not found. Install with:" >&2
	echo "  go install github.com/go-gremlins/gremlins/cmd/gremlins@v0.6.0" >&2
	exit 1
fi

guarddir=$(mktemp -d)
trap 'rm -rf "$guarddir"' EXIT INT TERM
mkdir -p "$guarddir/log" mutesting-report
cp "$root/scripts/mutate_go_guard.sh" "$guarddir/go"
chmod +x "$guarddir/go"

real_go=$(command -v go)
module_path=$(awk 'NR==1 && $1=="module" { print $2; exit }' go.mod)
export ARMATURE_REAL_GO="$real_go"
export ARMATURE_MODULE_PATH="$module_path"
export ARMATURE_MUTATE_GUARD_DIR="$guarddir/log"
export PATH="$guarddir:$PATH"

# gremlins v0.6.0 resolves `package main` to the module path, and `./cmd` has
# no Go files of its own. The only command package is cmd/armature. Testing
# that directory, plus the shim rewriting the module path to ".", runs the
# real suite. `./cmd` would score every mutant killed on
# "no required module provides package".
if [ "$pkg" = "./cmd" ] || [ "$pkg" = "cmd" ]; then
	pkg="./cmd/armature"
fi

report="mutesting-report/${label}.json"
rm -f "$report"

echo "Running full mutation baseline on ${label}..."
set +e
gremlins --config .gremlins.yaml --silent unleash \
	--threshold-efficacy 0 --threshold-mcover 0 \
	--output "$report" "$pkg"
status=$?
set -e

if ! python3 "$root/scripts/mutate_guard.py" check-log "$guarddir/log"; then
	exit 1
fi

if [ ! -f "$report" ]; then
	echo "FAIL: ${label}: gremlins wrote no report (exit ${status})" >&2
	exit 1
fi

python3 "$root/scripts/mutate_guard.py" check-baseline "$report" "$label"

if [ "$status" -ne 0 ]; then
	exit "$status"
fi
