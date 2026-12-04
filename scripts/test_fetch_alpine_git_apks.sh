#!/usr/bin/env bash
# Prove fetch-alpine-git-apks.sh names the URL and HTTP status, retries
# transport failures, falls through to the second base, and still fails
# closed when the pinned bytes are missing.
set -euo pipefail

REPO_ROOT="${1:-.}"
REPO_ROOT="$(cd "$REPO_ROOT" && pwd)"
SCRIPT="$REPO_ROOT/scripts/fetch-alpine-git-apks.sh"
PIN="$REPO_ROOT/scripts/alpine-v322-git-apks.sha256"
PRIMARY="https://dl-cdn.alpinelinux.org/alpine/v3.22/main/x86_64"
FALLBACK="https://dl-4.alpinelinux.org/alpine/v3.22/main/x86_64"

FAILURES=0
pass() { echo "  PASS: $1"; }
fail() { echo "  FAIL: $1"; FAILURES=$((FAILURES + 1)); }

if [[ ! -x "$SCRIPT" ]]; then
  echo "FAIL: $SCRIPT is not executable"
  exit 1
fi
if [[ ! -f "$PIN" ]]; then
  echo "FAIL: missing $PIN"
  exit 1
fi

WORKDIR=$(mktemp -d)
trap 'rm -rf "$WORKDIR"' EXIT

sha() { sha256sum "$1" | awk 'NR==1 { print $1 }'; }

printf 'pinned-bytes\n' > "$WORKDIR/good.apk"
GOOD_SHA=$(sha "$WORKDIR/good.apk")
FN="demo-1.0-r0.apk"
printf '%s  %s\n' "$GOOD_SHA" "$FN" > "$WORKDIR/sums"

new_curl() {
  local mode="$1"
  local curl_bin="$WORKDIR/curl-$mode"
  cat > "$curl_bin" <<EOF
#!/bin/bash
set -euo pipefail
dest=""
url=""
args=("\$@")
i=0
while [[ \$i -lt \${#args[@]} ]]; do
  a="\${args[\$i]}"
  case "\$a" in
    -o)
      i=\$((i + 1))
      dest="\${args[\$i]}"
      ;;
    -w|-A|--connect-timeout|--max-time|--retry|--max-redirs|--proto-redir)
      i=\$((i + 1))
      ;;
    -*)
      ;;
    *)
      url="\$a"
      ;;
  esac
  i=\$((i + 1))
done
printf '%s\n' "\$url" >> "$WORKDIR/curl-log"
mode="$mode"
case "\$mode" in
  both-404)
    printf '%s' "404"
    exit 0
    ;;
  fallback-ok)
    case "\$url" in
      "$PRIMARY/$FN")
        printf '%s' "404"
        exit 0
        ;;
      "$FALLBACK/$FN")
        cp "$WORKDIR/good.apk" "\$dest"
        printf '%s' "200"
        exit 0
        ;;
    esac
    printf '%s' "404"
    exit 0
    ;;
  retry-then-ok)
    n=\$(grep -c . "$WORKDIR/curl-log" || true)
    if [[ "\$n" -eq 1 ]]; then
      exit 28
    fi
    cp "$WORKDIR/good.apk" "\$dest"
    printf '%s' "200"
    exit 0
    ;;
  bad-then-ok)
    case "\$url" in
      "$PRIMARY/$FN")
        printf 'not-the-apk\n' > "\$dest"
        printf '%s' "200"
        exit 0
        ;;
      "$FALLBACK/$FN")
        cp "$WORKDIR/good.apk" "\$dest"
        printf '%s' "200"
        exit 0
        ;;
    esac
    printf '%s' "404"
    exit 0
    ;;
  bad-only)
    printf 'not-the-apk\n' > "\$dest"
    printf '%s' "200"
    exit 0
    ;;
  *)
    echo "stub curl: unknown mode \$mode" >&2
    exit 99
    ;;
