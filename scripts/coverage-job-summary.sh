#!/bin/bash
# Record cmd and internal coverage in the check-core job summary, then exit
# with coverage-check.sh's status. Percentages are written before that exit
# so a floor failure still leaves them in the summary.
#
# A missing profile exits 0 and leaves the summary unchanged: coverage did
# not run, and an earlier step already failed the job.
#
# Usage: coverage-job-summary.sh [repo-root] [profile]
# Writes $GITHUB_STEP_SUMMARY when that variable is set.
set -euo pipefail

SCRIPT_DIR=$(cd "$(dirname "$0")" && pwd)
REPO_ROOT="${1:-.}"
PROFILE="${2:-$REPO_ROOT/coverage.out}"
SUMMARY="${GITHUB_STEP_SUMMARY:-}"

if [ ! -f "$PROFILE" ]; then
    echo "no coverage profile at $PROFILE; job summary unchanged"
    exit 0
fi

set +e
log=$("$SCRIPT_DIR/coverage-check.sh" "$REPO_ROOT" "$PROFILE" 2>&1)
st=$?
set -e
printf '%s\n' "$log"

cmd=$(printf '%s\n' "$log" | sed -n 's/^cmd coverage: \([0-9][0-9]*\.[0-9][0-9]\)%$/\1/p')
int=$(printf '%s\n' "$log" | sed -n 's/^internal coverage: \([0-9][0-9]*\.[0-9][0-9]\)%$/\1/p')
if [ -z "$cmd" ] || [ -z "$int" ] || [ "$cmd" != "${cmd%%$'\n'*}" ] || [ "$int" != "${int%%$'\n'*}" ]; then
    echo "FAIL: coverage-check.sh did not print cmd and internal percentages" >&2
    exit 1
fi

line=$(printf 'cmd coverage: %s%%. internal coverage: %s%%.\n' "$cmd" "$int")
printf '%s' "$line"
if [ -n "$SUMMARY" ]; then
    printf '%s' "$line" >> "$SUMMARY"
fi
exit "$st"
