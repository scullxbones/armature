# Doctor check IDs

Agent-facing registry of `arm doctor` check IDs.
Live IDs come from `doctor.LiveCheckIDs()` (the `Run` path, in order).
Open-task reservations come from `doctor.OpenReservations()`.
Do not hand-edit the live table. Regenerate with `go generate ./internal/doctor`.
Equivalent: `UPDATE_CHECK_IDS_DOC=1 go test ./internal/doctor -run TestCheckIDsDocMatchesLiveAndReservations_REQ_TOPTIER_S18_T3`.
The drift test `TestCheckIDsDocMatchesLiveAndReservations_REQ_TOPTIER_S18_T3`
fails if they diverge (without UPDATE_CHECK_IDS_DOC it does not write).

This is an allocation ledger, not the product reference for triggers and
remediation — see [validation-codes.md](../validation-codes.md) and
[commands.md](../commands.md).

## Live checks

Generated from `doctor.LiveCheckIDs()`.
The in-package indexed helper still omits D7 (worker-ID mismatches need the validated ops
stream), D11 (ops remote-tracking DR needs the ops worktree), D12
(ops-worktree lag needs the ops worktree), and D13 and D14 (appended after
D12 in Run order); that is documented, not changed.
D11 warns when `origin/_armature` is missing or local-only ops exceed the
configurable `local_only_ops_stale_hours` window (default 24h); remediation
names `arm push-ops` (publishes local HEAD). Probe failures are errors
(`could not verify`), never OK from stale shared tracking.
D12 is an error when HEAD is N>0 commits behind `origin/_armature` after a
successful fetch (plain `arm doctor` exits 1). Fetch failure is also an
error. Missing ops worktree stays skip-OK. Behind is not a warning:
warnings get ignored, and a lagging clone cannot confirm a fresh DAG.
D13 warns when a `merged` leaf has no stored delivery match (ADR 0022 §8).
It never demotes; the issue stays `merged`.
D14 warns when an issue is still `done` while its parent is already `merged`.
Merged children under a cancelled parent (ORCRUN) are not reported.
D15 warns when a `done` leaf's delivery tip is not on the integration branch.
`done` is not `merged`; merge the tip, then run `arm merged`.

<!-- live-check-ids: generated; do not hand-edit -->
| ID |
|----|
| `D1` |
| `D2` |
| `D3` |
| `D4` |
| `D5` |
| `D6` |
| `D7` |
| `D8` |
| `D9` |
| `D10` |
| `D11` |
| `D12` |
| `D13` |
| `D14` |
| `D15` |

## Open reservations

Git-tracked in `internal/doctor/reservations.go` (`OpenReservations`).
A held story may reserve a future ID here; it must not ship a DoD that
claims a live ID. D11 is live for `TOPTIER-S12-T2`, D13 is live for
`LNGHZN-S11-T4`, and D14 is live for `TOPTIER-S18-T4` (all no longer reserved).

<!-- open-reservations: generated from OpenReservations() -->
| ID | Issue | Planned |
|----|-------|--------|
| — | — | _none_ |

## Allocating a new ID

1. Read `LiveCheckIDs()` and `OpenReservations()` (or this document after a
   green drift test).
2. Take the next unused `Dn` that appears in neither table.
3. If the check is not yet wired into `Run`, add a reservation row (and put
   `internal/doctor/doctor.go` in the task scope, or rewrite the DoD as
   helper-only / not wired — see `internal/taskcontract`).
4. When the check lands in `Run`, remove the reservation. `LiveCheckIDs`
   stays in lockstep with `Run` via `TestLiveCheckIDsMatchesRun_REQ_TOPTIER_S18_T0`.