esac
EOF
  chmod +x "$curl_bin"
  printf '%s\n' "$curl_bin"
}

run_fetch() {
  local mode="$1"
  shift
  local dest="$WORKDIR/dest-$mode"
  rm -rf "$dest"
  : > "$WORKDIR/curl-log"
  set +e
  env -u ALPINE_APK_BASE_URL -u ALPINE_APK_FALLBACK_URLS \
    ALPINE_APK_SUMS="$WORKDIR/sums" \
    ALPINE_APK_CURL="$(new_curl "$mode")" \
    ALPINE_APK_FETCH_ATTEMPTS="${ALPINE_APK_FETCH_ATTEMPTS_OVERRIDE:-4}" \
    ALPINE_APK_FETCH_BACKOFF_SECS=0 \
    "$@" \
    bash "$SCRIPT" "$dest" >"$WORKDIR/out" 2>"$WORKDIR/err"
  RUN_STATUS=$?
  set -e
  RUN_OUT=$(cat "$WORKDIR/out")
  RUN_ERR=$(cat "$WORKDIR/err")
  RUN_LOG=$(cat "$WORKDIR/curl-log")
}

count_url() {
  local url="$1" n
  n=$(grep -c -F "$url" "$WORKDIR/curl-log" || true)
  printf '%s\n' "$n"
}

echo "Test 1: committed pins are the current v3.22 openssl builds..."
if grep -q 'libcrypto3-3.5.9-r2.apk' "$PIN"; then
  fail "pin still names deleted libcrypto3-3.5.9-r2.apk"
elif grep -q 'libssl3-3.5.9-r2.apk' "$PIN"; then
  fail "pin still names libssl3-3.5.9-r2.apk"
elif ! grep -q '^762d658b351f5854816a2586af41b0f260797359208c29bf211aabf592829ae9  libcrypto3-3.5.10-r0.apk$' "$PIN"; then
  fail "libcrypto3-3.5.10-r0 pin missing"
elif ! grep -q '^15d086380f44305b1d40ebed3baeaa27985a7db03045dc0c0e3f586baac71da6  libssl3-3.5.10-r0.apk$' "$PIN"; then
  fail "libssl3-3.5.10-r0 pin missing"
elif ! grep -q '^42f4573799ffce0c7dd4954d2247eb882eb87360dc18637930624484ecfd1c90  git-2.49.1-r0.apk$' "$PIN"; then
  fail "git-2.49.1-r0 pin drifted"
else
  pass "openssl pins are 3.5.10-r0 and git stays 2.49.1-r0"
fi

echo "Test 2: 404 on every base names each URL and HTTP status and fails..."
run_fetch both-404
if [[ "$RUN_STATUS" -eq 0 ]]; then
  fail "404 fetch exited 0"
elif [[ "$RUN_OUT" == *"OK:"* ]]; then
  fail "404 fetch printed OK"
elif [[ "$RUN_ERR" != *"FAIL ${PRIMARY}/${FN} HTTP 404"* ]]; then
  fail "stderr missing primary URL and HTTP 404: $RUN_ERR"
elif [[ "$RUN_ERR" != *"FAIL ${FALLBACK}/${FN} HTTP 404"* ]]; then
  fail "stderr missing fallback URL and HTTP 404: $RUN_ERR"
elif [[ "$RUN_ERR" != *"required apk ${FN} not fetched"* ]]; then
  fail "stderr did not fail closed on the missing apk: $RUN_ERR"
elif [[ "$(count_url "${PRIMARY}/${FN}")" != "1" ]]; then
  fail "primary 404 was retried ($(count_url "${PRIMARY}/${FN}") calls)"
elif [[ "$(count_url "${FALLBACK}/${FN}")" != "1" ]]; then
  fail "fallback 404 count was $(count_url "${FALLBACK}/${FN}")"
else
  pass "404 names both URLs once and exits non-zero"
fi

