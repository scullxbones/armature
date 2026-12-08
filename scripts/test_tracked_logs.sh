#!/usr/bin/env bash
# Fixture proof for scripts/check-tracked-logs.sh: passes with no tracked
# *.log, fails when a root or nested *.log is tracked (even if ignored), and
# fails closed outside a git work tree.
# Bash 3.2 compatible.
set -euo pipefail

REPO_ROOT="$(cd "${1:-.}" && pwd)"
CHECK="$REPO_ROOT/scripts/check-tracked-logs.sh"
FAILURES=0
WORKDIR=$(mktemp -d "${TMPDIR:-/tmp}/armature-tracked-logs-test.XXXXXX")
trap 'rm -rf "$WORKDIR"' EXIT

FX="$WORKDIR/fixture"
mkdir -p "$FX/ops"
git -C "$FX" init -q -b main
git -C "$FX" config user.email "fixture@example.com"
git -C "$FX" config user.name "fixture"
printf '*.log\n' >"$FX/.gitignore"
printf 'package main\n' >"$FX/main.go"
printf 'notes\n' >"$FX/ops/notes.txt"
git -C "$FX" add -A
git -C "$FX" commit -q -m "feat(FIXTURE): seed"

expect() {
  local name="$1" want="$2" needle="$3" out st
  set +e
  out=$(bash "$CHECK" "$FX" 2>&1)
  st=$?
  set -e
  if [ "$want" = "pass" ] && [ "$st" -eq 0 ] && printf '%s\n' "$out" | grep -qF "$needle"; then
    echo "  PASS: $name"
  elif [ "$want" = "fail" ] && [ "$st" -ne 0 ] && printf '%s\n' "$out" | grep -qF "$needle"; then
    echo "  PASS: $name"
  else
    echo "  FAIL: $name (exit $st)"
    printf '%s\n' "$out"
    FAILURES=$((FAILURES + 1))
  fi
}

echo "Test 1: clean fixture passes..."
expect "clean fixture" pass "OK: no tracked *.log files"

echo "Test 2: ignored but force-added root *.log fails..."
printf 'gate output\n' >"$FX/prfix-gate.log"
git -C "$FX" add -f prfix-gate.log
expect "root log tracked" fail "FAIL: tracked log file: prfix-gate.log"
git -C "$FX" rm -q --cached prfix-gate.log
rm -f "$FX/prfix-gate.log"

echo "Test 3: force-added nested ops/*.log fails..."
printf '[]\n' >"$FX/ops/worker.log"
git -C "$FX" add -f ops/worker.log
expect "nested log tracked" fail "FAIL: tracked log file: ops/worker.log"
git -C "$FX" rm -q --cached ops/worker.log
rm -f "$FX/ops/worker.log"

echo "Test 4: passes again after removal..."
expect "after removal" pass "OK: no tracked *.log files"

echo "Test 5: outside a git work tree fails closed..."
NOGIT="$WORKDIR/nogit"
mkdir -p "$NOGIT"
set +e
out=$(GIT_CEILING_DIRECTORIES="$WORKDIR" bash "$CHECK" "$NOGIT" 2>&1)
st=$?
set -e
if [ "$st" -ne 0 ] && printf '%s\n' "$out" | grep -qF "git ls-files failed"; then
  echo "  PASS: non-repo fails closed"
else
  echo "  FAIL: non-repo (exit $st)"
  printf '%s\n' "$out"
  FAILURES=$((FAILURES + 1))
fi

echo ""
if [ "$FAILURES" -eq 0 ]; then
  echo "All tracked-logs tests passed"
else
  echo "$FAILURES tracked-logs test(s) failed"
  exit 1
fi
