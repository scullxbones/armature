# Quality Gates

## TDD is mandatory

Write failing test → minimum implementation → refactor. No exceptions. No implementation without a test.

## Two-tier gates

Armature uses a two-tier gate model (`docs/design/gate-efficiency.md` D1):

- **Fast gate** (`make check-fast`): deterministic, diff-routed; use this
  during implementation and remediation. Do **not** run the full gate on
  intermediate iterations — it's expensive and most of its checks are
  irrelevant to a small remediation.
- **Publish gate** (`make check`): unchanged in scope and rigor; mandatory
  exactly twice per task lifecycle — once at the final task head, once
  cumulatively at story integration. A green fast gate is sufficient to
  iterate; only a green publish gate confers delivery (Constitution I5).

## `make check` must pass before every commit/push

```bash
make check   # serial full publish: union of check-static + check-core + mutate
```

Fix failures; never suppress. Linters: `govet`, `errcheck`, `ineffassign`, `staticcheck`, `misspell`, `unconvert`, `goimports`, plus `depguard` as the hard modularity hold (`.golangci.yml` fences are the package map; overnight GNHF may shrink them, feature work must not widen an allow-list or remove a deny without an ADR — docs/design/quality-controls.md C7, docs/adr/0004-deep-module-depguard-boundaries.md, docs/adr/0023-depguard-allow-list-widens-are-adr-class.md). No `//nolint` without justification. Current thresholds: statement coverage cmd ≥83% / internal ≥86% (per-tree), mutant-coverage ≥92%, efficacy ≥99%. Ratchet policy, amended by ADR 0015 Decision 3 (docs/adr/0015-recalibrate-mutation-and-coverage-gates.md): statement-coverage thresholds are seeded a point or so below each tree's measured value and ratchet upward from there; `mutant-coverage` is a secondary reachability proxy held at a single repo-wide 92 after the one-time Decision 2 correction (removal of an unintended double gate with per-tree statement coverage), and ratchets upward from there; efficacy is ratchet-only-up, unamended. Lowering any threshold requires a new ADR.

This is the commit/push gate. It's distinct from `arm validate --ci` / `arm doctor`, which is the task-completion sanity check — see [workflow.md](workflow.md).

