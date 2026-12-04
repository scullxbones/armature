#!/usr/bin/env bash
# Download the closed Alpine v3.22 git .apk set and require the pinned sha256.
#
# A deleted filename (Alpine keeps only the latest build on a stable branch)
# is a hard failure. curl --retry-all-errors is intentionally not used: it
# retries HTTP 404 and the -f/-s flags hide the URL. Every failed attempt
# logs the exact URL and HTTP status. Transport failures are retried on that
# URL. 404, 410, and a checksum mismatch move on to the next base. When
# ALPINE_APK_BASE_URL is unset, dl-4.alpinelinux.org is the second base.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
SUMS="${ALPINE_APK_SUMS:-$ROOT/scripts/alpine-v322-git-apks.sha256}"
PRIMARY="${ALPINE_APK_BASE_URL:-https://dl-cdn.alpinelinux.org/alpine/v3.22/main/x86_64}"
CURL="${ALPINE_APK_CURL:-curl}"
DEST="${1:-}"

fail() {
  echo "FAIL: $*" >&2
  exit 1
}

require_uint() {
  local name="$1" value="$2" min="$3" max="$4" n
  case "$value" in
    ''|*[!0-9]*) fail "$name must be an integer (got $value)" ;;
  esac
  n=$((10#$value))
  if [[ "$n" -lt "$min" || "$n" -gt "$max" ]]; then
    fail "$name must be between $min and $max (got $value)"
  fi
  printf '%s\n' "$n"
}

ATTEMPTS=$(require_uint ALPINE_APK_FETCH_ATTEMPTS "${ALPINE_APK_FETCH_ATTEMPTS:-4}" 1 8)
BACKOFF=$(require_uint ALPINE_APK_FETCH_BACKOFF_SECS "${ALPINE_APK_FETCH_BACKOFF_SECS:-1}" 0 30)

if [ -z "$DEST" ]; then
  echo "FAIL: usage: fetch-alpine-git-apks.sh <dest-dir>" >&2
  exit 2
fi
if [ ! -f "$SUMS" ]; then
  fail "missing checksums $SUMS"
fi
command -v "$CURL" >/dev/null 2>&1 || fail "curl is required ($CURL)"
command -v sha256sum >/dev/null 2>&1 || fail "sha256sum is required"

is_sha256() {
  local s="$1"
  [[ ${#s} -eq 64 ]] || return 1
  case "$s" in
    *[!0-9a-f]*) return 1 ;;
  esac
  return 0
}

file_sha256() {
  sha256sum "$1" | awk 'NR==1 { print $1 }'
}

PRIMARY="${PRIMARY%/}"
BASES=("$PRIMARY")
if [[ -n "${ALPINE_APK_FALLBACK_URLS+x}" ]]; then
  for extra in $ALPINE_APK_FALLBACK_URLS; do
    BASES+=("${extra%/}")
  done
elif [[ -z "${ALPINE_APK_BASE_URL+x}" ]]; then
  BASES+=("https://dl-4.alpinelinux.org/alpine/v3.22/main/x86_64")
fi

download_pinned() {
  local want="$1" fn="$2" base url attempt delay partial http rc got err
  if [[ -f "$fn" ]] && is_sha256 "$(file_sha256 "$fn")" && [[ "$(file_sha256 "$fn")" == "$want" ]]; then
    return 0
  fi
  rm -f "$fn"
  for base in "${BASES[@]}"; do
    case "$base" in
      https://*) ;;
      *) fail "refusing non-https apk base $base" ;;
    esac
    url="${base}/${fn}"
    attempt=1
    delay=$BACKOFF
    while [[ "$attempt" -le "$ATTEMPTS" ]]; do
      echo "alpine apk: attempt ${attempt}/${ATTEMPTS} ${url}" >&2
      partial="${fn}.partial"
      err="${fn}.err"
      rm -f "$partial" "$err"
      set +e
      http=$("$CURL" -sS \
        --connect-timeout 15 \
        --max-time 60 \
        --retry 0 \
        --max-redirs 5 \
        --proto-redir =https \
        -L \
        -A armature-fetch-alpine-git-apks \
        -o "$partial" \
        -w '%{http_code}' \
        "$url" 2>"$err")
      rc=$?
      set -e
      http=$(printf '%s' "$http" | tr -cd '0-9')
      if [[ "$rc" -ne 0 ]]; then
        echo "alpine apk: FAIL ${url} curl exit ${rc} HTTP ${http:-none}" >&2
        if [[ -s "$err" ]]; then
          cat "$err" >&2
        fi
        rm -f "$partial" "$err"
        if [[ "$attempt" -lt "$ATTEMPTS" ]]; then
          sleep "$delay"
          delay=$((delay * 2))
        fi
        attempt=$((attempt + 1))
        continue
      fi
      rm -f "$err"
      if [[ "$http" == "404" || "$http" == "410" ]]; then
        echo "alpine apk: FAIL ${url} HTTP ${http}" >&2
        rm -f "$partial"
        break
      fi
      if [[ "$http" != "200" ]]; then
        echo "alpine apk: FAIL ${url} HTTP ${http:-none}" >&2
        rm -f "$partial"
        if [[ "$attempt" -lt "$ATTEMPTS" ]]; then
          sleep "$delay"
          delay=$((delay * 2))
        fi
        attempt=$((attempt + 1))
        continue
      fi
      if [[ ! -s "$partial" ]]; then
        echo "alpine apk: FAIL ${url} HTTP 200 empty body" >&2
        rm -f "$partial"
        break
      fi
      got=$(file_sha256 "$partial")
      if [[ "$got" == "$want" ]]; then
        mv "$partial" "$fn"
        return 0
      fi
      echo "alpine apk: checksum mismatch for ${url}: got ${got} want ${want} (not retrying this URL)" >&2
      rm -f "$partial"
      break
    done
  done
  echo "FAIL: required apk ${fn} not fetched (want sha256 ${want})" >&2
  return 1
}

mkdir -p "$DEST"
cp "$SUMS" "$DEST/SHA256SUMS"

(
  cd "$DEST"
  while IFS= read -r line || [ -n "$line" ]; do
    line=${line%$'\r'}
    case "$line" in
      ''|\#*) continue ;;
    esac
    want="${line%% *}"
    fn="${line##* }"
    is_sha256 "$want" || fail "apk sha256 is not 64 lowercase hex: $want"
    case "$fn" in
      *.apk) ;;
      *) fail "refusing apk filename: $fn" ;;
    esac
    case "$fn" in
      *[/[:space:]]*|..|*..*) fail "refusing apk filename: $fn" ;;
    esac
    download_pinned "$want" "$fn" || exit 1
  done <SHA256SUMS
  grep -vE '^(#|$)' SHA256SUMS | sha256sum -c -
)

echo "OK: alpine git apk set verified in $DEST"
