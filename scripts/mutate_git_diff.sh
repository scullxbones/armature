#!/bin/sh
# PATH shim. Gremlins v0.6.0 runs `git diff --merge-base REF` and treats each
# hunk as a contiguous span of LinesAdded lines. Answer that one argv with the
# precomputed -U0 package-relative diff. Every other git command is real git.
set -u

# Package tests clear the environment and still call git. The gate writes the
# real git path beside this copy so those calls do not die on an unset variable.
real=${ARMATURE_REAL_GIT:-}
if [ -z "$real" ]; then
	# Callers such as adapter tests replace PATH with a single directory, so
	# this fallback cannot use dirname, cat, or anything else outside the shell.
	_path=
	case $0 in
	/*|*/*) _path=${0%/*}/git.real ;;
	esac
	if [ -z "$_path" ] || [ ! -f "$_path" ]; then
		_ifs=$IFS
		IFS=:
		for _dir in $PATH; do
			if [ -n "$_dir" ] && [ -f "$_dir/git.real" ]; then
				_path=$_dir/git.real
				break
			fi
		done
		IFS=$_ifs
	fi
	if [ -n "$_path" ] && [ -f "$_path" ]; then
		IFS= read -r real <"$_path"
	fi
fi
if [ -z "$real" ]; then
	echo "mutate git shim: real git path is unknown" >&2
	exit 1
fi

if [ "${1:-}" = "diff" ] && [ "${2:-}" = "--merge-base" ] && [ "$#" -eq 3 ] && [ -n "${ARMATURE_MUTATE_DIFF_FILE:-}" ]; then
	parent=$(ps -o comm= -p "$PPID" 2>/dev/null | tr -d '[:space:]' || true)
	case "$parent" in
	gremlins*)
		scripts=${ARMATURE_SCRIPTS:?ARMATURE_SCRIPTS is required}
		pkg=${ARMATURE_MUTATE_PKG:?ARMATURE_MUTATE_PKG is required}
		out=$(python3 -c '
import sys
sys.path.insert(0, sys.argv[1])
from mutate_guard import relativize_package_diff
text = open(sys.argv[2], encoding="utf-8").read()
sys.stdout.write(relativize_package_diff(text, sys.argv[3]))
' "$scripts" "$ARMATURE_MUTATE_DIFF_FILE" "$pkg") || exit $?
		if [ -z "$out" ]; then
			echo "mutate git shim: no added-line diff for ${pkg}" >&2
			exit 3
		fi
		printf '%s\n' "$out"
		exit 0
		;;
	esac
fi

exec "$real" "$@"