echo "Test 3: primary 404 then fallback bytes that match the pin..."
run_fetch fallback-ok
if [[ "$RUN_STATUS" -ne 0 ]]; then
  fail "fallback fetch exited $RUN_STATUS: $RUN_ERR"
elif [[ "$RUN_OUT" != *"OK: alpine git apk set verified"* ]]; then
  fail "fallback fetch did not verify: $RUN_OUT"
elif [[ "$(sha "$WORKDIR/dest-fallback-ok/$FN")" != "$GOOD_SHA" ]]; then
  fail "fallback wrote the wrong bytes"
else
  pass "checksum-matching fallback is accepted"
fi

echo "Test 4: a transport error is retried on the same URL..."
ALPINE_APK_FETCH_ATTEMPTS_OVERRIDE=4 run_fetch retry-then-ok ALPINE_APK_BASE_URL="$PRIMARY"
if [[ "$RUN_STATUS" -ne 0 ]]; then
  fail "retry fetch exited $RUN_STATUS: $RUN_ERR"
elif [[ "$RUN_ERR" != *"FAIL ${PRIMARY}/${FN} curl exit 28 HTTP none"* ]]; then
  fail "transport failure did not name URL and curl exit: $RUN_ERR"
elif [[ "$(count_url "${PRIMARY}/${FN}")" != "2" ]]; then
  fail "transport retry count was $(count_url "${PRIMARY}/${FN}")"
elif [[ "$RUN_LOG" == *"$FALLBACK"* ]]; then
  fail "explicit base still called the default fallback"
else
  pass "transport error retries the same URL and then verifies"
fi

echo "Test 5: checksum mismatch is not retried; the next base can still match..."
run_fetch bad-then-ok
if [[ "$RUN_STATUS" -ne 0 ]]; then
  fail "mismatch-then-fallback exited $RUN_STATUS: $RUN_ERR"
elif [[ "$RUN_ERR" != *"checksum mismatch for ${PRIMARY}/${FN}"* ]]; then
  fail "mismatch did not name the URL: $RUN_ERR"
elif [[ "$(count_url "${PRIMARY}/${FN}")" != "1" ]]; then
  fail "checksum mismatch retried the same URL"
elif [[ "$(sha "$WORKDIR/dest-bad-then-ok/$FN")" != "$GOOD_SHA" ]]; then
  fail "accepted the mismatched bytes"
else
  pass "checksum mismatch skips that URL and can use the next base"
fi

echo "Test 6: a lone bad download still fails the required apk..."
run_fetch bad-only ALPINE_APK_BASE_URL="$PRIMARY"
if [[ "$RUN_STATUS" -eq 0 ]]; then
  fail "bad bytes exited 0"
elif [[ "$RUN_OUT" == *"OK:"* ]]; then
  fail "bad bytes printed OK"
elif [[ "$RUN_ERR" != *"checksum mismatch for ${PRIMARY}/${FN}"* ]]; then
  fail "bad bytes did not report the URL: $RUN_ERR"
elif [[ "$RUN_ERR" != *"required apk ${FN} not fetched"* ]]; then
  fail "bad bytes did not fail closed: $RUN_ERR"
else
  pass "checksum mismatch with no other base fails"
fi

echo "Test 7: an http base is refused before curl..."
run_fetch both-404 ALPINE_APK_BASE_URL="http://dl-cdn.alpinelinux.org/alpine/v3.22/main/x86_64"
if [[ "$RUN_STATUS" -eq 0 ]]; then
  fail "http base exited 0"
elif [[ "$RUN_ERR" != *"refusing non-https"* ]]; then
  fail "http base was not refused: $RUN_ERR"
elif [[ -s "$WORKDIR/curl-log" ]]; then
  fail "http base still invoked curl: $RUN_LOG"
else
  pass "non-https base is refused"
fi

if [[ "$FAILURES" -ne 0 ]]; then
  echo "FAIL: $FAILURES fetch-alpine-git-apks test(s) failed"
  exit 1
fi
echo "OK: fetch-alpine-git-apks"
