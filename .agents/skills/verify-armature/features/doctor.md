# Product doctor health check

`arm doctor` is the user-facing D1–D15 health report for a **bootstrapped** repo: git/ops divergence, stale claims, orphaned ops, parent refs, cycles, uncited issues, worker-id mismatches, scope artifacts, unmanaged worktrees, config.json, ops remote tracking (D11), ops-worktree lag (D12), merged without delivery match (D13), done-under-merged parent (D14), done tip not on the integration branch (D15). Exit 0 means no error-severity checks (warnings still print). D11 warns on missing/stale `origin/_armature` local-only ops; probe failures are errors. D12 is an **error** when the ops worktree is behind `origin/_armature` after a successful fetch (plain doctor exits 1); fetch failure is also an error. D13 warns when a `merged` leaf has no stored delivery match and never demotes it. D14 warns when an issue is still `done` under a merged ancestor, and the CLI folds open, claimed, and in-progress work under a merged ancestor into that same row (message `Done or open/claimed work under a merged ancestor` when those items are present). Merged-under-cancelled is not this check. This is distinct from the verification skill's isolation Doctor.

## Sub-features

- Default report: one envelope `{count, checks, help}` under `--format agent|json`. Each check is `{check, severity, message, items?, verbose_items?}`. `verbose_items` appears only on D3 under `--verbose`.
- `--strict`: warnings become failing. Stderr is `doctor --strict: N warning(s) promoted to errors`. The envelope stays on stdout.
- `--verbose`: extra **D3** context only (adds `verbose_items` with `file:line` locations; `Run` builds that map only when verbose). It does **not** change D6 — D6 already lists uncited issue ids in `items` on every run. The flag's own help text claims otherwise; the output does not.
- `--fix`: append ops to release expired `claimed` → `open` and expire `in-progress` → `blocked`. A third path also releases a claim whose worktree/branch has gone missing (`releaseMissingWorktreeClaim` in `internal/doctor/fix.go`), which is not TTL-driven. That missing-worktree repair runs only for claims owned by the invoking worker (`issue.ClaimedBy != workerID` is skipped in `PlanFixes`); another clone's live worktree is not visible locally, so a coordinator must not expect `doctor --fix` to release another worker's claim.
- `--dry-run` (only with `--fix`): print the plan, write no ops

## How to get to it (user POV)

After bootstrap:

```bash
arm --repo "$TARGET" --format agent --non-interactive doctor
```

Human prints `✓ D1: ...` lines. Unbootstrapped repos fail with `DOCTOR-1` / `armature.ops-worktree-path must be set` and `next_actions` `arm bootstrap`, `arm worker-init`.

## Driving it with arm-verify.sh

Preconditions: launch succeeded; target is bootstrapped (helper bootstraps if needed). This drive is the **product** command, not `arm-verify.sh doctor`.

```bash
.agents/skills/verify-armature/scripts/arm-verify.sh drive doctor
```

Raw equivalent:

```bash
"$ARM" --repo "$TARGET" --format agent --non-interactive doctor
# second read: checks are exactly D1–D15 in Run order
test -f "$TARGET/.armature/config.json"
```

The drive first seeds a deterministic warning by creating an **uncited** issue (`TASK-VERIFY-DOCTOR`), which D6 reports at warning severity. Without it a pristine repo has nothing for `--strict` to promote, so a `--strict` that silently ignored the flag would still exit 0. It then adds a local bare `origin.git` and pushes `_armature` **after** that create. A bootstrapped repo with no `origin` remote is not a clean doctor: D11's fetch cannot read `remote.origin.url` and the check is an **error** (`Could not verify ops remote tracking tip`), so plain `doctor` exits 1. Missing `refs/heads/_armature` on a reachable origin is the D11 **warning**. The push keeps the ops worktree level with origin so D12 stays ok.

Proof: default `doctor` exits 0, `count` is 15, and `checks[].check` is exactly `D1`…`D15` with `D6` at `warning`; the same state under `--strict` exits nonzero (`doctor --strict: N warning(s) promoted to errors`) and still carries that check list. Evidence: `evidence/<run-id>/drive/00-create-uncited/`, `00d-push/`, `01-doctor/` and `02-doctor-strict/`.

To prove `--fix --dry-run` skips writes: capture `wc -c` of `.armature/ops/*.log` (or `arm log --json` line count) before and after; sizes must match. Empty plan prints JSON `null`.

D6 is unchanged by `--verbose` (byte-identical `items`); that is a negative check, not a verbose proof. The flag is consumed only on D3 (`Run` fills the location map only when verbose). Seed an orphaned op (target ID absent from the issue index) and compare that finding:

```bash
"$ARM" --repo "$TARGET" --format agent --non-interactive doctor           | jq -c '.checks[]|select(.check=="D3")'
"$ARM" --repo "$TARGET" --format agent --non-interactive doctor --verbose | jq -c '.checks[]|select(.check=="D3")'
```

Default D3 lists orphan ids in `items` and omits `verbose_items`. `--verbose` adds `verbose_items` with `file:line` locations. If `--verbose` were ignored, D6 would still match and this D3 pair would not.

## Gotchas

- Unbootstrapped `--repo` is a Command Failure, not a doctor report. Bootstrap first.
- D6 uncited issues are **warnings** (exit 0) unless `--strict`.
- `--fix` is not read-only. Always try `--fix --dry-run` and observe the ops log before `--fix`.
- No `origin` remote: D11 is an **error** (probe cannot read `remote.origin.url`) and plain `doctor` exits 1. A reachable origin with no `refs/heads/_armature` is the D11 **warning** (`origin/_armature missing`). D12 skip (`Ops worktree lag not checked`) is what you get when rev-list against `origin/_armature` cannot run. If the drive seeds a remote ops branch and leaves the worktree behind, default `doctor` exits nonzero.
- D12 behind `origin/_armature` is an error, not a warning.