`check` runs the unit suite exactly once: `coverage` runs `go test -coverprofile=coverage.out`, and `coverage-check` depends on `coverage` then reads that same profile rather than re-running the suite (docs/design/gate-efficiency.md D3). `make check` has no prerequisites; it loops `make check-job` so `make -j check` stays serial. Standalone `make coverage-check` generates a current profile first. `test-coverage-check` exercises the threshold script on fixtures and does not re-run the suite. PR body coverage figures must be copied word-for-word from the check-core / `coverage-check` lines (`cmd coverage: …%` / `internal coverage: …%`); agents can verify with `scripts/pr-coverage-quote-check.sh` (CI fails when the body has no coverage quotes; compare in integer hundredths — `|round(x×100)|` diff ≤ 10 passes, 11 fails; `check-core` fetches the **live** PR body via `gh api` and uploads `coverage-check.log` before compare so a failed compare still leaves the artifact. A missing or wrong quote fails that required job. Paste the two percentages from the head SHA's `coverage-check.log` into the PR body. On `pull_request` `edited`, `.github/workflows/pr-coverage-quotes-on-edit.yml` compares the live body to that same log (it does not recompute coverage) and reruns `check-core` in quote-only mode when the job is red only because of the quote, or green while the body no longer matches. The required check updates on the same head SHA. An empty retrigger commit is not part of the flow. `ci.yml` does not subscribe to `edited`, so required job names are never emitted as skipped. Fixture coverage is `test-pr-coverage-quote-check` and `test-quote-verdict-gates-check-core` under check-static). The internal ≥ 86% floor in `coverage-check.sh` stays a hard suite failure and is independent of the quote tolerance; a body edit does not clear it.

## CI required checks

PR wall is the **max** of three required GitHub Actions jobs (no `needs` between them, no aggregator job named `check`). Rigor matches local `make check`; only the schedule changes.

| Context | Runs |
|---|---|
| `check-core` | coverage suite once + thresholds, validate-skills, validate-doc-examples, census-drift, git-test hermetic, surface-budget |
| `check-static` | **owns commit-subjects on `pull_request` only** (PR `head.sha` + `fetch-depth: 0` + `origin/main` fetch); skipped on `push` to main (tip == `origin/main` after fetch → empty range). Then lint / crosscompile / check-job drift and the rest of the static partition |
| `mutate` | gremlins on `./internal` then `./cmd` (full, every PR) |
| `check-git-2-34` | checksum-pinned Git **2.34.0** on PATH, then `make check-git-floor` (CHECK_JOBS only — proves S12 on the floor; no commit-subjects) |
| `check-bash32` | **Runtime fail-closed:** every CI job PATH-shadows `docker\|podman\|buildx\|nerdctl\|ctr\|finch\|lima\|crictl` (stubs fail); `scripts/run-container-image.sh` resolves docker from a fixed absolute-path allowlist (no engine-path env override) + manifest key `bash-3.2.57`. Self-check: bare `docker run` fails; wrapper smoke on this job. Inside the image: closed Alpine v3.22 git `.apk` set (`scripts/alpine-v322-git-apks.sha256` via `scripts/fetch-alpine-git-apks.sh`) then `apk add --no-network` (`--allow-untrusted` only for those sha-checked files). Host Bash 4+ fixtures exit 0; 3.2.57 non-zero. **Static:** `scripts/workflowimagepins` — ref/digest findings **blocking**; external action `uses:` must be a 40-character lowercase commit SHA (**blocking**, including first-party actions, `owner/repo/path@ref`, job-level reusable workflows, and composite `runs.steps`; `./`, `../`, and `$/` only when the path stays inside the checkout; `docker://` and `image:` stay on the digest policy); engine-word findings advisory only; selftest fail-closed. YAML parse errors fail the scan. `.git`, `testdata`, `vendor`, and `node_modules` are not production roots. Porcelain git confined to `scripts/porcelain-git.sh` (temp-file status; hash-object fail-closed). |

`check-bash32` fetches that closed apk set with `scripts/fetch-alpine-git-apks.sh` before the container starts. The trusted bytes are `scripts/alpine-v322-git-apks.sha256`. Alpine's v3.22 branch publishes only the latest build of each package and deletes the previous filename, so a pinned name the index no longer lists fails the job. The fetcher does not use `curl --retry-all-errors` (that retries an HTTP 404 and, with `-f`/`-s`, hides the URL). Each failed attempt logs the exact URL and HTTP status. Transport failures are retried with backoff on the same URL. An HTTP 404 or 410, or a 200 whose sha256 does not match the pin, is not retried on that URL. When `ALPINE_APK_BASE_URL` is unset, `https://dl-4.alpinelinux.org/alpine/v3.22/main/x86_64` is tried after `https://dl-cdn.alpinelinux.org/alpine/v3.22/main/x86_64`. `sha256sum -c` still runs on the closed set. A missing apk is not skipped.

Every CI job runs `scripts/assert-git-min.sh` so runner images cannot silently fall below Git 2.34. The product runtime check (`adapters.RequireMinGit` / `MinGitVersion`) matches that floor.

Pinned tool binaries (`rg`, `golangci-lint`, `gremlins`, `syft`) come from `scripts/install-verified-github-release.sh` at the exact Makefile version. The only trusted digest is `scripts/github-release.sha256`. Each install downloads the tarball again. The fetch tries the GitHub release asset API a few times (at most two extra attempts), then the release download URL for the rest of the wall-clock budget. Requests send no credentials. Redirects are limited to https by curl (`--proto-redir`). `TOOL_FETCH_RETRY_MAX_TIME` (default 120) is the wall-clock budget for one artifact. Each curl uses a shorter per-attempt deadline so a hung asset API still leaves time for the release URL. A non-positive remainder is not passed to curl, because `--max-time 0` means no limit. A checksum mismatch fails the install and is not retried.

Windows `test-os` does not use the image `make.exe` (that file is MinGW `mingw32-make`, and its version floats with the image). `scripts/install-windows-make.sh` installs GNU Make **4.4.1** from `scripts/windows-make.sha256`: the ezwinports zip on SourceForge, then the Chocolatey `make` 4.4.1 nupkg if that source is exhausted. Each archive has its own SHA-256. `make.exe` (`cc6dc291113dcbcc7735835acbfc23c52ed037e4e124ff2d7a0aeae6df563a9f`) is hashed again before it is prepended to `PATH`. Each source gets at most four fetch attempts with backoff. A checksum mismatch does not retry that source. When every source is exhausted the step exits non-zero; it does not skip make.

`make test` / `make coverage` capture a **content-hash** porcelain baseline (`scripts/check-test-porcelain.sh --write-baseline`): each dirty/untracked path is recorded with a digest, so rewriting an already-modified tracked file fails even when the porcelain status line is unchanged.

Lean **(b)** class: version-pinned / partitioned legs run `make check-job` (or `make check-git-floor`); **commit-subjects runs in exactly one CI job** (`check-static`) that already has the correct range (PR tip, not the synthetic merge SHA). Bare `make check` is local/publish-gate only. `scripts/check-commit-subjects.sh` fails loud on empty or merge-only ranges (never pass while checking nothing). Expected wall is ~max of the two ~4m poles plus setup (~6m); the exact-2.34 leg is an additional supply-chain proof.

**`origin/main` class rule:** targets that need `origin/main` (`make check` via `check-commit-subjects`, `make commit-subjects-check`, `make check-fast`) may run in CI only when that ref is present — `git fetch --no-tags origin main:refs/remotes/origin/main` (no depth cap when the checkout already used `fetch-depth: 0`; a shallow main fetch can leave `origin/main` short of the real branch point so `origin/main..HEAD` includes pre-branch unscoped commits) or `fetch-depth: 0` on checkout — still with `persist-credentials: false`. Partitioned `check-job` / `check-git-floor` legs do not depend on `origin/main`. `scripts/test_check_jobs.sh` enforces the mapping.

Keep `e2eharness`, `validate-graph`, and the `test-os` matrix as they are. Ubuntu `test-os` skips `make test-ci` on pull_request/push (check-core already ran the suite) and still runs it when this workflow is called with `os-matrix-only` (tag releases skip check-core). macos and windows keep their matrix tests. Unix `make test-ci` prints per-package elapsed times (slowest first), the top 20 slowest tests, and a warning when a package exceeds 75% of `TEST_TIMEOUT`; the same report goes to `$GITHUB_STEP_SUMMARY` and the raw `go test -json` stream is uploaded as a 14-day artifact. Windows `test-ci` stays compile-only (`go test -c`). Default ruleset must require the three new context names (copy the same string form already stored for `e2eharness`) and must drop `check`.

## `make check-fast` — diff-routed fast gate

```bash
make check-fast          # routes off git diff against merge-base HEAD origin/main
BASE=<ref> make check-fast   # override the diff base (e.g. in a worktree or detached HEAD)
```

`scripts/check-fast.sh` computes the changed files against `BASE` (default
`git merge-base HEAD origin/main`) and runs only the steps implied by the
changed surfaces:

| Changed surface | Steps |
|---|---|
| `**/*.go` | lint + source-manifest-decode-check + build + `go test` on changed packages **plus reverse importers** (`go list`) |
| `skills/**`, `docs/skills/**`, `internal/skillsembed/skills/**`, `.agents/skills/**` | `validate-skills`, `validate-doc-examples` |
| `cmd/**`, `docs/design/surface-census.md`, `docs/commands.md` | `census-drift-check` |
| `internal/**/*.go`, `docs/design/surface-budget-baseline.json` | `surface-budget-check` |
| docs only | `adr-principles` lint only |

The fast gate never runs mutation testing, full coverage, or crosscompile —
those stay exclusive to `make check`. `scripts/test-check-fast.sh` (wired via
`make test-check-fast`) exercises the routing logic itself: for each surface
it asserts both that the right steps run and that the wrong ones (mutate,
coverage, crosscompile, unrelated validators) do not.

## Commands

```bash
make build           # build ./bin/arm
make install         # build → ~/.local/bin/arm
make test            # run all tests
make check-fast      # diff-routed fast gate (see above)
make check-job JOB=check-core  # one CI partition (also check-static, mutate)
make test-check-jobs # drift test: ci.yml job ids vs Makefile table
make test-check-fast # test check-fast.sh routing itself
make lint            # golangci-lint run ./... (includes mock-ban) plus mockery/go.mod mock-ban and typed source-manifest decode ownership
make coverage        # run unit suite once with -coverprofile, generate coverage.html
make coverage-check  # run coverage, then fail if cmd < 83% or internal < 86%
make surface-budget-check # fail if an internal package grew its exported identifier count
make surface-budget-ratchet # rewrite docs/design/surface-budget-baseline.json to current counts
make mutate          # gremlins mutation testing on ./internal then ./cmd
make validate-skills # validate embedded skill source
make skill           # deploy skills to .claude/skills/, .gemini/skills/, .codex/skills/
make clean           # remove bin/, dist/, *.out, coverage.html, mutesting-report/, .claude/skills/

go test ./internal/materialize/... -run TestApplyOp   # single test
go test -v ./internal/materialize/...                 # verbose
```

Dependencies: `golangci-lint` and `gremlins` must be on PATH.
