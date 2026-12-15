#!/bin/bash

set -euo pipefail

REPO_ROOT="${1:-.}"
REPO_ROOT="$(cd "$REPO_ROOT" && pwd)"
CI_YML="$REPO_ROOT/.github/workflows/ci.yml"
MAKEFILE="$REPO_ROOT/Makefile"
SCRIPT="$REPO_ROOT/scripts/test_check_jobs.sh"

FAILURES=0

run_make() {
    env -u MAKEFLAGS -u MAKEOVERRIDES -u MFLAGS make -C "$REPO_ROOT" -s "$@"
}

fail() {
    echo "  FAIL: $1"
    FAILURES=$((FAILURES + 1))
}

pass() {
    echo "  PASS: $1"
}

echo "Test 1: make print-check-jobs emits one record per CHECK_JOBS id..."

PRINT_OUT=$(mktemp)
PRINT_ERR=$(mktemp)
IDS=()
set +e
run_make print-check-jobs >"$PRINT_OUT" 2>"$PRINT_ERR"
PRINT_STATUS=$?
set -e

if [[ $PRINT_STATUS -ne 0 ]]; then
    fail "print-check-jobs exited $PRINT_STATUS"
    cat "$PRINT_ERR"
else
    while IFS= read -r line; do
        case "$line" in
            job\ *)
                id="${line#job }"
                if [[ -z "$id" || "$id" == *" "* ]]; then
                    fail "print-check-jobs job line is not a single id: $line"
                else
                    IDS+=("$id")
                fi
                ;;
        esac
    done < "$PRINT_OUT"
    if [[ ${#IDS[@]} -eq 0 ]]; then
        fail "print-check-jobs printed no job records"
        echo "stdout:"
        cat "$PRINT_OUT"
    else
        UNIQUE=$(printf '%s\n' "${IDS[@]}" | sort -u | wc -l | tr -d ' ')
        if [[ "$UNIQUE" -ne "${#IDS[@]}" ]]; then
            fail "print-check-jobs repeated a job id"
        else
            pass "print-check-jobs ids: ${IDS[*]}"
        fi
    fi
fi
rm -f "$PRINT_OUT" "$PRINT_ERR"

echo "Test 2: ci.yml make check-job jobs match print-check-jobs (no check, no needs)..."

PARSE_RESULT=$(python3 - "$CI_YML" "${IDS[@]+"${IDS[@]}"}" <<'PY'
import re
import sys
from pathlib import Path

ci_path = Path(sys.argv[1])
expected = sys.argv[2:]
text = ci_path.read_text()
lines = text.splitlines()

if "@latest" in text:
    print("FAIL: ci.yml still contains @latest")
    sys.exit(1)

jobs = {}
current = None
buf = []
in_jobs = False
for line in lines:
    if not in_jobs:
        if line == "jobs:" or line.startswith("jobs:"):
            in_jobs = True
        continue
    if line[:1] not in (" ", "\t", "") and line.strip() and not line.strip().startswith("#"):
        break
    m = re.match(r"^  ([A-Za-z0-9_-]+):\s*$", line)
    if m:
        if current is not None:
            jobs[current] = buf
        current = m.group(1)
        buf = []
        continue
    if current is not None:
        buf.append(line)
if current is not None:
    jobs[current] = buf

if "check" in jobs:
    print("FAIL: leftover job id 'check' exists")
    sys.exit(1)

fanout = {}
for jid, body in jobs.items():
    make_runs = []
    for raw in body:
        stripped = raw.strip()
        if stripped.startswith("#"):
            continue
        m = re.match(r"^(?:-\s*)?run:\s*(.*)$", stripped)
        if not m:
            continue
        val = m.group(1).strip()
        if val.startswith("make ") or val == "make":
            make_runs.append(val)
    if any(r.startswith("make check-job") for r in make_runs):
        fanout[jid] = (body, make_runs)

got = sorted(fanout)
want = sorted(expected)
if got != want:
    print(f"FAIL: check-job jobs {got} != print-check-jobs {want}")
    sys.exit(1)

for jid, (body, make_runs) in fanout.items():
    # Lean (b): check-static alone may also run commit-subjects-check (exactly once).
    want_runs = [f"make check-job JOB={jid}"]
    if jid == "check-static":
        want_runs = ["make commit-subjects-check", f"make check-job JOB={jid}"]
    if make_runs != want_runs:
        print(f"FAIL: job {jid} make steps {make_runs!r} want exactly {want_runs!r}")
        sys.exit(1)
    for raw in body:
        stripped = raw.strip()
        if stripped.startswith("#"):
            continue
        if stripped == "needs:" or stripped.startswith("needs:"):
            print(f"FAIL: job {jid} has needs:")
            sys.exit(1)
        if stripped == "paths:" or stripped.startswith("paths:"):
            print(f"FAIL: job {jid} has paths:")
            sys.exit(1)
    blob = "\n".join(body)
    if jid in ("check-core", "check-static") and "ripgrep" not in blob:
        print(f"FAIL: job {jid} must install ripgrep (ubuntu-latest has no rg; git-test-hermetic and test-check-jobs need it)")
        sys.exit(1)

print("PASS")
PY
) && PARSE_STATUS=0 || PARSE_STATUS=$?

if [[ $PARSE_STATUS -eq 0 ]]; then
    pass "ci.yml check-job jobs are ${IDS[*]:-?} with JOB=<id>, no needs/paths, no leftover check"
else
    fail "${PARSE_RESULT:-ci.yml parse failed}"
fi

echo "Test 3: Makefile check target has no prerequisites..."

CHECK_LINE=$(awk '/^check:/{print; exit}' "$MAKEFILE")
if [[ -z "$CHECK_LINE" ]]; then
    fail "Makefile has no check: target"
elif [[ "$CHECK_LINE" != "check:" ]]; then
    fail "check has prerequisites ($CHECK_LINE); make -j check would fan out in-process"
else
    pass "check has no prerequisites"
fi

echo "Test 4: check-job rejects empty and unknown JOB..."

set +e
EMPTY_OUT=$(run_make check-job JOB= 2>&1)
EMPTY_STATUS=$?
BOGUS_OUT=$(run_make check-job JOB=not-a-job 2>&1)
BOGUS_STATUS=$?
set -e

if [[ $EMPTY_STATUS -eq 0 ]]; then
    fail "check-job with empty JOB exited 0"
else
    pass "empty JOB exits $EMPTY_STATUS"
fi
if [[ $BOGUS_STATUS -eq 0 ]]; then
    fail "check-job JOB=not-a-job exited 0"
else
    pass "unknown JOB exits $BOGUS_STATUS"
fi
if echo "$BOGUS_OUT" | rg -q "not-a-job"; then
    pass "unknown JOB names the rejected id"
else
    fail "unknown JOB output does not name not-a-job: $BOGUS_OUT"
fi

echo "Test 4b: check-job rejects Make-filter wildcard JOB values..."
for pat in '%' 'check-%' 'mut%'; do
    set +e
    WILD_OUT=$(run_make check-job JOB="$pat" 2>&1)
    WILD_STATUS=$?
    set -e
    if [[ $WILD_STATUS -eq 0 ]]; then
        fail "check-job JOB=$pat exited 0 (wildcard must not hollow-succeed)"
        echo "$WILD_OUT"
    else
        pass "JOB=$pat exits $WILD_STATUS"
    fi
done

echo "Test 5: ubuntu test-os skips make test-ci except os-matrix-only..."

OS_RESULT=$(python3 - "$CI_YML" <<'PY'
import re
import sys
from pathlib import Path

text = Path(sys.argv[1]).read_text()
lines = text.splitlines()
jobs = {}
current = None
buf = []
in_jobs = False
for line in lines:
    if not in_jobs:
        if line == "jobs:" or line.startswith("jobs:"):
            in_jobs = True
        continue
    if line[:1] not in (" ", "\t", "") and line.strip() and not line.strip().startswith("#"):
        break
    m = re.match(r"^  ([A-Za-z0-9_-]+):\s*$", line)
    if m:
        if current is not None:
            jobs[current] = buf
        current = m.group(1)
        buf = []
        continue
    if current is not None:
        buf.append(line)
if current is not None:
    jobs[current] = buf

body = jobs.get("test-os")
if body is None:
    print("FAIL: no test-os job")
    sys.exit(1)

steps = []
cur = []
for raw in body:
    if re.match(r"^      - ", raw):
        if cur:
            steps.append(cur)
        cur = [raw]
    elif cur:
        cur.append(raw)
if cur:
    steps.append(cur)

saw_test_ci = False
for step in steps:
    blob = "\n".join(step)
    if not re.search(r"(?:^|\n)\s*(?:-\s*)?run:\s*make test-ci\b", blob):
        continue
    saw_test_ci = True
    ifs = [ln.strip() for ln in step if ln.strip().startswith("if:")]
    joined = " ".join(ifs)
    if "Linux" not in joined:
        print("FAIL: make test-ci step has no Linux exclusion in if:")
        sys.exit(1)
    if "os-matrix-only" not in joined:
        print("FAIL: Linux test-ci skip does not restore tests when os-matrix-only (tag releases skip check-core)")
        sys.exit(1)
    if "||" not in joined and "||" not in blob:
        print(f"FAIL: make test-ci if: must OR os-matrix-only with the Linux skip ({joined})")
        sys.exit(1)

if not saw_test_ci:
    print("FAIL: test-os never runs make test-ci (windows/macos must keep it)")
    sys.exit(1)
print("PASS")
PY
) && OS_STATUS=0 || OS_STATUS=$?

if [[ $OS_STATUS -eq 0 ]]; then
    pass "test-os skips Linux test-ci on PRs and restores it for os-matrix-only"
else
    fail "${OS_RESULT:-test-os assertion failed}"
fi

echo "Test 5c: mq/** pushes run the same jobs; mutation base is merge-base; land/release stay quiet..."

MQ_RESULT=$(python3 - "$REPO_ROOT" <<'PY'
import re
import sys
from pathlib import Path

root = Path(sys.argv[1])
ci = (root / ".github/workflows/ci.yml").read_text()
release = (root / ".github/workflows/release.yml").read_text()
land = (root / ".github/workflows/arm-land.yml").read_text()

head, sep, _jobs_rest = ci.partition("\njobs:\n")
if not sep:
    print("FAIL: ci.yml has no jobs: block")
    sys.exit(1)
if re.search(r"(?m)^concurrency:", head):
    print("FAIL: ci.yml must not set a concurrency group (mq and main would cancel each other)")
    sys.exit(1)

branches = re.search(
    r"(?m)^  push:\n    branches:\n((?:      - .*\n)+)",
    head,
)
if not branches:
    print("FAIL: ci.yml push.branches list missing")
    sys.exit(1)
listed = []
for ln in branches.group(1).splitlines():
    if not ln.strip():
        continue
    listed.append(re.sub(r"^\s+- ", "", ln).strip().strip("'\""))
if listed != ["main", "mq/**"]:
    print(f"FAIL: push.branches want ['main', 'mq/**'], got {listed}")
    sys.exit(1)

lines = ci.splitlines()
jobs = {}
current = None
buf = []
in_jobs = False
for line in lines:
    if not in_jobs:
        if line == "jobs:" or line.startswith("jobs:"):
            in_jobs = True
        continue
    if line[:1] not in (" ", "\t", "") and line.strip() and not line.strip().startswith("#"):
        break
    m = re.match(r"^  ([A-Za-z0-9_-]+):\s*$", line)
    if m:
        if current is not None:
            jobs[current] = buf
        current = m.group(1)
        buf = []
        continue
    if current is not None:
        buf.append(line)
if current is not None:
    jobs[current] = buf

for jid, body in jobs.items():
    for raw in body:
        if raw.startswith("    if:"):
            if "os-matrix-only" not in raw or "github.ref" in raw or "mq/" in raw:
                print(f"FAIL: job {jid} if would skip an mq push: {raw.strip()}")
                sys.exit(1)

mutate = "\n".join(jobs.get("mutate", []))
if "git merge-base HEAD origin/main" not in mutate:
    print("FAIL: mutate job must resolve merge-base of HEAD and origin/main on mq pushes")
    sys.exit(1)
if "startsWith(github.ref, 'refs/heads/mq/')" not in mutate:
    print("FAIL: mutate job must branch on refs/heads/mq/")
    sys.exit(1)
if "!startsWith(github.ref, 'refs/heads/mq/')" not in mutate:
    print("FAIL: non-mq pushes must keep the pre-push SHA path")
    sys.exit(1)
if "github.event.before" not in mutate:
    print("FAIL: main pushes must still export github.event.before")
    sys.exit(1)
if "all-zero SHA" not in mutate or "*[!0]*)" not in mutate:
    print("FAIL: mq mutation base must reject an all-zero id of either hash width")
    sys.exit(1)
if "${base}^{commit}" not in mutate:
    print("FAIL: mq mutation base must be peeled with ^{commit}")
    sys.exit(1)

steps = []
cur = []
for raw in jobs.get("mutate", []):
    if re.match(r"^      - ", raw):
        if cur:
            steps.append(cur)
        cur = [raw]
    elif cur:
        cur.append(raw)
if cur:
    steps.append(cur)
saw_make = False
for step in steps:
    blob = "\n".join(step)
    if not re.search(r"(?:^|\n)\s*(?:-\s*)?run:\s*make check-job JOB=mutate\b", blob):
        continue
    saw_make = True
    if "ARMATURE_MUTATE_BASE" in blob:
        print("FAIL: make mutate step must not set ARMATURE_MUTATE_BASE (it would override the mq GITHUB_ENV base)")
        sys.exit(1)
if not saw_make:
    print("FAIL: mutate job missing make check-job JOB=mutate")
    sys.exit(1)

static = "\n".join(jobs.get("check-static", []))
if "github.event_name == 'pull_request'" not in static:
    print("FAIL: commit-subjects must stay pull_request-only (mq pushes skip the empty-range and update-branch false fail)")
    sys.exit(1)

for label, text in (("release.yml", release), ("arm-land.yml", land)):
    if "mq/" in text:
        print(f"FAIL: {label} must not trigger on mq branches")
        sys.exit(1)
if re.search(r"(?m)^    branches:", release):
    print("FAIL: release.yml push must stay tag-only")
    sys.exit(1)
if re.search(r"(?m)^  push:", land):
    print("FAIL: arm-land.yml must not run on push")
    sys.exit(1)

print("PASS")
PY
) && MQ_STATUS=0 || MQ_STATUS=$?

if [[ $MQ_STATUS -eq 0 ]]; then
    pass "mq/** push keeps every job, sets the mutation merge-base, and does not run land or release"
else
    fail "${MQ_RESULT:-mq push workflow assertion failed}"
fi

echo "Test 5b: test-os uploads go test JSON and keeps diagnose-on-failure..."

JSON_RESULT=$(python3 - "$CI_YML" <<'PY'
import re
import sys
from pathlib import Path

text = Path(sys.argv[1]).read_text()
if "retention-days: 14" not in text:
    print("FAIL: go test JSON artifact retention is not 14 days")
    sys.exit(1)
if "actions/upload-artifact@" not in text:
    print("FAIL: test-os does not upload a go test JSON artifact")
    sys.exit(1)
if "TEST_JSON_OUT" not in text:
    print("FAIL: Test step does not set TEST_JSON_OUT for the JSON artifact")
    sys.exit(1)
if not re.search(r"(?m)^\s*- name: Diagnose cmd/armature failures\s*$", text):
    print("FAIL: diagnose cmd/armature step is missing")
    sys.exit(1)
if "go test -count=1 -timeout 25m -v ./cmd/armature/" not in text:
    print("FAIL: diagnose rerun of ./cmd/armature/ changed")
    sys.exit(1)
print("PASS")
PY
) && JSON_STATUS=0 || JSON_STATUS=$?

if [[ $JSON_STATUS -eq 0 ]]; then
    pass "test-os keeps diagnose rerun and uploads go-test JSON (14d)"
else
    fail "${JSON_RESULT:-test-os JSON artifact assertion failed}"
fi

echo "Test 6: CHECK_INSTALL_TOOLS installs checksum-verified GitHub binaries, not go install golangci-lint..."

if rg -n 'CHECK_INSTALL_TOOLS' "$MAKEFILE" | rg -q 'go install.*golangci'; then
    fail "Makefile still go-installs golangci-lint on the CHECK_INSTALL_TOOLS path"
else
    pass "CHECK_INSTALL_TOOLS path does not go install golangci-lint"
fi
if ! rg -q 'install-\$\$t-release' "$MAKEFILE"; then
    fail "check-job CHECK_INSTALL_TOOLS path must call install-<tool>-release"
else
    pass "check-job installs tools via install-<tool>-release"
fi
if ! rg -q 'install-verified-github-release.sh' "$MAKEFILE"; then
    fail "Makefile must invoke install-verified-github-release.sh"
else
    pass "Makefile uses install-verified-github-release.sh"
fi
if ! rg -q 'checksum mismatch' "$REPO_ROOT/scripts/install-verified-github-release.sh"; then
    fail "installer must fail on checksum mismatch"
else
    pass "installer mentions checksum mismatch failure"
fi
if rg -q -- '--retry[[:space:]]+0' "$REPO_ROOT/scripts/install-verified-github-release.sh"; then
    fail "installer must not pass --retry 0 (that disables HTTP 504 retries)"
else
    pass "installer does not hard-disable curl retries"
fi
if ! rg -q 'ARMATURE_TOOL_FETCH_RETRIES:-30' "$REPO_ROOT/scripts/install-verified-github-release.sh"; then
    fail "installer default ARMATURE_TOOL_FETCH_RETRIES drifted from 30"
else
    pass "installer defaults to 30 extra release-URL attempts"
fi
if ! rg -q 'API_EXTRA_MAX=2' "$REPO_ROOT/scripts/install-verified-github-release.sh"; then
    fail "asset API extra attempts must stay capped at 2 so a dead API falls through"
else
    pass "asset API extra attempts stay capped at 2"
fi
if rg -q 'releases/latest' "$REPO_ROOT/scripts/install-verified-github-release.sh"; then
    fail "installer must not fetch /releases/latest"
else
    pass "installer does not use /releases/latest"
fi
if ! rg -q 'https://api.github.com' "$REPO_ROOT/scripts/install-verified-github-release.sh"; then
    fail "installer must be able to fetch the pinned tag from the GitHub asset API"
else
    pass "installer can fetch the pinned tag via the GitHub asset API"
fi
if rg -q -- '--checksums' "$MAKEFILE"; then
    fail "Makefile must not download a checksum file; digests are scripts/github-release.sha256"
else
    pass "Makefile does not pass --checksums"
fi
if ! rg -q 'wall-clock' "$REPO_ROOT/scripts/install-verified-github-release.sh"; then
    fail "installer must say the retry budget is wall-clock for one artifact"
else
    pass "installer documents the wall-clock artifact budget"
fi
PIN_RESULT=$(python3 - "$MAKEFILE" "$REPO_ROOT/scripts/github-release.sha256" <<'PY'
import re, sys
from pathlib import Path
make = Path(sys.argv[1]).read_text()
pins = Path(sys.argv[2]).read_text().splitlines()
def ver(name):
    m = re.search(rf"^{name}\s*:?=\s*(\S+)", make, re.M)
    if not m:
        raise SystemExit(f"FAIL: missing {name}")
    return m.group(1)
need = [
    ("BurntSushi/ripgrep", ver("RIPGREP_VERSION"), "ripgrep-{v}-x86_64-unknown-linux-musl.tar.gz"),
    ("golangci/golangci-lint", ver("GOLANGCI_LINT_VERSION"), "golangci-lint-{v}-linux-amd64.tar.gz"),
    ("go-gremlins/gremlins", ver("GREMLINS_VERSION"), "gremlins_{v}_linux_amd64.tar.gz"),
    ("anchore/syft", ver("SYFT_VERSION"), "syft_{v}_linux_amd64.tar.gz"),
]
rows = []
for line in pins:
    if not line or line.startswith("#"):
        continue
    parts = line.split()
    if len(parts) != 4 or len(parts[0]) != 64:
        raise SystemExit(f"FAIL: bad pin row: {line}")
    rows.append(parts)
for repo, version, pattern in need:
    plain = version[1:] if version.startswith("v") else version
    filename = pattern.format(v=plain)
    hit = [r for r in rows if r[2] == repo and r[3] == version and r[1] == filename]
    if len(hit) != 1:
        raise SystemExit(f"FAIL: pin table missing {repo} {version} {filename}")
print("PASS")
PY
) && PIN_STATUS=0 || PIN_STATUS=$?
if [[ $PIN_STATUS -eq 0 ]]; then
    pass "github-release.sha256 pins the Makefile tool versions"
else
    fail "${PIN_RESULT:-pin table does not match Makefile versions}"
fi
if ! rg -q 'TOOL_FETCH_RETRIES \?= 30' "$MAKEFILE"; then
    fail "Makefile must set TOOL_FETCH_RETRIES ?= 30"
else
    pass "Makefile sets TOOL_FETCH_RETRIES ?= 30"
fi
env_hits=$(rg -c '\$\(TOOL_FETCH_ENV\)' "$MAKEFILE" || true)
if [[ "${env_hits:-0}" -lt 4 ]]; then
    fail "Makefile must pass TOOL_FETCH_ENV into all four release installers (got ${env_hits:-0})"
else
    pass "Makefile passes bounded retries into release installers"
fi
if rg -q 'go install github.com/golangci/golangci-lint' "$CI_YML"; then
    fail "ci.yml go-installs golangci-lint"
else
    pass "ci.yml does not go install golangci-lint"
fi
if ! awk '/^GOLANGCI_LINT_VERSION[[:space:]]*:?=/{found=1} END{exit found?0:1}' "$MAKEFILE"; then
    fail "GOLANGCI_LINT_VERSION missing from Makefile"
else
    pass "GOLANGCI_LINT_VERSION remains Makefile source of truth"
fi
if rg -n 'version: v2\.14' "$CI_YML"; then
    fail "ci.yml duplicates the golangci-lint version number"
else
    pass "ci.yml does not duplicate GOLANGCI_LINT_VERSION"
fi

echo "Test 6b: tool installs are not backed by a hand-rolled Actions cache..."
if rg -q 'armature/github-releases' "$CI_YML"; then
    fail "ci.yml still caches tool tarballs; download and verify the pin instead"
else
    pass "ci.yml does not cache tool tarballs"
fi

echo "Test 7: GitHub Actions are SHA-pinned with version comments, least privilege, persist-credentials: false..."

SUPPLY_RESULT=$(python3 - "$REPO_ROOT" <<'PY'
import re
import sys
from pathlib import Path

root = Path(sys.argv[1])
workflow_dir = root / ".github" / "workflows"
sha_re = re.compile(r"^[0-9a-f]{40}$")
uses_re = re.compile(r"^(\s*)uses:\s*(.+)$")
problems = []
uses_lines = []

for path in sorted(workflow_dir.glob("*.yml")) + sorted(workflow_dir.glob("*.yaml")):
    text = path.read_text()
    rel = path.relative_to(root).as_posix()
    lines = text.splitlines()
    top_perm = False
    for i, line in enumerate(lines):
        if line.startswith("jobs:"):
            break
        if line == "permissions:" or line.startswith("permissions:"):
            top_perm = True
            window = "\n".join(lines[i:i+8])
            if "contents: read" not in window and "contents: write" not in window:
                problems.append(f"{rel}: top-level permissions missing contents")
            if rel.endswith("ci.yml") and "contents: read" not in window:
                problems.append(f"{rel}: CI top-level permissions must be contents: read")
            if rel.endswith("release.yml") and "contents: read" not in window:
                problems.append(f"{rel}: release.yml top-level permissions must be contents: read (escalate on the release job)")
            break
    if not top_perm:
        problems.append(f"{rel}: missing top-level permissions")

    lines = text.splitlines()
    i = 0
    while i < len(lines):
        m = uses_re.match(lines[i])
        if not m:
            i += 1
            continue
        indent, spec = m.group(1), m.group(2).strip()
        uses_lines.append((rel, spec))
        if spec.startswith("./"):
            i += 1
            continue
        if "@" not in spec:
            problems.append(f"{rel}:{i+1} uses: {spec} is not pinned")
            i += 1
            continue
        action, _, rest = spec.partition("@")
        sha_part, _, comment = rest.partition("#")
        sha_part = sha_part.strip()
        comment = comment.strip()
        if not sha_re.match(sha_part):
            problems.append(f"{rel}:{i+1} uses: {spec} is not a 40-char SHA")
        if not comment:
            problems.append(f"{rel}:{i+1} uses: {spec} missing trailing # vX.Y.Z comment")
        elif not re.search(r"v?\d+", comment):
            problems.append(f"{rel}:{i+1} uses: {spec} comment {comment!r} is not a version")
        if action == "actions/checkout":
            j = i + 1
            block = []
            while j < len(lines) and (not lines[j].strip() or lines[j].startswith(indent + " ") or lines[j].startswith(indent + "\t")):
                block.append(lines[j])
                j += 1
            blob = "\n".join(block)
            if "persist-credentials:" not in blob:
                problems.append(f"{rel}:{i+1} actions/checkout missing persist-credentials")
            elif not re.search(r"persist-credentials:\s*false", blob):
                problems.append(f"{rel}:{i+1} actions/checkout persist-credentials is not false")
        i += 1

if problems:
    print("FAIL")
    for p in problems:
        print(p)
    sys.exit(1)
print("PASS")
PY
) && SUPPLY_STATUS=0 || SUPPLY_STATUS=$?

if [[ $SUPPLY_STATUS -eq 0 ]]; then
    pass "workflows pin actions to SHAs, set permissions, and disable checkout credentials"
else
    fail "${SUPPLY_RESULT:-workflow supply-chain assertions failed}"
fi

echo "Test 8: test_check_jobs.sh is committed executable..."
mode=$(git -C "$REPO_ROOT" ls-files -s -- "scripts/test_check_jobs.sh" | awk '{print $1}')
if [[ "$mode" == "100755" ]]; then
    pass "git mode is 100755"
else
    fail "git mode is '${mode:-missing}', expected 100755 (stage as executable)"
fi
if [[ -x "$SCRIPT" ]]; then
    pass "executable on disk"
else
    fail "not executable on disk"
fi

INSTALL_SCRIPT="$REPO_ROOT/scripts/install-verified-github-release.sh"
INSTALL_TEST="$REPO_ROOT/scripts/test_install_verified_github_release.sh"
install_mode=$(git -C "$REPO_ROOT" ls-files -s -- "scripts/install-verified-github-release.sh" | awk '{print $1}')
if [[ "$install_mode" == "100755" ]]; then
    pass "install-verified-github-release.sh git mode is 100755"
else
    fail "install-verified-github-release.sh git mode is '${install_mode:-missing}', expected 100755"
fi
if [[ -x "$INSTALL_SCRIPT" && -x "$INSTALL_TEST" ]]; then
    pass "install scripts executable on disk"
else
    fail "install scripts not executable on disk"
fi

echo "Test 9: every CI job asserts Git ≥2.34; check-git-2-34 pins exact 2.34.0 source..."

GIT_MIN_RESULT=$(python3 - "$CI_YML" <<'PY'
import re
import sys
from pathlib import Path

text = Path(sys.argv[1]).read_text()
lines = text.splitlines()
jobs = {}
current = None
buf = []
in_jobs = False
for line in lines:
    if not in_jobs:
        if line == "jobs:" or line.startswith("jobs:"):
            in_jobs = True
        continue
    if line[:1] not in (" ", "\t", "") and line.strip() and not line.strip().startswith("#"):
        break
    m = re.match(r"^  ([A-Za-z0-9_-]+):\s*$", line)
    if m:
        if current is not None:
            jobs[current] = "\n".join(buf)
        current = m.group(1)
        buf = []
        continue
    if current is not None:
        buf.append(line)
if current is not None:
    jobs[current] = "\n".join(buf)

if "check-git-2-34" not in jobs:
    print("FAIL: missing check-git-2-34 job")
    sys.exit(1)
for jid, body in jobs.items():
    if "assert-git-min.sh" not in body:
        print(f"FAIL: job {jid} must run scripts/assert-git-min.sh")
        sys.exit(1)
body = jobs["check-git-2-34"]
for needle in (
    "install-git-from-source.sh",
    "GIT_MIN_VERSION",
    "GIT_MIN_TARBALL_SHA256",
    "make check-git-floor",
):
    if needle not in body:
        print(f"FAIL: check-git-2-34 missing {needle}")
        sys.exit(1)
# Lean (b): version-pinned leg must NOT run bare make check / commit-subjects.
cleaned = "\n".join(ln for ln in body.splitlines() if not ln.lstrip().startswith("#"))
if re.search(r"(^|[\s;|&])make check(?!-)($|[\s;|&])", cleaned, re.M):
    print("FAIL: check-git-2-34 must not run bare make check (use check-git-floor)")
    sys.exit(1)
if "commit-subjects-check" in cleaned or "check-commit-subjects" in cleaned:
    print("FAIL: check-git-2-34 must not own commit-subjects (lean b)")
    sys.exit(1)
if "0ce6222bfd31938b29360150286b51c77c643fa97740b1d35b6d1ceef8b0ecd7" not in text:
    print("FAIL: workflow must pin git-2.34.0.tar.gz sha256")
    sys.exit(1)
if "2.34.0" not in text:
    print("FAIL: workflow must name Git 2.34.0")
    sys.exit(1)
print("PASS")
PY
) && GIT_MIN_STATUS=0 || GIT_MIN_STATUS=$?

if [[ $GIT_MIN_STATUS -eq 0 ]]; then
    pass "CI asserts Git floor on every job and pins exact 2.34.0 for check-git-2-34"
else
    fail "${GIT_MIN_RESULT:-git min CI assertions failed}"
fi

for s in assert-git-min.sh install-git-from-source.sh; do
    mode=$(git -C "$REPO_ROOT" ls-files -s -- "scripts/$s" | awk '{print $1}')
    if [[ "$mode" == "100755" ]]; then
        pass "scripts/$s git mode is 100755"
    else
        fail "scripts/$s git mode is '${mode:-missing}', expected 100755"
    fi
    if [[ -x "$REPO_ROOT/scripts/$s" ]]; then
        pass "scripts/$s executable on disk"
    else
        fail "scripts/$s not executable on disk"
    fi
done

echo "Test 10a: assert-git-min rejects prereleases and accepts windows/Apple suffixes..."

ASSERT_GIT_MIN="$REPO_ROOT/scripts/assert-git-min.sh"
AGM_DIR=$(mktemp -d)
write_fake_git() {
    local ver=$1
    cat >"$AGM_DIR/git" <<EOF
#!/bin/sh
echo 'git version ${ver}'
EOF
    chmod +x "$AGM_DIR/git"
}
run_assert_git_min() {
    env PATH="$AGM_DIR:$PATH" bash "$ASSERT_GIT_MIN"
}

write_fake_git "2.34.0"
if ! out=$(run_assert_git_min 2>&1); then
    fail "assert-git-min must accept 2.34.0 (got: $out)"
else
    pass "assert-git-min accepts 2.34.0"
fi

write_fake_git "2.34.0-rc1"
if out=$(run_assert_git_min 2>&1); then
    fail "assert-git-min must reject 2.34.0-rc1 (got: $out)"
else
    pass "assert-git-min rejects 2.34.0-rc1"
fi

write_fake_git "2.35.0-rc1"
if ! out=$(run_assert_git_min 2>&1); then
    fail "assert-git-min must accept 2.35.0-rc1 above floor (got: $out)"
else
    pass "assert-git-min accepts 2.35.0-rc1 above floor"
fi

write_fake_git "2.34.0.windows.1"
if ! out=$(run_assert_git_min 2>&1); then
    fail "assert-git-min must accept 2.34.0.windows.1 (got: $out)"
else
    pass "assert-git-min accepts 2.34.0.windows.1"
fi

write_fake_git "2.43.0 (Apple Git-155)"
if ! out=$(run_assert_git_min 2>&1); then
    fail "assert-git-min must accept Apple Git suffix (got: $out)"
else
    pass "assert-git-min accepts Apple Git suffix"
fi

write_fake_git "2.33.0"
if out=$(run_assert_git_min 2>&1); then
    fail "assert-git-min must reject 2.33.0 (got: $out)"
else
    pass "assert-git-min rejects 2.33.0"
fi
rm -rf "$AGM_DIR"

echo "Test 10: CI jobs whose make targets need origin/main must fetch that ref..."

ORIGIN_MAIN_RESULT=$(python3 - "$CI_YML" <<'PY'
import re
import sys
from pathlib import Path

text = Path(sys.argv[1]).read_text()
lines = text.splitlines()
jobs = {}
current = None
buf = []
in_jobs = False
for line in lines:
    if not in_jobs:
        if line == "jobs:" or line.startswith("jobs:"):
            in_jobs = True
        continue
    if line[:1] not in (" ", "\t", "") and line.strip() and not line.strip().startswith("#"):
        break
    m = re.match(r"^  ([A-Za-z0-9_-]+):\s*$", line)
    if m:
        if current is not None:
            jobs[current] = "\n".join(buf)
        current = m.group(1)
        buf = []
        continue
    if current is not None:
        buf.append(line)
if current is not None:
    jobs[current] = "\n".join(buf)

# Targets that read origin/main (see Makefile check / commit-subjects-check / check-fast).
# Do not match make check-job / check-git-floor when looking for bare make check.
need_re = re.compile(
    r"(^|[\s;|&])make (?:check-fast|commit-subjects-check|check)(?!-)($|[\s;|&])",
    re.MULTILINE,
)
fetch_ok_re = re.compile(
    r"main:refs/remotes/origin/main|fetch-depth:\s*0\b",
)
subjects_re = re.compile(
    r"(^|[\s;|&])make commit-subjects-check($|[\s;|&])",
    re.MULTILINE,
)

needed_by = []
subjects_owners = []
for jid, body in jobs.items():
    cleaned = "\n".join(
        ln for ln in body.splitlines() if not ln.lstrip().startswith("#")
    )
    if need_re.search(cleaned):
        needed_by.append(jid)
        if not fetch_ok_re.search(cleaned):
            print(
                f"FAIL: job {jid} runs a make target that needs origin/main "
                "but neither fetches main:refs/remotes/origin/main nor sets fetch-depth: 0"
            )
            sys.exit(1)
    if subjects_re.search(cleaned):
        subjects_owners.append(jid)

if "check-git-2-34" in needed_by:
    print("FAIL: check-git-2-34 must not depend on origin/main (lean b: check-git-floor only)")
    sys.exit(1)
if subjects_owners != ["check-static"]:
    print(f"FAIL: exactly one job must own commit-subjects-check (want ['check-static'], got {subjects_owners})")
    sys.exit(1)
static = jobs.get("check-static", "")
if "pull_request.head.sha" not in static:
    print("FAIL: check-static must pin github.event.pull_request.head.sha for commit-subjects range")
    sys.exit(1)
if "fetch-depth: 0" not in static and "fetch-depth:0" not in static:
    print("FAIL: check-static must use fetch-depth: 0 for commit-subjects history")
    sys.exit(1)
# Push-to-main must not run the empty origin/main..HEAD gate.
if "github.event_name == 'pull_request'" not in static and 'github.event_name == "pull_request"' not in static:
    print("FAIL: check-static commit-subjects/fetch must be gated to pull_request (skip empty range on main push)")
    sys.exit(1)
# Any shallowing of origin/main + full tip history widens origin/main..HEAD.
shallow_re = re.compile(
    r"git fetch[^\n]*(--depth(?:=\d+|\s+\d+)|--shallow-since=|--shallow-exclude=|--deepen(?:=\d+|\s+\d+))[^\n]*main:refs/remotes/origin/main"
)
if shallow_re.search(static):
    print(
        "FAIL: check-static must fetch origin/main without shallowing "
        "(--depth/--shallow-since/--shallow-exclude/--deepen); checkout already fetch-depth: 0"
    )
    sys.exit(1)
if "main:refs/remotes/origin/main" not in static:
    print("FAIL: check-static must fetch main:refs/remotes/origin/main for commit-subjects")
    sys.exit(1)
print("PASS: origin/main mapped for " + ",".join(needed_by) + "; commit-subjects owner=check-static (PR-only; unshallow main)")
PY
) && ORIGIN_MAIN_STATUS=0 || ORIGIN_MAIN_STATUS=$?

if [[ $ORIGIN_MAIN_STATUS -eq 0 ]]; then
    pass "CI origin/main + single commit-subjects owner (${ORIGIN_MAIN_RESULT#PASS: })"
else
    fail "${ORIGIN_MAIN_RESULT:-origin/main fetch mapping failed}"
fi

echo "Test 10b: check-core writes coverage to the job summary and does not read the PR body..."

QUOTE_EDIT_RESULT=$(python3 - "$REPO_ROOT" <<'PY'
import re
import sys
from pathlib import Path

root = Path(sys.argv[1])
ci = (root / ".github/workflows/ci.yml").read_text()
# Split so the removed helper's name is not a literal in this file.
gone = "pr-" + "coverage-quote"
edit_wf = root / ".github" / "workflows" / (gone + "s-on-edit.yml")
if edit_wf.exists():
    print("FAIL: edit workflow must be removed")
    sys.exit(1)

if re.search(r"(?m)^  pull_request:\n(?:.*\n)*?    types:\s*\[[^\]]*edited", ci):
    print("FAIL: ci.yml pull_request must not list edited")
    sys.exit(1)
if "github.event.action != 'edited'" in ci or 'github.event.action != "edited"' in ci:
    print("FAIL: ci.yml must not skip jobs on edited")
    sys.exit(1)

body_field = "pull_request" + ".body"
dead = (
    gone + "-check.sh",
    "wait-" + "coverage-check-artifact.sh",
    "select-" + "coverage-check-artifact-id.sh",
    "apply-" + "quote-verdict-to-check-core.sh",
    "check-core-" + "quote-rerun-skip.sh",
    gone + "s-on-edit",
    "GITHUB_EVENT_PATH",
    body_field,
)
for needle in dead:
    if needle in ci:
        print(f"FAIL: ci.yml still references {needle}")
        sys.exit(1)

summary = "cmd coverage: %s%%. " + "internal coverage: %s%%.\\n"
summary_script = (root / "scripts/coverage-job-summary.sh").read_text()
if summary not in summary_script:
    print("FAIL: coverage-job-summary.sh must write the coverage line")
    sys.exit(1)
if "GITHUB_STEP_SUMMARY" not in summary_script:
    print("FAIL: coverage-job-summary.sh must write $GITHUB_STEP_SUMMARY")
    sys.exit(1)
if "scripts/coverage-job-summary.sh" not in ci:
    print("FAIL: check-core must run coverage-job-summary.sh")
    sys.exit(1)
if "!cancelled()" not in ci:
    print("FAIL: coverage summary step must run after a failed floor")
    sys.exit(1)
if "coverage-check.sh" not in summary_script:
    print("FAIL: coverage-job-summary.sh must reuse coverage-check.sh")
    sys.exit(1)

for rel in (
    "scripts/" + gone + "-check.sh",
    "scripts/test_pr_coverage_quote_check.sh",
    "scripts/wait-" + "coverage-check-artifact.sh",
    "scripts/test_wait_coverage_check_artifact.sh",
    "scripts/select-" + "coverage-check-artifact-id.sh",
    "scripts/test_select_coverage_check_artifact_id.sh",
    "scripts/apply-" + "quote-verdict-to-check-core.sh",
    "scripts/check-core-" + "quote-rerun-skip.sh",
    "scripts/test_quote_verdict_gates_check_core.sh",
):
    if (root / rel).exists():
        print(f"FAIL: dead helper still present: {rel}")
        sys.exit(1)

print("PASS")
PY
) && QUOTE_EDIT_STATUS=0 || QUOTE_EDIT_STATUS=$?

if [[ $QUOTE_EDIT_STATUS -eq 0 ]]; then
    pass "check-core reports coverage in the job summary and does not read the PR body"
else
    fail "${QUOTE_EDIT_RESULT:-coverage summary workflow assertion failed}"
fi

echo "Test 11: check-commit-subjects fails loud on empty and merge-only ranges..."

CCS_DEMO=$(mktemp -d)
cleanup_ccs() { rm -rf "$CCS_DEMO"; }
(
    set -e
    cd "$CCS_DEMO"
    git init -q -b main
    git config user.email "ccs@example.com"
    git config user.name "ccs"
    # Isolated fixture: no global hooks / templates.
    git commit -q --allow-empty -m "feat(GIT234-MIN): base on main"
    git branch -M main
    git update-ref refs/remotes/origin/main HEAD

    # Empty range: HEAD == origin/main
    set +e
    out=$(bash "$REPO_ROOT/scripts/check-commit-subjects.sh" origin/main..HEAD 2>&1)
    st=$?
    set -e
    if [[ $st -eq 0 ]]; then
        echo "FAIL: empty range exited 0: $out"
        exit 1
    fi
    if ! printf '%s\n' "$out" | rg -q 'empty|refusing to pass while checking nothing'; then
        echo "FAIL: empty range missing loud message: $out"
        exit 1
    fi

    # Merge-only range: point origin/main at the side tip so origin/main..HEAD
    # is only the merge commit (both parents are reachable from the side tip).
    git checkout -q -b side
    git commit -q --allow-empty -m "feat(GIT234-MIN): side tip"
    side=$(git rev-parse HEAD)
    git checkout -q main
    git merge -q --no-ff -m "Merge ${side} into main" side
    git update-ref refs/remotes/origin/main "$side"

    set +e
    out=$(bash "$REPO_ROOT/scripts/check-commit-subjects.sh" origin/main..HEAD 2>&1)
    st=$?
    set -e
    if [[ $st -eq 0 ]]; then
        echo "FAIL: merge-only range exited 0: $out"
        exit 1
    fi
    if ! printf '%s\n' "$out" | rg -q 'only merge commits|merge-only'; then
        echo "FAIL: merge-only range missing loud message: $out"
        exit 1
    fi
) && CCS_STATUS=0 || CCS_STATUS=$?
cleanup_ccs

if [[ $CCS_STATUS -eq 0 ]]; then
    pass "check-commit-subjects fails on empty and merge-only ranges"
else
    fail "check-commit-subjects empty/merge-only demo failed"
fi

echo "Test 11c: GitHub update-branch merge of main into the PR branch..."

UPDATE_DEMO=$(mktemp -d)
cleanup_update() { rm -rf "$UPDATE_DEMO"; }
(
    set -e
    subj_script="$REPO_ROOT/scripts/check-commit-subjects.sh"
    main_into='Merge branch '"'"'main'"'"' into feature-x'
    other_into='Merge branch '"'"'other'"'"' into feature-x'

    init_fx() {
        local dir="$1"
        git init -q -b main "$dir"
        git -C "$dir" config user.email "subj@example.com"
        git -C "$dir" config user.name "subj"
        git -C "$dir" commit -q --allow-empty -m "feat(SUBJ-1): base"
        git -C "$dir" update-ref refs/remotes/origin/main HEAD
        git -C "$dir" checkout -q -b feature-x
        git -C "$dir" commit -q --allow-empty -m "feat(SUBJ-1): feature work"
    }

    run_subjects() {
        local dir="$1"
        shift
        (
            cd "$dir"
            set +e
            out=$(env "$@" bash "$subj_script" origin/main..HEAD 2>&1)
            st=$?
            set -e
            printf '%s\n' "$st"
            printf '%s\n' "$out"
        )
    }

    expect_exit() {
        local want="$1"
        local label="$2"
        local payload="$3"
        local st body
        st=${payload%%$'\n'*}
        body=${payload#*$'\n'}
        if [[ "$st" != "$want" ]]; then
            echo "FAIL: $label exit $st want $want"
            printf '%s\n' "$body"
            exit 1
        fi
        if [[ "$want" != "0" ]] && ! printf '%s\n' "$body" | rg -q 'unscoped commit subject'; then
            echo "FAIL: $label missing unscoped message"
            printf '%s\n' "$body"
            exit 1
        fi
    }

    printf '%-8s %-8s %-44s %-6s %s\n' "case" "parents" "subject" "exit" "result"

    # (a) real two-parent merge of main into feature-x.
    a="$UPDATE_DEMO/a"
    init_fx "$a"
    git -C "$a" checkout -q main
    git -C "$a" commit -q --allow-empty -m "feat(SUBJ-1): main moves"
    git -C "$a" checkout -q feature-x
    git -C "$a" merge -q --no-ff -m "$main_into" main
    git -C "$a" update-ref refs/remotes/origin/main main
    git -C "$a" merge-base --is-ancestor HEAD^2 origin/main
    payload=$(run_subjects "$a" -u GITHUB_HEAD_REF)
    expect_exit 0 "a on branch" "$payload"
    git -C "$a" checkout -q --detach
    payload=$(run_subjects "$a" GITHUB_HEAD_REF=feature-x)
    expect_exit 0 "a detached PR branch" "$payload"
    payload=$(run_subjects "$a" GITHUB_HEAD_REF=other-branch)
    expect_exit 1 "a wrong PR branch" "$payload"
    git -C "$a" update-ref refs/remotes/origin/main HEAD^1
    # HEAD^1 is the previous PR tip, not main. Second parent must no longer count as main.
    if git -C "$a" merge-base --is-ancestor HEAD^2 origin/main; then
        echo "FAIL: fixture second parent still on origin/main"
        exit 1
    fi
    payload=$(run_subjects "$a" GITHUB_HEAD_REF=feature-x)
    expect_exit 1 "a second parent not on main" "$payload"
    printf '%-8s %-8s %-44s %-6s %s\n' "a" "2" "$main_into" "0" "pass"

    # (b) same subject, one parent.
    b="$UPDATE_DEMO/b"
    init_fx "$b"
    git -C "$b" commit -q --allow-empty -m "$main_into"
    parents=$(git -C "$b" rev-parse 'HEAD^@' | wc -l | tr -d ' ')
    if [[ "$parents" != "1" ]]; then
        echo "FAIL: case b parent count $parents"
        exit 1
    fi
    payload=$(run_subjects "$b" -u GITHUB_HEAD_REF)
    expect_exit 1 "b single parent" "$payload"
    printf '%-8s %-8s %-44s %-6s %s\n' "b" "1" "$main_into" "1" "fail"

    # (c) two-parent merge of some other branch.
    c="$UPDATE_DEMO/c"
    init_fx "$c"
    git -C "$c" checkout -q main
    git -C "$c" checkout -q -b other
    git -C "$c" commit -q --allow-empty -m "feat(SUBJ-1): other tip"
    git -C "$c" checkout -q feature-x
    git -C "$c" merge -q --no-ff -m "$other_into" other
    parents=$(git -C "$c" rev-parse 'HEAD^@' | wc -l | tr -d ' ')
    if [[ "$parents" != "2" ]]; then
        echo "FAIL: case c parent count $parents"
        exit 1
    fi
    payload=$(run_subjects "$c" -u GITHUB_HEAD_REF)
    expect_exit 1 "c other branch" "$payload"
    printf '%-8s %-8s %-44s %-6s %s\n' "c" "2" "$other_into" "1" "fail"

    # (d) ordinary unscoped subject.
    d="$UPDATE_DEMO/d"
    init_fx "$d"
    git -C "$d" commit -q --allow-empty -m "fix: no scope"
    payload=$(run_subjects "$d" -u GITHUB_HEAD_REF)
    expect_exit 1 "d unscoped" "$payload"
    printf '%-8s %-8s %-44s %-6s %s\n' "d" "1" "fix: no scope" "1" "fail"

    # (e) normal scoped subject.
    e="$UPDATE_DEMO/e"
    init_fx "$e"
    payload=$(run_subjects "$e" -u GITHUB_HEAD_REF)
    expect_exit 0 "e scoped" "$payload"
    printf '%-8s %-8s %-44s %-6s %s\n' "e" "1" "feat(SUBJ-1): feature work" "0" "pass"
) && UPDATE_STATUS=0 || UPDATE_STATUS=$?
cleanup_update

if [[ $UPDATE_STATUS -eq 0 ]]; then
    pass "GitHub update-branch merge of main is the only extra subject accepted"
else
    fail "GitHub update-branch subject cases failed"
fi

echo "Test 12: shallow --depth=50 origin/main widens range past branch point (>50 behind)..."

DEPTH_DEMO=$(mktemp -d)
cleanup_depth() { rm -rf "$DEPTH_DEMO"; }
(
    set -e
    # Bare "upstream" with 60 commits on main; PR branch forks early so it is
    # >50 commits behind tip of main.
    upstream="$DEPTH_DEMO/upstream.git"
    work="$DEPTH_DEMO/work"
    git init -q --bare "$upstream"
    git clone -q "$upstream" "$work"
    cd "$work"
    git config user.email "depth@example.com"
    git config user.name "depth"
    git commit -q --allow-empty -m "chore(DEPTHDEMO): main commit 1"
    git branch -M main
    for i in $(seq 2 60); do
        git commit -q --allow-empty -m "chore(DEPTHDEMO): main commit $i"
    done
    fork=$(git rev-parse HEAD~55)
    git push -q origin main
    git checkout -q -b pr-branch "$fork"
    git commit -q --allow-empty -m "feat(GIT234-MIN): only PR tip commit"
    git push -q -u origin pr-branch

    # Two fresh PR-tip clones (checkout already fetch-depth:0). Compare a
    # depth-capped main fetch vs an uncapped one — do not reuse a shallow
    # repo for the uncapped case (.git/shallow poisons merge-base).
    shallow_clone="$DEPTH_DEMO/shallow"
    git clone -q --branch pr-branch "$upstream" "$shallow_clone"
    git -C "$shallow_clone" fetch -q --no-tags --depth=50 origin main:refs/remotes/origin/main
    shallow_count=$(git -C "$shallow_clone" rev-list --count origin/main..HEAD)

    full_clone="$DEPTH_DEMO/full"
    git clone -q --branch pr-branch "$upstream" "$full_clone"
    git -C "$full_clone" fetch -q --no-tags origin main:refs/remotes/origin/main
    full_count=$(git -C "$full_clone" rev-list --count origin/main..HEAD)

    if [[ "$full_count" -ne 1 ]]; then
        echo "FAIL: unshallow main fetch should leave origin/main..HEAD = 1 PR commit (got $full_count)"
        exit 1
    fi
    if [[ "$shallow_count" -le 1 ]]; then
        echo "FAIL: depth=50 main fetch should widen origin/main..HEAD past the branch point (got $shallow_count)"
        exit 1
    fi
    echo "PASS: depth=50 range=$shallow_count commits; unshallow range=$full_count (PR-only)"
) && DEPTH_STATUS=0 || DEPTH_STATUS=$?
cleanup_depth

if [[ $DEPTH_STATUS -eq 0 ]]; then
    pass "shallow origin/main fetch widens subject range; unshallow keeps PR-only"
else
    fail "depth=50 vs unshallow origin/main range demo failed"
fi

echo "Test 13: content-hash porcelain; bash:3.2.57 digest pin; baseline fail-closed..."

PORC_DEMO=$(mktemp -d)
cleanup_porc() { rm -rf "$PORC_DEMO"; }
(
    set -e
    cd "$PORC_DEMO"
    git init -q -b main
    git config user.email "porc@example.com"
    git config user.name "porc"
    printf 'orig\n' > tracked.txt
    git add tracked.txt
    git commit -q -m "feat(PORC): seed tracked"
    # Pre-existing dirty tracked file — status line stays " M" across rewrite.
    printf 'dirty-v1\n' > tracked.txt
    baseline=$(mktemp)
    bash "$REPO_ROOT/scripts/check-test-porcelain.sh" --write-baseline . "$baseline"
    if ! grep -q $'\t' "$baseline"; then
        echo "FAIL: content-hash baseline missing TAB+hash: $(cat "$baseline")"
        exit 1
    fi

    # Rewrite already-modified tracked file (porcelain status unchanged, hash changes).
    printf 'dirty-v2\n' > tracked.txt
    set +e
    out=$(bash "$REPO_ROOT/scripts/check-test-porcelain.sh" . "$baseline" 2>&1)
    st=$?
    set -e
    if [[ $st -eq 0 ]]; then
        echo "FAIL: rewrite of already-modified tracked file did not fail: $out"
        exit 1
    fi
    if ! printf '%s\n' "$out" | rg -q 'tracked\.txt|hash|baseline'; then
        echo "FAIL: rewrite failure missing path/hash signal: $out"
        exit 1
    fi
    printf 'dirty-v1\n' > tracked.txt
    bash "$REPO_ROOT/scripts/check-test-porcelain.sh" . "$baseline" >/dev/null

    # -z path fixtures: spaces, quotes, non-ASCII must round-trip in baseline.
    printf 'x\n' > "spa ce.txt"
    printf 'y\n' > $'quot"ed.txt'
    printf 'z\n' > $'unicodé.txt'
    set +e
    out=$(bash "$REPO_ROOT/scripts/check-test-porcelain.sh" . "$baseline" 2>&1)
    st=$?
    set -e
    if [[ $st -eq 0 ]]; then
        echo "FAIL: special-name leaks did not fail check-test-porcelain: $out"
        exit 1
    fi
    for needle in 'spa ce.txt' 'quot"ed.txt' 'unicodé.txt'; do
        if ! printf '%s\n' "$out" | rg -F -q "$needle"; then
            echo "FAIL: special path missing from porcelain output ($needle): $out"
            exit 1
        fi
    done
    rm -f "spa ce.txt" $'quot"ed.txt' $'unicodé.txt'

    printf 'x\n' > leaked-file.txt
    set +e
    out=$(bash "$REPO_ROOT/scripts/check-test-porcelain.sh" . "$baseline" 2>&1)
    st=$?
    set -e
    rm -f leaked-file.txt
    if [[ $st -eq 0 ]]; then
        echo "FAIL: leaked file did not fail check-test-porcelain: $out"
        exit 1
    fi
    if ! printf '%s\n' "$out" | rg -q 'leaked-file\.txt'; then
        echo "FAIL: leaked file missing from porcelain output: $out"
        exit 1
    fi

    mkdir -p leaked-dir
    printf 'y\n' > leaked-dir/inner.txt
    set +e
    out=$(bash "$REPO_ROOT/scripts/check-test-porcelain.sh" . "$baseline" 2>&1)
    st=$?
    set -e
    rm -rf leaked-dir
    if [[ $st -eq 0 ]]; then
        echo "FAIL: leaked dir did not fail check-test-porcelain: $out"
        exit 1
    fi
    if ! printf '%s\n' "$out" | rg -q 'leaked-dir'; then
        echo "FAIL: leaked dir missing from porcelain output: $out"
        exit 1
    fi
    rm -f "$baseline"

    # Non-repo root: no-baseline and --write-baseline must fail closed.
    nonrepo=$(mktemp -d)
    set +e
    out=$(bash "$REPO_ROOT/scripts/check-test-porcelain.sh" "$nonrepo" 2>&1)
    st=$?
    set -e
    if [[ $st -eq 0 ]]; then
        echo "FAIL: no-baseline on non-repo exited 0: $out"
        exit 1
    fi
    set +e
    out=$(bash "$REPO_ROOT/scripts/check-test-porcelain.sh" --write-baseline "$nonrepo" "$nonrepo/base" 2>&1)
    st=$?
    set -e
    if [[ $st -eq 0 ]]; then
        echo "FAIL: --write-baseline on non-repo exited 0: $out"
        exit 1
    fi
    rm -rf "$nonrepo"

    # 0-byte baseline file must fail on check.
    zero=$(mktemp)
    : >"$zero"
    set +e
    out=$(bash "$REPO_ROOT/scripts/check-test-porcelain.sh" . "$zero" 2>&1)
    st=$?
    set -e
    rm -f "$zero"
    if [[ $st -eq 0 ]]; then
        echo "FAIL: 0-byte baseline check exited 0: $out"
        exit 1
    fi

    # Host Bash 4+: fixtures must exit 0 (dual self-check; 3.2 failure is CI).
    bash "$REPO_ROOT/scripts/prove-bash32-mutations.sh" >/dev/null

    for mut in readarray coproc v-test; do
        f="$REPO_ROOT/scripts/testdata/bash32-mutations/${mut}.sh"
        if ! rg -q 'set -euo pipefail' "$f"; then
            echo "FAIL: $mut fixture missing set -euo pipefail"
            exit 1
        fi
    done

    # Manifest-keyed bash:3.2.57 + apk sha256 + sole wrapper + PATH-shadow in every job.
    MANIFEST="$REPO_ROOT/scripts/container-images.manifest"
    if ! rg -q 'bash-3\.2\.57[[:space:]]+bash:3\.2\.57@sha256:b6252c62fc86114f93f02104a486c71e6569371d95950ea7479a2ffd6b47f16a' "$MANIFEST"; then
        echo "FAIL: container-images.manifest missing bash-3.2.57 digest"
        exit 1
    fi
    if ! rg -q 'run-container-image\.sh bash-3\.2\.57' "$CI_YML"; then
        echo "FAIL: ci.yml must invoke run-container-image.sh bash-3.2.57"
        exit 1
    fi
    if ! rg -q 'ci-path-shadow-engines\.sh' "$CI_YML"; then
        echo "FAIL: ci.yml missing PATH-shadow install"
        exit 1
    fi
    shadow_jobs=$(rg -c 'ci-path-shadow-engines\.sh' "$CI_YML" || true)
    if [[ "${shadow_jobs:-0}" -lt 9 ]]; then
        echo "FAIL: PATH-shadow missing from some CI jobs (found $shadow_jobs)"
        exit 1
    fi
    if rg -n -e 'docker' -e 'podman' -e 'buildx' "$CI_YML" \
        | rg -v 'path-shadow|run-container-image|container-images|^\s*#' \
        | rg -q .; then
        echo "FAIL: ci.yml still contains raw docker|podman|buildx token"
        exit 1
    fi
    if [[ ! -f "$REPO_ROOT/scripts/alpine-v322-git-apks.sha256" ]]; then
        echo "FAIL: missing scripts/alpine-v322-git-apks.sha256 closed apk set"
        exit 1
    fi
    if ! rg -q '42f4573799ffce0c7dd4954d2247eb882eb87360dc18637930624484ecfd1c90  git-2\.49\.1-r0\.apk' \
        "$REPO_ROOT/scripts/alpine-v322-git-apks.sha256"; then
        echo "FAIL: alpine-v322-git-apks.sha256 missing git-2.49.1-r0 pin"
        exit 1
    fi
    mode=$(git -C "$REPO_ROOT" ls-files -s -- "scripts/fetch-alpine-git-apks.sh" | awk '{print $1}')
    if [[ "$mode" != "100755" ]]; then
        echo "FAIL: scripts/fetch-alpine-git-apks.sh must be committed executable (got ${mode:-missing})"
        exit 1
    fi
    if ! rg -q 'fetch-alpine-git-apks\.sh' "$CI_YML"; then
        echo "FAIL: ci.yml must fetch closed Alpine git apk set via fetch-alpine-git-apks.sh"
        exit 1
    fi
    if rg -n '/apks/\*\.apk' "$CI_YML" | rg -v '^\s*[0-9]+:\s*#' | rg -q .; then
        echo "FAIL: ci.yml still uses /apks/*.apk glob (must list basenames from sha256 file)"
        exit 1
    fi
    if ! rg -q 'alpine-v322-git-apks\.sha256' "$CI_YML"; then
        echo "FAIL: ci.yml must derive apk basenames from alpine-v322-git-apks.sha256"
        exit 1
    fi
    if ! rg -q 'apk add --no-network --allow-untrusted \$apks' "$CI_YML"; then
        echo "FAIL: ci.yml missing apk add --no-network over explicit \$apks basenames"
        exit 1
    fi
    if ! rg -q 'apk add --no-network' "$CI_YML"; then
        echo "FAIL: ci.yml missing apk add --no-network"
        exit 1
    fi
    RELEASE_YML="$REPO_ROOT/.github/workflows/release.yml"
    if ! rg -q 'ci-path-shadow-engines\.sh' "$RELEASE_YML"; then
        echo "FAIL: release.yml missing PATH-shadow install"
        exit 1
    fi
    if ! rg -q 'ci-path-shadow-selfcheck\.sh' "$RELEASE_YML"; then
        echo "FAIL: release.yml missing PATH-shadow self-check"
        exit 1
    fi
    if ! rg -q 'check-bash32:' "$CI_YML"; then
        echo "FAIL: ci.yml missing check-bash32 job"
        exit 1
    fi
    if [[ ! -f "$REPO_ROOT/scripts/porcelain-git.sh" ]]; then
        echo "FAIL: missing scripts/porcelain-git.sh helper"
        exit 1
    fi
    up=$(cd "$REPO_ROOT" && GOCACHE="${GOCACHE:-${TMPDIR:-/tmp}/armature-gocache}" GOFLAGS="${GOFLAGS:--buildvcs=false}" go list ./... | rg 'workflowimagepins' || true)
    if [[ -z "$up" ]]; then
        echo "FAIL: scripts/workflowimagepins not listable"
        exit 1
    fi
    if rg -q "grep -v '/scripts/workflowimagepins" "$MAKEFILE"; then
        echo "FAIL: Makefile still excludes workflowimagepins from UNIT_PACKAGES"
        exit 1
    fi

    # Porcelain confined + image-pin selftest (refs blocking; engine words advisory).
    # Guards must exit 0 here (assertion strings below avoid banned class tokens).
    bash "$REPO_ROOT/scripts/check-porcelain-failclosed.sh" "$REPO_ROOT" >/dev/null
    bash "$REPO_ROOT/scripts/check-no-engine-bin-env.sh" "$REPO_ROOT" >/dev/null
    bash "$REPO_ROOT/scripts/check-workflow-image-pins.sh" "$REPO_ROOT" >/dev/null
    # Ban proof lives in scripts/check-no-engine-bin-env.sh (fixture + scan).
    if ! rg -q 'check-no-engine-bin-env\.sh' "$REPO_ROOT/Makefile"; then
        echo "FAIL: Makefile lint missing check-no-engine-bin-env.sh"
        exit 1
    fi
    for bypass in git-c-status.sh var-git-status.sh alias-git-status.sh \
        eval-git-status.sh xargs-git.sh \
        cmdsub-status-or-true.sh status-semicolon.sh status-pipe-cat.sh \
        func-git-status.sh no-pager-status-or-true.sh extless-git-status; do
        if [[ ! -f "$REPO_ROOT/scripts/testdata/porcelain-bypass/$bypass" ]]; then
            echo "FAIL: missing porcelain bypass fixture $bypass"
            exit 1
        fi
    done
    # Split tokens so this file is not itself a porcelain/xargs/command-p hit.
    _alias_pat="alias gs='gi"
    _alias_pat="${_alias_pat}t sta"
    _alias_pat="${_alias_pat}tus'"
    if ! rg -F -q "$_alias_pat" "$REPO_ROOT/scripts/testdata/porcelain-bypass/alias-git-status.sh"; then
        echo "FAIL: alias-git-status.sh must be a real alias fixture"
        exit 1
    fi
    _xa='xar'; _xa="${_xa}gs"
    _gw='gi'; _gw="${_gw}t"
    if ! rg -q "${_xa}[[:space:]]+${_gw}" "$REPO_ROOT/scripts/testdata/porcelain-bypass/xargs-git.sh"; then
        echo "FAIL: xargs-git.sh fixture missing ${_xa}→${_gw} form"
        exit 1
    fi
    if ! rg -q 'XARGS_RE=' "$REPO_ROOT/scripts/check-porcelain-failclosed.sh"; then
        echo "FAIL: porcelain guard missing XARGS_RE ban"
        exit 1
    fi
    # Shared non-binary file selector (no ext/shebang filter) — class for porcelain + engine.
    if [[ ! -f "$REPO_ROOT/scripts/list-guard-scan-files.sh" ]]; then
        echo "FAIL: missing scripts/list-guard-scan-files.sh shared selector"
        exit 1
    fi
    if ! rg -q 'list-guard-scan-files\.sh' "$REPO_ROOT/scripts/check-porcelain-failclosed.sh"; then
        echo "FAIL: porcelain guard must use list-guard-scan-files.sh"
        exit 1
    fi
    if ! rg -q 'list-guard-scan-files\.sh' "$REPO_ROOT/scripts/check-no-engine-bin-env.sh"; then
        echo "FAIL: engine guard must use list-guard-scan-files.sh"
        exit 1
    fi
    # Mutation: restoring ext/shebang filters must fail this REQ.
    if rg -q 'is_scanned_script' "$REPO_ROOT/scripts/check-porcelain-failclosed.sh"; then
        echo "FAIL: porcelain must not restore is_scanned_script ext/shebang filter"
        exit 1
    fi
    if rg -q -- '-name '\''\*\.sh'\''' "$REPO_ROOT/scripts/check-no-engine-bin-env.sh"; then
        echo "FAIL: engine guard must not restore extension find filter"
        exit 1
    fi
    if ! rg -q -e '--skip-selftest' "$REPO_ROOT/scripts/check-porcelain-failclosed.sh"; then
        echo "FAIL: porcelain guard must support --skip-selftest (not env) for real-guard selftest"
        exit 1
    fi
    if rg -v '^\s*#' "$REPO_ROOT/scripts/check-porcelain-failclosed.sh" | rg -q 'GREP="\$\{GREP:-grep\}"'; then
        echo "FAIL: porcelain must not read GREP= from env (production scan seam)"
        exit 1
    fi
    if rg -v '^\s*#' "$REPO_ROOT/scripts/check-no-engine-bin-env.sh" | rg -q 'GREP="\$\{GREP:-grep\}"'; then
        echo "FAIL: engine must not read GREP= from env (production scan seam)"
        exit 1
    fi
    # CI invokes guards with repo root `.` (not bare / wrong root).
    if ! rg -q 'check-porcelain-failclosed\.sh \.' "$REPO_ROOT/Makefile" \
        || ! rg -q 'check-no-engine-bin-env\.sh \.' "$REPO_ROOT/Makefile"; then
        echo "FAIL: Makefile must call both guards with repo root ."
        exit 1
    fi
    if ! rg -q 'real guard' "$REPO_ROOT/scripts/testdata/porcelain-bypass/run-selftest.sh"; then
        echo "FAIL: porcelain selftest must drive the real guard"
        exit 1
    fi
    # Selftest integrity: require specific FAIL: scripts/<fixture> (not any nonzero).
    if ! rg -q 'FAIL: scripts/' "$REPO_ROOT/scripts/testdata/porcelain-bypass/run-selftest.sh"; then
        echo "FAIL: porcelain selftest must require FAIL: scripts/<fixture> line"
        exit 1
    fi
    # REQ: extensionless no-shebang + .txt must be scanned by both guards.
    _gw='gi'; _gw="${_gw}t"
    _st='sta'; _st="${_st}tus"
    demo_sel=$(mktemp -d)
    mkdir -p "$demo_sel/scripts" "$demo_sel/.github"
    # Repro: printf '<git> <status>\n' > scripts/zz (no shebang) must fail porcelain.
    printf '%s %s\n' "$_gw" "$_st" >"$demo_sel/scripts/zz"
    printf '%s %s\n' "$_gw" "$_st" >"$demo_sel/scripts/leak.txt"
    # Engine tokens in extensionless + .txt must fail engine guard.
    _u='/usr'; _db='/bin/doc'; _db="${_db}ker"
    printf '%s\n' "${_u}${_db}" >"$demo_sel/scripts/zz_engine"
    printf '%s\n' "${_u}${_db}" >"$demo_sel/scripts/engine.txt"
    cp "$REPO_ROOT/scripts/guard-resolve-tool.sh" "$demo_sel/scripts/"
    cp "$REPO_ROOT/scripts/list-guard-scan-files.sh" "$demo_sel/scripts/"
    cp "$REPO_ROOT/scripts/check-porcelain-failclosed.sh" "$demo_sel/scripts/"
    cp "$REPO_ROOT/scripts/check-no-engine-bin-env.sh" "$demo_sel/scripts/"
    chmod +x "$demo_sel/scripts/"*.sh
    set +e
    pout=$(bash "$demo_sel/scripts/check-porcelain-failclosed.sh" --skip-selftest "$demo_sel" 2>&1)
    pst=$?
    eout=$(bash "$demo_sel/scripts/check-no-engine-bin-env.sh" "$demo_sel" 2>&1)
    est=$?
    set -e
    rm -rf "$demo_sel"
    if [ "$pst" -eq 0 ] || ! printf '%s\n' "$pout" | grep -q 'FAIL: scripts/zz'; then
        echo "FAIL: porcelain must flag extensionless no-shebang scripts/zz: $pout"
        exit 1
    fi
    if ! printf '%s\n' "$pout" | grep -q 'FAIL: scripts/leak.txt'; then
        echo "FAIL: porcelain must flag scripts/leak.txt: $pout"
        exit 1
    fi
    if [ "$est" -eq 0 ] || ! printf '%s\n' "$eout" | grep -q 'FAIL: scripts/zz_engine'; then
        echo "FAIL: engine must flag extensionless scripts/zz_engine: $eout"
        exit 1
    fi
    if ! printf '%s\n' "$eout" | grep -q 'FAIL: scripts/engine.txt'; then
        echo "FAIL: engine must flag scripts/engine.txt: $eout"
        exit 1
    fi
    # REQ fail-closed (PJ B1–B3): every scan helper fail-closed; both guards;
    # assert specific FAIL lines; mutate REAL script copies (sed), not stand-ins.
    if ! rg -q 'LC_ALL=C "\$GREP" -a' "$REPO_ROOT/scripts/check-porcelain-failclosed.sh"; then
        echo "FAIL: porcelain must scan with LC_ALL=C \"\$GREP\" -a (pinned, non-UTF8 fail-closed)"
        exit 1
    fi
    if ! rg -q 'LC_ALL=C "\$GREP" -a' "$REPO_ROOT/scripts/check-no-engine-bin-env.sh"; then
        echo "FAIL: engine must scan with LC_ALL=C \"\$GREP\" -a (pinned, non-UTF8 fail-closed)"
        exit 1
    fi
    # B2: never silently skip NUL-first files in the selector.
    if rg -q 'bash_refuses' "$REPO_ROOT/scripts/list-guard-scan-files.sh"; then
        echo "FAIL: selector must not silently skip NUL-first (bash_refuses) files"
        exit 1
    fi
    if rg -q "tr -d '\\\\000'|tr -d '\\\\0'" "$REPO_ROOT/scripts/list-guard-scan-files.sh"; then
        echo "FAIL: selector must not skip every NUL-bearing file (tr -d NUL raw/stripped)"
        exit 1
    fi
    if rg -q 'is_non_binary' "$REPO_ROOT/scripts/list-guard-scan-files.sh"; then
        echo "FAIL: selector must not restore is_non_binary any-NUL skip"
        exit 1
    fi
    # B1: no || true on scan greps; require readable paths; empty list fails.
    # Match code only (ignore comments that name the anti-pattern).
    if rg -v '^\s*#' "$REPO_ROOT/scripts/check-porcelain-failclosed.sh" | rg -q '\|\| true'; then
        echo "FAIL: porcelain must not swallow grep errors with || true"
        exit 1
    fi
    if rg -v '^\s*#' "$REPO_ROOT/scripts/check-no-engine-bin-env.sh" | rg -q '\|\| true'; then
        echo "FAIL: engine must not swallow grep errors with || true"
        exit 1
    fi
    if ! rg -q 'require_readable|is not a readable file' "$REPO_ROOT/scripts/check-porcelain-failclosed.sh" \
        || ! rg -q 'require_readable|is not a readable file' "$REPO_ROOT/scripts/check-no-engine-bin-env.sh"; then
        echo "FAIL: both guards must require each listed path is a readable file"
        exit 1
    fi
    # B1 class: count files actually scanned (blank-only selector must not pass).
    if ! rg -q 'scanned 0 files' "$REPO_ROOT/scripts/check-porcelain-failclosed.sh" \
        || ! rg -q 'scanned 0 files' "$REPO_ROOT/scripts/check-no-engine-bin-env.sh"; then
        echo "FAIL: both guards must FAIL when scanned file count is 0"
        exit 1
    fi
    # Committed NUL-first REQ fixtures (one per guard family).
    if [[ ! -f "$REPO_ROOT/scripts/testdata/porcelain-bypass/nul-first-status" ]]; then
        echo "FAIL: missing porcelain NUL-first REQ fixture"
        exit 1
    fi
    if [[ ! -f "$REPO_ROOT/scripts/testdata/engine-bin-env/nul-first-banned-export" ]]; then
        echo "FAIL: missing engine NUL-first REQ fixture"
        exit 1
    fi
    for fx in \
        "$REPO_ROOT/scripts/testdata/porcelain-bypass/nul-first-status" \
        "$REPO_ROOT/scripts/testdata/engine-bin-env/nul-first-banned-export"; do
        first=$(dd if="$fx" bs=1 count=1 2>/dev/null | od -An -tx1 | tr -d ' \n')
        if [ "$first" != "00" ]; then
            echo "FAIL: NUL-first fixture $fx first byte is $first (want 00)"
            exit 1
        fi
    done
    # B3: pinned grep (no ambient) + named unscannable call sites; no GREP= env.
    if ! rg -q 'unscannable \(grep_hits\)' "$REPO_ROOT/scripts/check-porcelain-failclosed.sh" \
        || ! rg -q 'unscannable \(grep_hits\)' "$REPO_ROOT/scripts/check-no-engine-bin-env.sh"; then
        echo "FAIL: both guards must name unscannable (grep_hits) call site"
        exit 1
    fi
    if ! rg -q 'scan_file:comment-filter' "$REPO_ROOT/scripts/check-porcelain-failclosed.sh" \
        || ! rg -q 'scan_silencers:comment-filter' "$REPO_ROOT/scripts/check-porcelain-failclosed.sh" \
        || ! rg -q 'scan_silencers:silencer-filter' "$REPO_ROOT/scripts/check-porcelain-failclosed.sh"; then
        echo "FAIL: porcelain must name each -ge 2 unscannable call site"
        exit 1
    fi
    if ! rg -q 'guard_resolve_tool' "$REPO_ROOT/scripts/check-porcelain-failclosed.sh" \
        || ! rg -q 'guard_resolve_tool' "$REPO_ROOT/scripts/check-no-engine-bin-env.sh" \
        || ! rg -q 'guard_resolve_tool' "$REPO_ROOT/scripts/list-guard-scan-files.sh"; then
        echo "FAIL: guards/lister must pin tools via guard_resolve_tool"
        exit 1
    fi
    # Behavioural: -ge 2 sites exist (by status var), not by line-number pins.
    for var in gh_st sf_vst sil_vst sil_sst; do
        if ! rg -q -e "if [ \"\$${var}\" -ge 2 ]" "$REPO_ROOT/scripts/check-porcelain-failclosed.sh"; then
            echo "FAIL: porcelain missing -ge 2 site for $var"
            exit 1
        fi
    done
    if ! rg -q -e 'if [ "$gh_st" -ge 2 ]' "$REPO_ROOT/scripts/check-no-engine-bin-env.sh"; then
        echo "FAIL: engine missing gh_st -ge 2 site"
        exit 1
    fi
    if [ "$(rg -c -e 'if [ "$fx_st" -ge 2 ]' "$REPO_ROOT/scripts/check-no-engine-bin-env.sh")" -lt 2 ]; then
        echo "FAIL: engine must have two fx_st -ge 2 sites"
        exit 1
    fi
    if rg -v '^\s*#' "$REPO_ROOT/scripts/list-guard-scan-files.sh" | rg -q '\[ ! -d "\$d" \] && continue|! -d "\$d" \]; then[[:space:]]*continue'; then
        echo "FAIL: lister must not continue past missing directories"
        exit 1
    fi
    if ! rg -q 'not a directory' "$REPO_ROOT/scripts/list-guard-scan-files.sh"; then
        echo "FAIL: lister must FAIL on missing directory"
        exit 1
    fi
    if ! bash "$REPO_ROOT/scripts/check-guard-no-ambient-tools.sh" "$REPO_ROOT"; then
        echo "FAIL: check-guard-no-ambient-tools.sh must pass"
        exit 1
    fi
    if ! rg -q 'check-guard-no-ambient-tools\.sh' "$REPO_ROOT/Makefile"; then
        echo "FAIL: Makefile lint must run check-guard-no-ambient-tools.sh"
        exit 1
    fi
    # Resolver: -f && -x; reject . and ..
    if ! rg -q '\[ -f "\$cand" \] && \[ -x "\$cand" \]' "$REPO_ROOT/scripts/guard-resolve-tool.sh"; then
        echo "FAIL: guard_resolve_tool must require -f and -x"
        exit 1
    fi
    set +e
    _dot=$(bash "$REPO_ROOT/scripts/guard-resolve-tool.sh" . 2>&1)
    _dotst=$?
    _dotdot=$(bash "$REPO_ROOT/scripts/guard-resolve-tool.sh" .. 2>&1)
    _dotdotst=$?
    _usrdotdot=$(bash "$REPO_ROOT/scripts/guard-resolve-tool.sh" '/usr/bin/..' 2>&1)
    _usrdotdotst=$?
    set -e
    if [ "$_dotst" -eq 0 ] || [ "$_dotdotst" -eq 0 ] || [ "$_usrdotdotst" -eq 0 ]; then
        echo "FAIL: guard_resolve_tool must reject . / .. / /usr/bin/.. names"
        exit 1
    fi
    # Planted ambient fixtures each FAIL the real check (command-position).
    for amb_fx in \
        if-grep.sh bang-grep.sh while-grep.sh lc-all-grep.sh \
        env-grep.sh cmdsub-wc.sh git-ls-files.sh after-hashlen.sh
    do
        amb_src="$REPO_ROOT/scripts/testdata/guard-ambient/$amb_fx"
        if [ ! -f "$amb_src" ]; then
            echo "FAIL: missing ambient planted fixture $amb_fx"
            exit 1
        fi
        amb_demo=$(mktemp -d)
        mkdir -p "$amb_demo/scripts"
        cp "$REPO_ROOT/scripts/guard-resolve-tool.sh" "$amb_demo/scripts/"
        cp "$amb_src" "$amb_demo/scripts/check-planted-ambient.sh"
        chmod +x "$amb_demo/scripts/"*.sh
        set +e
        amb_out=$(bash "$REPO_ROOT/scripts/check-guard-no-ambient-tools.sh" "$amb_demo" 2>&1)
        amb_st=$?
        set -e
        rm -rf "$amb_demo"
        if [ "$amb_st" -eq 0 ]; then
            echo "FAIL: ambient check must FAIL planted $amb_fx: $amb_out"
            exit 1
        fi
        if ! printf '%s\n' "$amb_out" | grep -q 'bare external'; then
            echo "FAIL: ambient check must name bare external for $amb_fx: $amb_out"
            exit 1
        fi
    done
    # Lister exit-2 paths: --bogus and no DIR → non-zero (pins removed / behavioural).
    set +e
    _bogus=$(bash "$REPO_ROOT/scripts/list-guard-scan-files.sh" --bogus 2>&1)
    _bogusst=$?
    _nodir=$(bash "$REPO_ROOT/scripts/list-guard-scan-files.sh" 2>&1)
    _nodirst=$?
    set -e
    if [ "$_bogusst" -eq 0 ] || ! printf '%s\n' "$_bogus" | grep -qi 'unknown flag\|FAIL'; then
        echo "FAIL: lister --bogus must exit non-zero: st=$_bogusst $_bogus"
        exit 1
    fi
    if [ "$_nodirst" -eq 0 ] || ! printf '%s\n' "$_nodir" | grep -qi 'need at least one DIR\|FAIL'; then
        echo "FAIL: lister with no DIR must exit non-zero: st=$_nodirst $_nodir"
        exit 1
    fi
    if ! rg -q 'scripts/testdata/\*' "$REPO_ROOT/scripts/list-guard-scan-files.sh"; then
        echo "FAIL: --exclude-testdata must match scripts/testdata/* only (main scope)"
        exit 1
    fi
    if rg -q 'case "\$f" in' -A2 "$REPO_ROOT/scripts/list-guard-scan-files.sh" \
        | rg -q '\*/testdata/\*'; then
        echo "FAIL: selector case must not exclude nested */testdata/* (narrower than main)"
        exit 1
    fi
    if rg -q 'scripts/repoguard/\*\) continue' "$REPO_ROOT/scripts/check-porcelain-failclosed.sh" \
        || rg -q 'scripts/repoguard/\*\) continue' "$REPO_ROOT/scripts/check-no-engine-bin-env.sh"; then
        echo "FAIL: guards must not skip scripts/repoguard/* (narrower than main)"
        exit 1
    fi
    if ! rg -q 'lister_st' "$REPO_ROOT/scripts/check-porcelain-failclosed.sh" \
        || ! rg -q 'lister_st' "$REPO_ROOT/scripts/check-no-engine-bin-env.sh"; then
        echo "FAIL: guards must check lister exit status (fail-closed crash)"
        exit 1
    fi

    # Parallel-safe helpers for dual-guard demos (each call gets its own tempdir).
    _gw='gi'; _gw="${_gw}t"
    _st='sta'; _st="${_st}tus"
    _u='/usr'; _db='/bin/doc'; _db="${_db}ker"
    _A='ARM_'; _B='DOCKER'; _C='_BIN'
    _BANNED="${_A}${_B}${_C}"
    seed_guard_demo() {
        local d="$1"
        mkdir -p "$d/scripts" "$d/.github" "$d/scripts/testdata/engine-bin-env"
        cp "$REPO_ROOT/scripts/guard-resolve-tool.sh" "$d/scripts/"
        cp "$REPO_ROOT/scripts/list-guard-scan-files.sh" "$d/scripts/"
        cp "$REPO_ROOT/scripts/check-porcelain-failclosed.sh" "$d/scripts/"
        cp "$REPO_ROOT/scripts/check-no-engine-bin-env.sh" "$d/scripts/"
        cp "$REPO_ROOT/scripts/testdata/engine-bin-env/"* "$d/scripts/testdata/engine-bin-env/"
        chmod +x "$d/scripts/"*.sh
    }
    pick_utf8_locale() {
        local cand
        for cand in C.UTF-8 C.utf8 en_US.UTF-8 en_US.utf8; do
            if locale -a 2>/dev/null | grep -qiE "^$(printf '%s' "$cand" | sed 's/\./\\./g')\$"; then
                printf '%s\n' "$cand"
                return 0
            fi
        done
        return 1
    }
    # Mutate a REAL guard copy: restore heredoc $(lister) swallow (no exit check).
    mutate_heredoc_swallow() {
        local guard="$1" lister_args="$2"
        python3 - "$guard" "$lister_args" <<'PY'
import pathlib, sys
path, args = pathlib.Path(sys.argv[1]), sys.argv[2]
text = path.read_text()
text = text.replace('if [ "$lister_st" -ne 0 ]; then', 'if false; then  # mutated: ignore lister crash')
# Crashing lister + heredoc yields blank list; also drop scanned-0 so swallow is observable.
text = text.replace('if [ "$scanned" -eq 0 ]; then', 'if false; then  # mutated: allow scanned 0')
old = 'done <"$scan_list"'
new = (
    'done <<EOF\n'
    f'$(bash "$LISTER" {args})\n'
    'EOF'
)
if old not in text:
    raise SystemExit(f'mutate_heredoc_swallow: missing {old!r} in {path}')
path.write_text(text.replace(old, new, 1))
PY
    }

    # --- B1: garbage selector path / empty list must FAIL both guards ---
    demo_b1=$(mktemp -d)
    seed_guard_demo "$demo_b1"
    printf '%s %s\n' "$_gw" "$_st" >"$demo_b1/scripts/zz"
    printf '%s\n' "$_BANNED" >"$demo_b1/scripts/ez"
    cat >"$demo_b1/scripts/list-guard-scan-files.sh" <<'MUT_GARBAGE'
#!/usr/bin/env bash
echo "garbage!!@@ nope"
exit 0
MUT_GARBAGE
    chmod +x "$demo_b1/scripts/list-guard-scan-files.sh"
    set +e
    pout=$(bash "$demo_b1/scripts/check-porcelain-failclosed.sh" --skip-selftest "$demo_b1" 2>&1)
    pst=$?
    eout=$(bash "$demo_b1/scripts/check-no-engine-bin-env.sh" "$demo_b1" 2>&1)
    est=$?
    set -e
    if [ "$pst" -eq 0 ] || ! printf '%s\n' "$pout" | grep -q 'FAIL: garbage!!@@ nope is not a readable file'; then
        echo "FAIL: B1 porcelain must reject garbage selector path: $pout"
        rm -rf "$demo_b1"; exit 1
    fi
    if [ "$est" -eq 0 ] || ! printf '%s\n' "$eout" | grep -q 'FAIL: garbage!!@@ nope is not a readable file'; then
        echo "FAIL: B1 engine must reject garbage selector path: $eout"
        rm -rf "$demo_b1"; exit 1
    fi
    # Empty list (selector exit 0) → both FAIL (scanned 0).
    cat >"$demo_b1/scripts/list-guard-scan-files.sh" <<'MUT_EMPTY'
#!/usr/bin/env bash
exit 0
MUT_EMPTY
    chmod +x "$demo_b1/scripts/list-guard-scan-files.sh"
    set +e
    pout=$(bash "$demo_b1/scripts/check-porcelain-failclosed.sh" --skip-selftest "$demo_b1" 2>&1)
    pst=$?
    eout=$(bash "$demo_b1/scripts/check-no-engine-bin-env.sh" "$demo_b1" 2>&1)
    est=$?
    set -e
    if [ "$pst" -eq 0 ] || ! printf '%s\n' "$pout" | grep -q 'scanned 0 files (porcelain)'; then
        echo "FAIL: B1 porcelain must fail on empty selector list: $pout"
        rm -rf "$demo_b1"; exit 1
    fi
    if [ "$est" -eq 0 ] || ! printf '%s\n' "$eout" | grep -q 'scanned 0 files (engine)'; then
        echo "FAIL: B1 engine must fail on empty selector list: $eout"
        rm -rf "$demo_b1"; exit 1
    fi
    # Blank-only selector (printf '\n\n'; exit 0) — size>0 but scanned 0 → FAIL both.
    cat >"$demo_b1/scripts/list-guard-scan-files.sh" <<'MUT_BLANK'
#!/usr/bin/env bash
printf '\n\n'
exit 0
MUT_BLANK
    chmod +x "$demo_b1/scripts/list-guard-scan-files.sh"
    set +e
    pout=$(bash "$demo_b1/scripts/check-porcelain-failclosed.sh" --skip-selftest "$demo_b1" 2>&1)
    pst=$?
    eout=$(bash "$demo_b1/scripts/check-no-engine-bin-env.sh" "$demo_b1" 2>&1)
    est=$?
    set -e
    if [ "$pst" -eq 0 ] || ! printf '%s\n' "$pout" | grep -q 'scanned 0 files (porcelain)'; then
        echo "FAIL: B1 porcelain must fail on blank-only selector: $pout"
        rm -rf "$demo_b1"; exit 1
    fi
    if [ "$est" -eq 0 ] || ! printf '%s\n' "$eout" | grep -q 'scanned 0 files (engine)'; then
        echo "FAIL: B1 engine must fail on blank-only selector: $eout"
        rm -rf "$demo_b1"; exit 1
    fi
    # Whitespace-only selector (spaces/tabs) → scanned 0 both guards.
    cat >"$demo_b1/scripts/list-guard-scan-files.sh" <<'MUT_WS'
#!/usr/bin/env bash
printf ' \t \n  \n'
exit 0
MUT_WS
    chmod +x "$demo_b1/scripts/list-guard-scan-files.sh"
    set +e
    pout=$(bash "$demo_b1/scripts/check-porcelain-failclosed.sh" --skip-selftest "$demo_b1" 2>&1)
    pst=$?
    eout=$(bash "$demo_b1/scripts/check-no-engine-bin-env.sh" "$demo_b1" 2>&1)
    est=$?
    set -e
    if [ "$pst" -eq 0 ] || ! printf '%s\n' "$pout" | grep -q 'scanned 0 files (porcelain)'; then
        echo "FAIL: B1 porcelain must fail on whitespace-only selector: $pout"
        rm -rf "$demo_b1"; exit 1
    fi
    if [ "$est" -eq 0 ] || ! printf '%s\n' "$eout" | grep -q 'scanned 0 files (engine)'; then
        echo "FAIL: B1 engine must fail on whitespace-only selector: $eout"
        rm -rf "$demo_b1"; exit 1
    fi
    # Mutation on REAL guards: drop require_readable + restore || true → garbage passes.
    cat >"$demo_b1/scripts/list-guard-scan-files.sh" <<'MUT_GARBAGE'
#!/usr/bin/env bash
echo "garbage!!@@ nope"
exit 0
MUT_GARBAGE
    cp "$REPO_ROOT/scripts/check-porcelain-failclosed.sh" "$demo_b1/scripts/"
    cp "$REPO_ROOT/scripts/check-no-engine-bin-env.sh" "$demo_b1/scripts/"
    chmod +x "$demo_b1/scripts/"*.sh
    python3 - "$demo_b1/scripts/check-porcelain-failclosed.sh" <<'PY'
import pathlib, re
p = pathlib.Path(__import__('sys').argv[1])
t = p.read_text()
t = t.replace('require_readable "$f"', ': # mutated: skip readable check')
t = re.sub(
    r'flatten_to\(\) \{.*?\n\}\n',
    'flatten_to() {\n'
    '  # mutated: ignore missing/garbage paths (B1 regression companion)\n'
    '  awk \'{ print }\' "$1" >"$2" 2>/dev/null || true\n'
    '}\n',
    t, count=1, flags=re.S)
t = re.sub(
    r'grep_hits\(\) \{.*?\n\}\n',
    'grep_hits() {\n'
    '  local re="$1" src="$2" out="$3"\n'
    '  LC_ALL=C "$GREP" -a -nE "$re" "$src" >"$out" || true\n'
    '  return 0\n'
    '}\n',
    t, count=1, flags=re.S)
p.write_text(t)
PY
    python3 - "$demo_b1/scripts/check-no-engine-bin-env.sh" <<'PY'
import pathlib, re
p = pathlib.Path(__import__('sys').argv[1])
t = p.read_text()
t = t.replace('require_readable "$f"', ': # mutated: skip readable check')
t = re.sub(
    r'grep_hits\(\) \{.*?\n\}\n',
    'grep_hits() {\n'
    '  local re="$1" f="$2" out="$3"\n'
    '  LC_ALL=C "$GREP" -a -nE "$re" "$f" >"$out" || true\n'
    '  return 0\n'
    '}\n',
    t, count=1, flags=re.S)
p.write_text(t)
PY
    set +e
    pout=$(bash "$demo_b1/scripts/check-porcelain-failclosed.sh" --skip-selftest "$demo_b1" 2>&1)
    pst=$?
    eout=$(bash "$demo_b1/scripts/check-no-engine-bin-env.sh" "$demo_b1" 2>&1)
    est=$?
    set -e
    if [ "$pst" -ne 0 ]; then
        echo "FAIL: B1 mutation (|| true + no readable check) porcelain must miss garbage (want 0): $pout"
        rm -rf "$demo_b1"; exit 1
    fi
    if [ "$est" -ne 0 ]; then
        echo "FAIL: B1 mutation (|| true + no readable check) engine must miss garbage (want 0): $eout"
        rm -rf "$demo_b1"; exit 1
    fi
    rm -rf "$demo_b1"

    # --- Env seams: GREP=true / SKIP / ambient PATH must not disable scanning ---
    demo_seam=$(mktemp -d)
    seed_guard_demo "$demo_seam"
    printf '%s %s\n' "$_gw" "$_st" >"$demo_seam/scripts/zz"
    printf '%s\n' "$_BANNED" >"$demo_seam/scripts/ez"
    set +e
    pout=$(GREP=true bash "$demo_seam/scripts/check-porcelain-failclosed.sh" --skip-selftest "$demo_seam" 2>&1)
    pst=$?
    eout=$(GREP=true bash "$demo_seam/scripts/check-no-engine-bin-env.sh" "$demo_seam" 2>&1)
    est=$?
    set -e
    if [ "$pst" -eq 0 ] || ! printf '%s\n' "$pout" | grep -q 'FAIL: scripts/zz'; then
        echo "FAIL: GREP=true must not disable porcelain scan: $pout"
        rm -rf "$demo_seam"; exit 1
    fi
    if [ "$est" -eq 0 ] || ! printf '%s\n' "$eout" | grep -q 'FAIL: scripts/ez'; then
        echo "FAIL: GREP=true must not disable engine scan: $eout"
        rm -rf "$demo_seam"; exit 1
    fi
    set +e
    pout=$(ARM_PORCELAIN_SKIP_SELFTEST=1 bash "$demo_seam/scripts/check-porcelain-failclosed.sh" "$demo_seam" 2>&1)
    pst=$?
    set -e
    if [ "$pst" -eq 0 ] || ! printf '%s\n' "$pout" | grep -q 'ARM_PORCELAIN_SKIP_SELFTEST env is banned'; then
        echo "FAIL: ARM_PORCELAIN_SKIP_SELFTEST=1 must be rejected (use --skip-selftest): $pout"
        rm -rf "$demo_seam"; exit 1
    fi
    # REQ: fake grep first on PATH (exit 0, then exit 1) — both guards still FAIL.
    fakepath=$(mktemp -d)
    cat >"$fakepath/grep" <<'FAKE'
#!/usr/bin/env bash
# First call exits 0 (would hide hits); later calls exit 1 (no match).
nfile="${TMPDIR:-/tmp}/arm-fake-grep-n.$$"
n=0
if [ -f "$nfile" ]; then n=$(cat "$nfile"); fi
n=$((n + 1))
echo "$n" >"$nfile"
if [ "$n" -eq 1 ]; then exit 0; fi
exit 1
FAKE
    chmod +x "$fakepath/grep"
    set +e
    pout=$(PATH="$fakepath:$PATH" bash "$demo_seam/scripts/check-porcelain-failclosed.sh" --skip-selftest "$demo_seam" 2>&1)
    pst=$?
    eout=$(PATH="$fakepath:$PATH" bash "$demo_seam/scripts/check-no-engine-bin-env.sh" "$demo_seam" 2>&1)
    est=$?
    set -e
    rm -f "${TMPDIR:-/tmp}/arm-fake-grep-n.$$"
    if [ "$pst" -eq 0 ] || ! printf '%s\n' "$pout" | grep -q 'FAIL: scripts/zz'; then
        echo "FAIL: PATH fake grep must not disable porcelain scan: $pout"
        rm -rf "$demo_seam" "$fakepath"; exit 1
    fi
    if [ "$est" -eq 0 ] || ! printf '%s\n' "$eout" | grep -q 'FAIL: scripts/ez'; then
        echo "FAIL: PATH fake grep must not disable engine scan: $eout"
        rm -rf "$demo_seam" "$fakepath"; exit 1
    fi
    rm -rf "$demo_seam" "$fakepath"

    # Lister missing dir → exit 2 (fail-closed).
    set +e
    lout=$(bash "$REPO_ROOT/scripts/list-guard-scan-files.sh" "$REPO_ROOT/scripts" "$REPO_ROOT/no-such-dir-$$" 2>&1)
    lst=$?
    set -e
    if [ "$lst" -eq 0 ] || ! printf '%s\n' "$lout" | grep -q 'not a directory'; then
        echo "FAIL: lister must FAIL on missing directory: st=$lst $lout"
        exit 1
    fi

    # --- B3 grep≥2: test-only absolute GREP seam (NOT PATH); per-site mutant kills ---
    # Production cannot reach this seam — tests mutate GREP= on a script copy.
    install_grep_shim() {
        # $1=abs shim path $2=mode: all|grep_hits|sf_comment|sil_comment|sil_filter|fixture
        local shim="$1" mode="$2" real=""
        for cand in /usr/bin/grep /bin/grep; do
            [ -x "$cand" ] && real=$cand && break
        done
        [ -n "$real" ] || real=/usr/bin/grep
        mkdir -p "$(dirname "$shim")"
        cat >"$shim" <<SHIM
#!/usr/bin/env bash
REAL="$real"
MODE="$mode"
_gw='gi'; _gw="\${_gw}t"
_st='sta'; _st="\${_st}tus"
HIT="1:\${_gw} \${_st} 2>/dev/null"
joined=\$*
case "\$MODE" in
  all) exit 2 ;;
  grep_hits)
    # Exit 2 for every -nE (porcelain scans temp flats; engine scans paths).
    case "\$joined" in *-nE*) exit 2 ;; esac
    exec "\$REAL" "\$@"
    ;;
  sf_comment)
    case "\$joined" in
      *-nE*) printf '1:placeholder\\n'; exit 0 ;;
      *-vE*) exit 2 ;;
    esac
    exit 1
    ;;
  sil_comment)
    case "\$joined" in
      *-nE*) printf '1:placeholder\\n'; exit 0 ;;
      *-vE*) exit 1 ;;
      *-v\ *-E*|*-v\ -E*) exit 2 ;;
    esac
    exit 1
    ;;
  sil_filter)
    case "\$joined" in
      *-nE*) printf '%s\\n' "\$HIT"; exit 0 ;;
      *-vE*) printf '%s\\n' "\$HIT"; exit 0 ;;
      *-v\ *-E*|*-v\ -E*) printf '%s\\n' "\$HIT"; exit 0 ;;
      *-E*) exit 2 ;;
    esac
    exit 1
    ;;
  fixture)
    # Exit 2 only for temp-file scans (fixture proofs); pass through otherwise.
    case "\$joined" in
      */tmp/*|*/TMP/*|*mktemp*) exit 2 ;;
    esac
    exec "\$REAL" "\$@"
    ;;
esac
exec "\$REAL" "\$@"
SHIM
        chmod +x "$shim"
    }
    # Test-only seam: rewrite GREP= resolve line on a COPY to absolute shim.
    pin_grep_seam() {
        local script="$1" shim="$2"
        python3 - "$script" "$shim" <<'PY'
import pathlib, sys
p, shim = pathlib.Path(sys.argv[1]), sys.argv[2]
t = p.read_text()
old = 'GREP="$(guard_resolve_tool grep)" || exit 1'
new = f'GREP="{shim}"  # test-only seam; production cannot reach'
if old not in t:
    raise SystemExit(f'missing GREP resolve in {p}')
p.write_text(t.replace(old, new, 1))
PY
    }
    mutate_ge2_site() {
        # $1=script $2=unique status var (gh_st|sf_vst|sil_vst|sil_sst|fx_st)
        # $3=optional occurrence index (0-based) for duplicate fx_st sites
        python3 - "$1" "$2" "${3:-0}" <<'PY'
import pathlib, sys
p, var, idx = pathlib.Path(sys.argv[1]), sys.argv[2], int(sys.argv[3])
t = p.read_text()
old = f'if [ "${var}" -ge 2 ]; then'
new = f'if false; then  # mutated: ignore {var}>=2'
i = -1
pos = 0
while True:
    j = t.find(old, pos)
    if j < 0:
        raise SystemExit(f'missing site {old!r} idx={idx} in {p}')
    i += 1
    if i == idx:
        t = t[:j] + new + t[j + len(old):]
        break
    pos = j + len(old)
p.write_text(t)
PY
    }

    demo_g2=$(mktemp -d)
    seed_guard_demo "$demo_g2"
    printf 'ok\n' >"$demo_g2/scripts/zz_ok"
    printf 'ok\n' >"$demo_g2/scripts/ez_ok"
    shimdir=$(mktemp -d)
    shim="$shimdir/grep"
    install_grep_shim "$shim" all
    pin_grep_seam "$demo_g2/scripts/check-porcelain-failclosed.sh" "$shim"
    pin_grep_seam "$demo_g2/scripts/check-no-engine-bin-env.sh" "$shim"
    set +e
    pout=$(bash "$demo_g2/scripts/check-porcelain-failclosed.sh" --skip-selftest "$demo_g2" 2>&1)
    pst=$?
    eout=$(bash "$demo_g2/scripts/check-no-engine-bin-env.sh" "$demo_g2" 2>&1)
    est=$?
    set -e
    if [ "$pst" -eq 0 ] || ! printf '%s\n' "$pout" | grep -q 'FAIL: scripts/zz_ok unscannable (grep_hits)'; then
        echo "FAIL: B3 porcelain test-seam must FAIL unscannable (grep_hits): $pout"
        rm -rf "$demo_g2" "$shimdir"; exit 1
    fi
    if [ "$est" -eq 0 ] || ! printf '%s\n' "$eout" | grep -q 'FAIL: scripts/ez_ok unscannable (grep_hits)'; then
        echo "FAIL: B3 engine test-seam must FAIL unscannable (grep_hits): $eout"
        rm -rf "$demo_g2" "$shimdir"; exit 1
    fi

    # Engine: mutate gh_st alone → exit 0 under all-exit-2 seam.
    # Drop fixture proof section so -qE/-nE fixture paths cannot fail the mutant.
    cp "$REPO_ROOT/scripts/check-no-engine-bin-env.sh" "$demo_g2/scripts/"
    install_grep_shim "$shim" all
    pin_grep_seam "$demo_g2/scripts/check-no-engine-bin-env.sh" "$shim"
    mutate_ge2_site "$demo_g2/scripts/check-no-engine-bin-env.sh" gh_st
    python3 - "$demo_g2/scripts/check-no-engine-bin-env.sh" <<'PY'
import pathlib, sys
p = pathlib.Path(sys.argv[1])
t = p.read_text()
# Truncate after scanned==0 check's closing — drop fixture proofs.
marker = 'if [ "$scanned" -eq 0 ]; then'
i = t.find(marker)
if i < 0:
    raise SystemExit('scanned==0 marker missing')
# Keep through the scanned==0 if/fi, then jump to final fail/OK.
rest = t[i:]
# Find end of scanned==0 block
fi_at = rest.find('\nfi\n')
if fi_at < 0:
    raise SystemExit('scanned==0 fi missing')
head = t[: i + fi_at + len('\nfi\n')]
tail = '''
if [ "$fail" -ne 0 ]; then
  exit 1
fi
echo "OK: engine-path env override + command -p/abs docker banned (wrapper allowlist only)"
'''
p.write_text(head + tail)
PY
    set +e
    eout=$(bash "$demo_g2/scripts/check-no-engine-bin-env.sh" "$demo_g2" 2>&1)
    est=$?
    set -e
    if [ "$est" -ne 0 ]; then
        echo "FAIL: B3 engine gh_st mutant must exit 0 under test seam: st=$est $eout"
        rm -rf "$demo_g2" "$shimdir"; exit 1
    fi

    # Engine fixture fx_st sites: kill each individually.
    # Mute the sibling -ge2 and its empty-hits FAIL so only the target is observable.
    mute_fixture_empty() {
        python3 - "$1" "$2" <<'PY'
import pathlib, sys
p, idx = pathlib.Path(sys.argv[1]), int(sys.argv[2])
t = p.read_text()
old = 'if [ ! -s "$hits_file" ]; then'
# Only the two fixture empty checks after fx_st (ban regex / abs-docker).
needle_a = 'FAIL: ban regex did not match fixture contents'
needle_b = 'FAIL: abs-docker ban regex did not match fixture contents'
targets = []
pos = 0
while True:
    j = t.find(old, pos)
    if j < 0:
        break
    window = t[j:j+200]
    if needle_a in window or needle_b in window:
        targets.append(j)
    pos = j + len(old)
if len(targets) <= idx:
    raise SystemExit(f'fixture empty-check idx {idx} not found')
j = targets[idx]
# Replace this if-block opener with if false
t = t[:j] + 'if false; then  # mutated: skip empty fixture check' + t[j+len(old):]
p.write_text(t)
PY
    }
    for fx_idx in 0 1; do
        other=$((1 - fx_idx))
        cp "$REPO_ROOT/scripts/check-no-engine-bin-env.sh" "$demo_g2/scripts/"
        install_grep_shim "$shim" fixture
        pin_grep_seam "$demo_g2/scripts/check-no-engine-bin-env.sh" "$shim"
        # Mute sibling by original index; target remains as the sole live fx_st.
        mutate_ge2_site "$demo_g2/scripts/check-no-engine-bin-env.sh" fx_st "$other"
        mute_fixture_empty "$demo_g2/scripts/check-no-engine-bin-env.sh" "$other"
        set +e
        eout=$(bash "$demo_g2/scripts/check-no-engine-bin-env.sh" "$demo_g2" 2>&1)
        est=$?
        set -e
        if [ "$est" -eq 0 ] || ! printf '%s\n' "$eout" | grep -q 'unscannable (fixture)'; then
            echo "FAIL: B3 healthy engine fx_st[$fx_idx] must FAIL unscannable (fixture): $eout"
            rm -rf "$demo_g2" "$shimdir"; exit 1
        fi
        # After sibling mute, the target is the only remaining fx_st / empty-check.
        mutate_ge2_site "$demo_g2/scripts/check-no-engine-bin-env.sh" fx_st 0
        mute_fixture_empty "$demo_g2/scripts/check-no-engine-bin-env.sh" 0
        set +e
        eout=$(bash "$demo_g2/scripts/check-no-engine-bin-env.sh" "$demo_g2" 2>&1)
        est=$?
        set -e
        if printf '%s\n' "$eout" | grep -q 'unscannable (fixture)'; then
            echo "FAIL: B3 mutant fx_st[$fx_idx] must not emit unscannable (fixture): $eout"
            rm -rf "$demo_g2" "$shimdir"; exit 1
        fi
    done

    # Porcelain: mutate each -ge 2 site with site-selective seam.
    for site_spec in \
        'gh_st|grep_hits|unscannable (grep_hits)' \
        'sf_vst|sf_comment|unscannable (scan_file:comment-filter)' \
        'sil_vst|sil_comment|unscannable (scan_silencers:comment-filter)' \
        'sil_sst|sil_filter|unscannable (scan_silencers:silencer-filter)'
    do
        IFS='|' read -r var mode needle <<<"$site_spec"
        cp "$REPO_ROOT/scripts/check-porcelain-failclosed.sh" "$demo_g2/scripts/"
        install_grep_shim "$shim" "$mode"
        pin_grep_seam "$demo_g2/scripts/check-porcelain-failclosed.sh" "$shim"
        set +e
        pout=$(bash "$demo_g2/scripts/check-porcelain-failclosed.sh" --skip-selftest "$demo_g2" 2>&1)
        pst=$?
        set -e
        if [ "$pst" -eq 0 ] || ! printf '%s\n' "$pout" | grep -q "FAIL: scripts/zz_ok $needle"; then
            if [ "$mode" = sil_filter ]; then
                if [ "$pst" -eq 0 ] || ! printf '%s\n' "$pout" | grep -q "$needle"; then
                    echo "FAIL: B3 healthy porcelain site $var/$mode must FAIL $needle: $pout"
                    rm -rf "$demo_g2" "$shimdir"; exit 1
                fi
            else
                echo "FAIL: B3 healthy porcelain site $var/$mode must FAIL $needle: $pout"
                rm -rf "$demo_g2" "$shimdir"; exit 1
            fi
        fi
        mutate_ge2_site "$demo_g2/scripts/check-porcelain-failclosed.sh" "$var"
        set +e
        pout=$(bash "$demo_g2/scripts/check-porcelain-failclosed.sh" --skip-selftest "$demo_g2" 2>&1)
        pst=$?
        set -e
        if printf '%s\n' "$pout" | grep -q "$needle"; then
            echo "FAIL: B3 mutant $var must not emit $needle: $pout"
            rm -rf "$demo_g2" "$shimdir"; exit 1
        fi
        if [ "$mode" != sil_filter ] && [ "$pst" -ne 0 ]; then
            echo "FAIL: B3 mutant $var must exit 0 under site seam: st=$pst $pout"
            rm -rf "$demo_g2" "$shimdir"; exit 1
        fi
    done
    rm -rf "$demo_g2" "$shimdir"

    # --- B2 / REQ2: NUL-first + NUL-later fixtures for BOTH guards ---
    demo_nul=$(mktemp -d)
    seed_guard_demo "$demo_nul"
    # NUL-first (B2 repro): must be scanned, never silently dropped.
    # Seed from committed REQ fixtures (one per guard).
    cp "$REPO_ROOT/scripts/testdata/porcelain-bypass/nul-first-status" "$demo_nul/scripts/zz4.sh"
    cp "$REPO_ROOT/scripts/testdata/engine-bin-env/nul-first-banned-export" "$demo_nul/scripts/ez4.sh"
    # NUL-later still fails.
    printf 'x\0' >"$demo_nul/scripts/zz"; printf '%s %s\n' "$_gw" "$_st" >>"$demo_nul/scripts/zz"
    printf 'x\0' >"$demo_nul/scripts/ez"; printf '%s\n' "$_BANNED" >>"$demo_nul/scripts/ez"
    # Capture via files — bash $(...) warns/strips NUL from guard stderr/stdout.
    pout_f=$(mktemp); eout_f=$(mktemp)
    set +e
    bash "$demo_nul/scripts/check-porcelain-failclosed.sh" --skip-selftest "$demo_nul" >"$pout_f" 2>&1
    pst=$?
    bash "$demo_nul/scripts/check-no-engine-bin-env.sh" "$demo_nul" >"$eout_f" 2>&1
    est=$?
    set -e
    if [ "$pst" -eq 0 ] || ! grep -q 'FAIL: scripts/zz4.sh' "$pout_f"; then
        echo "FAIL: B2/REQ2 porcelain must flag NUL-first zz4.sh: $(tr -d '\000' <"$pout_f")"
        rm -rf "$demo_nul" "$pout_f" "$eout_f"; exit 1
    fi
    if ! grep -q 'FAIL: scripts/zz' "$pout_f"; then
        echo "FAIL: REQ2 porcelain must flag NUL-later zz: $(tr -d '\000' <"$pout_f")"
        rm -rf "$demo_nul" "$pout_f" "$eout_f"; exit 1
    fi
    if [ "$est" -eq 0 ] || ! grep -q 'FAIL: scripts/ez4.sh' "$eout_f"; then
        echo "FAIL: B2/REQ2 engine must flag NUL-first ez4.sh: $(tr -d '\000' <"$eout_f")"
        rm -rf "$demo_nul" "$pout_f" "$eout_f"; exit 1
    fi
    if ! grep -q 'FAIL: scripts/ez' "$eout_f"; then
        echo "FAIL: REQ2 engine must flag NUL-later ez: $(tr -d '\000' <"$eout_f")"
        rm -rf "$demo_nul" "$pout_f" "$eout_f"; exit 1
    fi
    rm -f "$pout_f" "$eout_f"
    # Mutation on REAL selector copy: restore any-NUL / NUL-first skip → miss hits.
    python3 - "$demo_nul/scripts/list-guard-scan-files.sh" <<'PY'
import pathlib
p = pathlib.Path(__import__('sys').argv[1])
# Inject silent NUL-first skip before printf (B2 regression).
old = '  printf \'%s\\n\' "$f"'
inj = (
    '  # mutated: silently skip NUL-first (B2 regression)\n'
    '  first=$(dd if="$f" bs=1 count=1 2>/dev/null | od -An -tx1 | tr -d \' \\n\')\n'
    '  [ "$first" = "00" ] && continue\n'
    '  raw=$(wc -c <"$f" | tr -d \' \'); stripped=$(tr -d \'\\000\' <"$f" | wc -c | tr -d \' \')\n'
    '  [ "$raw" != "$stripped" ] && continue\n'
    '  printf \'%s\\n\' "$f"'
)
t = p.read_text()
if old not in t:
    raise SystemExit('NUL skip inject: printf site missing')
p.write_text(t.replace(old, inj, 1))
PY
    set +e
    pout=$(bash "$demo_nul/scripts/check-porcelain-failclosed.sh" --skip-selftest "$demo_nul" 2>&1)
    pst=$?
    eout=$(bash "$demo_nul/scripts/check-no-engine-bin-env.sh" "$demo_nul" 2>&1)
    est=$?
    set -e
    if [ "$pst" -ne 0 ]; then
        echo "FAIL: B2 mutation (NUL skip) porcelain must miss (want 0): $pout"
        rm -rf "$demo_nul"; exit 1
    fi
    if [ "$est" -ne 0 ]; then
        echo "FAIL: B2 mutation (NUL skip) engine must miss (want 0): $eout"
        rm -rf "$demo_nul"; exit 1
    fi
    rm -rf "$demo_nul"

    # --- REQ1: Non-UTF8 \xff on hit line — BOTH guards; pin UTF-8 for mutant ---
    demo_ff=$(mktemp -d)
    seed_guard_demo "$demo_ff"
    printf '%s %s' "$_gw" "$_st" >"$demo_ff/scripts/zz"; printf '\xff\n' >>"$demo_ff/scripts/zz"
    printf '%s' "${_u}${_db}" >"$demo_ff/scripts/ez"; printf '\xff\n' >>"$demo_ff/scripts/ez"
    set +e
    pout=$(bash "$demo_ff/scripts/check-porcelain-failclosed.sh" --skip-selftest "$demo_ff" 2>&1)
    pst=$?
    eout=$(bash "$demo_ff/scripts/check-no-engine-bin-env.sh" "$demo_ff" 2>&1)
    est=$?
    set -e
    if [ "$pst" -eq 0 ] || ! printf '%s\n' "$pout" | grep -q 'FAIL: scripts/zz'; then
        echo "FAIL: REQ1 porcelain must flag ${_gw} ${_st} + \\xff: $pout"
        rm -rf "$demo_ff"; exit 1
    fi
    if [ "$est" -eq 0 ] || ! printf '%s\n' "$eout" | grep -q 'FAIL: scripts/ez'; then
        echo "FAIL: REQ1 engine must flag abs docker + \\xff: $eout"
        rm -rf "$demo_ff"; exit 1
    fi
    # Mutation on REAL copies: drop LC_ALL=C. Run under UTF-8 so miss is observable
    # even when the suite itself runs with LC_ALL=C / LANG unset.
    utf8_loc=""
    if utf8_loc=$(pick_utf8_locale); then
        # No .bak under scripts/ — backups are scanned and trip engine bans in comments.
        # Drop LC_ALL=C from pinned `"$GREP"` scan sites (portable; no GNU sed -i).
        python3 - "$demo_ff/scripts/check-porcelain-failclosed.sh" \
            "$demo_ff/scripts/check-no-engine-bin-env.sh" <<'PY'
import pathlib, sys
for path in sys.argv[1:]:
    p = pathlib.Path(path)
    t = p.read_text()
    t = t.replace('LC_ALL=C "$GREP" -a', '"$GREP" -a')
    p.write_text(t)
PY
        set +e
        pout=$(LC_ALL="$utf8_loc" LANG="$utf8_loc" \
            bash "$demo_ff/scripts/check-porcelain-failclosed.sh" --skip-selftest "$demo_ff" 2>&1)
        pst=$?
        eout=$(LC_ALL="$utf8_loc" LANG="$utf8_loc" \
            bash "$demo_ff/scripts/check-no-engine-bin-env.sh" "$demo_ff" 2>&1)
        est=$?
        set -e
        if [ "$pst" -ne 0 ]; then
            echo "FAIL: REQ1 mutation (no LC_ALL=C) porcelain must miss \\xff under $utf8_loc (want 0): $pout"
            rm -rf "$demo_ff"; exit 1
        fi
        if [ "$est" -ne 0 ]; then
            echo "FAIL: REQ1 mutation (no LC_ALL=C) engine must miss \\xff under $utf8_loc (want 0): $eout"
            rm -rf "$demo_ff"; exit 1
        fi
    else
        echo "NOTICE: skipping REQ1 LC_ALL=C-drop mutation — no UTF-8 locale available"
    fi
    rm -rf "$demo_ff"

    # --- REQ3: Scope = main — BOTH guards scan nested testdata + repoguard ---
    demo_scope=$(mktemp -d)
    seed_guard_demo "$demo_scope"
    mkdir -p "$demo_scope/scripts/other/testdata" "$demo_scope/scripts/repoguard" "$demo_scope/scripts/testdata"
    printf '%s %s\n' "$_gw" "$_st" >"$demo_scope/scripts/other/testdata/leak.sh"
    printf '%s %s\n' "$_gw" "$_st" >"$demo_scope/scripts/repoguard/leak.go"
    printf '%s %s\n' "$_gw" "$_st" >"$demo_scope/scripts/testdata/ok-porc.sh"
    printf '%s\n' "${_u}${_db}" >"$demo_scope/scripts/other/testdata/eleak.sh"
    printf '%s\n' "${_u}${_db}" >"$demo_scope/scripts/repoguard/eleak.go"
    printf '%s\n' "${_u}${_db}" >"$demo_scope/scripts/testdata/ok-eng.sh"
    set +e
    pout=$(bash "$demo_scope/scripts/check-porcelain-failclosed.sh" --skip-selftest "$demo_scope" 2>&1)
    pst=$?
    eout=$(bash "$demo_scope/scripts/check-no-engine-bin-env.sh" "$demo_scope" 2>&1)
    est=$?
    set -e
    if [ "$pst" -eq 0 ] \
        || ! printf '%s\n' "$pout" | grep -q 'FAIL: scripts/other/testdata/leak.sh' \
        || ! printf '%s\n' "$pout" | grep -q 'FAIL: scripts/repoguard/leak.go'; then
        echo "FAIL: REQ3 porcelain must scan nested testdata + repoguard: $pout"
        rm -rf "$demo_scope"; exit 1
    fi
    if printf '%s\n' "$pout" | grep -q 'scripts/testdata/ok-porc.sh'; then
        echo "FAIL: REQ3 porcelain must NOT scan scripts/testdata/*: $pout"
        rm -rf "$demo_scope"; exit 1
    fi
    if [ "$est" -eq 0 ] \
        || ! printf '%s\n' "$eout" | grep -q 'FAIL: scripts/other/testdata/eleak.sh' \
        || ! printf '%s\n' "$eout" | grep -q 'FAIL: scripts/repoguard/eleak.go'; then
        echo "FAIL: REQ3 engine must scan nested testdata + repoguard: $eout"
        rm -rf "$demo_scope"; exit 1
    fi
    if printf '%s\n' "$eout" | grep -q 'scripts/testdata/ok-eng.sh'; then
        echo "FAIL: REQ3 engine must NOT scan scripts/testdata/*: $eout"
        rm -rf "$demo_scope"; exit 1
    fi
    # Mutation on REAL selector: */testdata/* broadly → nested leak missed (both).
    python3 - "$demo_scope/scripts/list-guard-scan-files.sh" <<'PY'
import pathlib, sys
p = pathlib.Path(sys.argv[1])
p.write_text(p.read_text().replace('scripts/testdata/*', '*/testdata/*'))
PY
    set +e
    pout=$(bash "$demo_scope/scripts/check-porcelain-failclosed.sh" --skip-selftest "$demo_scope" 2>&1)
    eout=$(bash "$demo_scope/scripts/check-no-engine-bin-env.sh" "$demo_scope" 2>&1)
    set -e
    if printf '%s\n' "$pout" | grep -q 'FAIL: scripts/other/testdata/leak.sh'; then
        echo "FAIL: REQ3 mutation (*/testdata/*) porcelain must miss nested leak: $pout"
        rm -rf "$demo_scope"; exit 1
    fi
    if printf '%s\n' "$eout" | grep -q 'FAIL: scripts/other/testdata/eleak.sh'; then
        echo "FAIL: REQ3 mutation (*/testdata/*) engine must miss nested leak: $eout"
        rm -rf "$demo_scope"; exit 1
    fi
    # Engine-specific mutant: skip scripts/repoguard/* → suite must kill (miss eleak).
    cp "$REPO_ROOT/scripts/list-guard-scan-files.sh" "$demo_scope/scripts/"
    cp "$REPO_ROOT/scripts/check-no-engine-bin-env.sh" "$demo_scope/scripts/"
    python3 - "$demo_scope/scripts/check-no-engine-bin-env.sh" <<'PY'
import pathlib, sys
p = pathlib.Path(sys.argv[1])
old = 'case "$f" in'
new = 'case "$f" in\n    scripts/repoguard/*) continue ;;'
t = p.read_text()
if old not in t:
    raise SystemExit('missing case "$f" in engine guard')
p.write_text(t.replace(old, new, 1))
PY
    set +e
    eout=$(bash "$demo_scope/scripts/check-no-engine-bin-env.sh" "$demo_scope" 2>&1)
    est=$?
    set -e
    if printf '%s\n' "$eout" | grep -q 'FAIL: scripts/repoguard/eleak.go'; then
        echo "FAIL: REQ3 engine mutation (skip repoguard) must miss eleak: $eout"
        rm -rf "$demo_scope"; exit 1
    fi
    rm -rf "$demo_scope"

    # --- REQ4: Lister exit 2 — BOTH guards; assert specific FAIL line; heredoc on REAL ---
    demo_crash=$(mktemp -d)
    seed_guard_demo "$demo_crash"
    printf '%s %s\n' "$_gw" "$_st" >"$demo_crash/scripts/zz"
    printf '%s\n' "${_u}${_db}" >"$demo_crash/scripts/ez"
    cat >"$demo_crash/scripts/list-guard-scan-files.sh" <<'MUT_CRASH'
#!/usr/bin/env bash
exit 2
MUT_CRASH
    chmod +x "$demo_crash/scripts/list-guard-scan-files.sh"
    set +e
    pout=$(bash "$demo_crash/scripts/check-porcelain-failclosed.sh" --skip-selftest "$demo_crash" 2>&1)
    pst=$?
    eout=$(bash "$demo_crash/scripts/check-no-engine-bin-env.sh" "$demo_crash" 2>&1)
    est=$?
    set -e
    if [ "$pst" -eq 0 ] || ! printf '%s\n' "$pout" | grep -q 'FAIL: list-guard-scan-files.sh exited 2 (porcelain scan aborted)'; then
        echo "FAIL: REQ4 porcelain must FAIL lister exit 2 line: $pout"
        rm -rf "$demo_crash"; exit 1
    fi
    if [ "$est" -eq 0 ] || ! printf '%s\n' "$eout" | grep -q 'FAIL: list-guard-scan-files.sh exited 2 (engine scan aborted)'; then
        echo "FAIL: REQ4 engine must FAIL lister exit 2 line: $eout"
        rm -rf "$demo_crash"; exit 1
    fi
    # Mutation on REAL guard copies: restore heredoc $(lister) swallow → exit 0.
    cp "$REPO_ROOT/scripts/check-porcelain-failclosed.sh" "$demo_crash/scripts/"
    cp "$REPO_ROOT/scripts/check-no-engine-bin-env.sh" "$demo_crash/scripts/"
    chmod +x "$demo_crash/scripts/"*.sh
    mutate_heredoc_swallow "$demo_crash/scripts/check-porcelain-failclosed.sh" '--exclude-testdata scripts'
    mutate_heredoc_swallow "$demo_crash/scripts/check-no-engine-bin-env.sh" '--exclude-testdata scripts .github'
    set +e
    pout=$(bash "$demo_crash/scripts/check-porcelain-failclosed.sh" --skip-selftest "$demo_crash" 2>&1)
    pst=$?
    eout=$(bash "$demo_crash/scripts/check-no-engine-bin-env.sh" "$demo_crash" 2>&1)
    est=$?
    set -e
    if [ "$pst" -ne 0 ]; then
        echo "FAIL: REQ4 mutation (heredoc swallow) porcelain must exit 0: st=$pst $pout"
        rm -rf "$demo_crash"; exit 1
    fi
    if [ "$est" -ne 0 ]; then
        echo "FAIL: REQ4 mutation (heredoc swallow) engine must exit 0: st=$est $eout"
        rm -rf "$demo_crash"; exit 1
    fi
    rm -rf "$demo_crash"
    for engfix in banned-export.sh banned-command-p-docker.sh banned-abs-docker.sh; do
        if [[ ! -f "$REPO_ROOT/scripts/testdata/engine-bin-env/$engfix" ]]; then
            echo "FAIL: missing engine-bin ban fixture $engfix"
            exit 1
        fi
    done
    if ! rg -q 'CMD_P_RE=' "$REPO_ROOT/scripts/check-no-engine-bin-env.sh"; then
        echo "FAIL: check-no-engine-bin-env.sh missing command -p <engine> ban"
        exit 1
    fi
    if ! rg -q 'ABS_RE=' "$REPO_ROOT/scripts/check-no-engine-bin-env.sh"; then
        echo "FAIL: check-no-engine-bin-env.sh missing absolute-path engine ban"
        exit 1
    fi
    if ! rg -q 'alpine:latest' "$REPO_ROOT/scripts/testdata/workflow-image-pins/unpinned/container-string.yml"; then
        echo "FAIL: container-string fixture must use alpine:latest"
        exit 1
    fi
    if ! rg -q 'docker://alpine:latest' "$REPO_ROOT/scripts/testdata/workflow-image-pins/unpinned/uses-docker.yml"; then
        echo "FAIL: uses-docker fixture must use docker://alpine:latest"
        exit 1
    fi

    # Wrapper airtight: reject positionals-before-key, image-shaped keys, missing --,
    # and dropped docker-run flags outside the closed allowlist.
    set +e
    wout=$(bash "$REPO_ROOT/scripts/run-container-image.sh" --rm bash-3.2.57 -- true 2>&1)
    wst=$?
    set -e
    if [[ $wst -eq 0 ]]; then
        echo "FAIL: wrapper accepted flag before key: $wout"
        exit 1
    fi
    set +e
    wout=$(bash "$REPO_ROOT/scripts/run-container-image.sh" 'alpine:latest' -- true 2>&1)
    wst=$?
    set -e
    if [[ $wst -eq 0 ]]; then
        echo "FAIL: wrapper accepted image-shaped key: $wout"
        exit 1
    fi
    set +e
    wout=$(bash "$REPO_ROOT/scripts/run-container-image.sh" bash-3.2.57 --rm 2>&1)
    wst=$?
    set -e
    if [[ $wst -eq 0 ]]; then
        echo "FAIL: wrapper accepted missing -- separator: $wout"
        exit 1
    fi
    set +e
    wout=$(bash "$REPO_ROOT/scripts/run-container-image.sh" bash-3.2.57 --privileged -- true 2>&1)
    wst=$?
    set -e
    if [[ $wst -eq 0 ]]; then
        echo "FAIL: wrapper accepted dropped --privileged flag: $wout"
        exit 1
    fi
    if ! printf '%s\n' "$wout" | rg -q 'unknown/disallowed docker-run flag'; then
        echo "FAIL: wrapper --privileged rejection missing disallow message: $wout"
        exit 1
    fi
    if ! rg -q 'Closed docker-run flag set' "$REPO_ROOT/scripts/run-container-image.sh"; then
        echo "FAIL: run-container-image.sh missing closed flag-set documentation"
        exit 1
    fi
    # Closed set must not re-admit dropped flags.
    flag_allow=$(sed -n '/^flag_bool/,/^}/p; /^flag_value/,/^}/p' "$REPO_ROOT/scripts/run-container-image.sh")
    if printf '%s\n' "$flag_allow" | rg -q 'privileged|publish|health-cmd|--device'; then
        echo "FAIL: wrapper flag allowlist still contains dropped flags"
        exit 1
    fi

    # PJ repro forms must fail via Go selftest fixtures.
    for form in cmd-sub subshell docker-context compose-run bare-digest uses-docker uses-docker-empty \
        container-string container-image shell-key services-image; do
        if [[ ! -f "$REPO_ROOT/scripts/testdata/workflow-image-pins/unpinned/${form}.yml" ]]; then
            echo "FAIL: missing unpinned PJ/form fixture $form"
            exit 1
        fi
        if [[ ! -f "$REPO_ROOT/scripts/testdata/workflow-image-pins/pinned/${form}.yml" ]]; then
            echo "FAIL: missing pinned twin $form"
            exit 1
        fi
    done
    for dform in dockerfile-from from-platform from-scratch from-stage; do
        if [[ ! -f "$REPO_ROOT/scripts/testdata/workflow-image-pins/unpinned-dirs/${dform}/Dockerfile" ]]; then
            echo "FAIL: missing unpinned-dirs/$dform fixture"
            exit 1
        fi
    done

    # Makefile write-baseline failure must stop make (not ignored via ';').
    if ! rg -q 'check-test-porcelain\.sh --write-baseline .* \|\| \{' "$MAKEFILE"; then
        echo "FAIL: Makefile write-baseline missing || fail-closed"
        exit 1
    fi
    mkdemo=$(mktemp -d)
    mkdir -p "$mkdemo/scripts"
    printf '%s\n' '#!/usr/bin/env bash' 'echo forced-baseline-failure >&2' 'exit 1' \
        >"$mkdemo/scripts/check-test-porcelain.sh"
    chmod +x "$mkdemo/scripts/check-test-porcelain.sh"
    cat >"$mkdemo/Makefile" <<'EOF'
test:
	@tmp=$$(mktemp); \
	pre=$$(mktemp); \
	scripts/check-test-porcelain.sh --write-baseline . "$$pre" || { rm -f "$$pre" "$$tmp"; exit 1; }; \
	echo SHOULD_NOT_REACH; \
	exit 0
EOF
    set +e
    mkout=$(make -C "$mkdemo" test 2>&1)
    mkst=$?
    set -e
    rm -rf "$mkdemo"
    if [[ $mkst -eq 0 ]]; then
        echo "FAIL: forced write-baseline failure did not stop make: $mkout"
        exit 1
    fi
    if printf '%s\n' "$mkout" | rg -q 'SHOULD_NOT_REACH'; then
        echo "FAIL: make continued after write-baseline failure: $mkout"
        exit 1
    fi

    echo "PASS: content-hash + manifest image pin + baseline fail-closed"
) && PORC_STATUS=0 || PORC_STATUS=$?
cleanup_porc

if [[ $PORC_STATUS -eq 0 ]]; then
    pass "content-hash porcelain + manifest image pin + baseline fail-closed"
else
    fail "porcelain / bash32 pin / baseline fail-closed demo failed"
fi


echo ""
if [[ $FAILURES -eq 0 ]]; then
    echo "All check-job drift tests passed"
    exit 0
else
    echo "FAIL: $FAILURES check-job drift test(s) failed"
    exit 1
fi
