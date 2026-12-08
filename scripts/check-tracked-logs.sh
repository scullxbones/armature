#!/usr/bin/env bash
# Fail if any *.log file is tracked on this branch.
#
# Run logs are local artifacts: gate output (prfix-gate.log) and ops worker
# logs (ops/<worker-id>.log). Ops logs belong on the _armature branch, and a
# stray copy on main carried /home/brian paths. .gitignore ignores *.log, but
# `git add -f` or a merge can still track one, so this check reads the index.
#
# Usage: scripts/check-tracked-logs.sh [repo-root]
# Fail-closed: a git ls-files error fails the check instead of passing empty.
# Bash 3.2 compatible (no mapfile, no associative arrays).
set -euo pipefail

ROOT="${1:-.}"
cd "$ROOT"

list_tmp=$(mktemp "${TMPDIR:-/tmp}/armature-tracked-logs.XXXXXX")
trap 'rm -f "$list_tmp"' EXIT

if ! git ls-files -z -- '*.log' ':(glob)**/*.log' >"$list_tmp"; then
  echo "FAIL: git ls-files failed in $ROOT; cannot tell whether a *.log is tracked" >&2
  exit 1
fi

found=0
while IFS= read -r -d '' f || [ -n "$f" ]; do
  [ -z "$f" ] && continue
  echo "FAIL: tracked log file: $f" >&2
  found=$((found + 1))
done <"$list_tmp"

if [ "$found" -ne 0 ]; then
  echo "FAIL: $found tracked *.log file(s). Run logs stay untracked on main; remove with: git rm <file>" >&2
  exit 1
fi

echo "OK: no tracked *.log files"
