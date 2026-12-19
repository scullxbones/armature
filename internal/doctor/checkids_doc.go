package doctor

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

//go:generate go run generate_checkids_doc.go

// CheckIDsDocRelPath is the companion registry document TOPTIER-S18-T3 owns.
// Live rows are generated from LiveCheckIDs; reservation rows from OpenReservations.
const CheckIDsDocRelPath = "docs/design/doctor-check-ids.md"

// RenderCheckIDsDoc generates docs/design/doctor-check-ids.md from
// LiveCheckIDs and OpenReservations. Live rows must not be hand-edited.
func RenderCheckIDsDoc() (string, error) {
	return renderCheckIDsDoc(LiveCheckIDs(), OpenReservations())
}

// WriteCheckIDsDoc renders LiveCheckIDs + OpenReservations and writes
// CheckIDsDocRelPath under root. Used by go generate and UPDATE_CHECK_IDS_DOC=1.
func WriteCheckIDsDoc(root string) error {
	body, err := RenderCheckIDsDoc()
	if err != nil {
		return err
	}
	path := filepath.Join(root, CheckIDsDocRelPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return fmt.Errorf("write %s: %w", CheckIDsDocRelPath, err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", CheckIDsDocRelPath, err)
	}
	return nil
}

func renderCheckIDsDoc(live []string, reservations []CheckReservation) (string, error) {
	if err := validateReservations(live, reservations); err != nil {
		return "", err
	}

	var b strings.Builder
	b.WriteString("# Doctor check IDs\n\n")
	b.WriteString("Agent-facing registry of `arm doctor` check IDs.\n")
	b.WriteString("Live IDs come from `doctor.LiveCheckIDs()` (the `Run` path, in order).\n")
	b.WriteString("Open-task reservations come from `doctor.OpenReservations()`.\n")
	b.WriteString("Do not hand-edit the live table. Regenerate with `go generate ./internal/doctor`.\n")
	b.WriteString("Equivalent: `UPDATE_CHECK_IDS_DOC=1 go test ./internal/doctor -run TestCheckIDsDocMatchesLiveAndReservations_REQ_TOPTIER_S18_T3`.\n")
	b.WriteString("The drift test `TestCheckIDsDocMatchesLiveAndReservations_REQ_TOPTIER_S18_T3`\n")
	b.WriteString("fails if they diverge (without UPDATE_CHECK_IDS_DOC it does not write).\n\n")
	b.WriteString("This is an allocation ledger, not the product reference for triggers and\n")
	b.WriteString("remediation — see [validation-codes.md](../validation-codes.md) and\n")
	b.WriteString("[commands.md](../commands.md).\n\n")
	b.WriteString("## Live checks\n\n")
	b.WriteString("Generated from `doctor.LiveCheckIDs()`.\n")
	b.WriteString("The in-package indexed helper still omits D7 (worker-ID mismatches need the validated ops\n")
	b.WriteString("stream), D11 (ops remote-tracking DR needs the ops worktree), D12\n")
	b.WriteString("(ops-worktree lag needs the ops worktree), and D13 and D14 (appended after\n")
	b.WriteString("D12 in Run order); that is documented, not changed.\n")
	b.WriteString("D11 warns when `origin/_armature` is missing or local-only ops exceed the\n")
	b.WriteString("configurable `local_only_ops_stale_hours` window (default 24h); remediation\n")
	b.WriteString("names `arm push-ops` (publishes local HEAD). Probe failures are errors\n")
	b.WriteString("(`could not verify`), never OK from stale shared tracking.\n")
	b.WriteString("D12 is an error when HEAD is N>0 commits behind `origin/_armature` after a\n")
	b.WriteString("successful fetch (plain `arm doctor` exits 1). Fetch failure is also an\n")
	b.WriteString("error. Missing ops worktree stays skip-OK. Behind is not a warning:\n")
	b.WriteString("warnings get ignored, and a lagging clone cannot confirm a fresh DAG.\n")
	b.WriteString("D13 warns when a `merged` leaf has no stored delivery match (ADR 0022 §8).\n")
	b.WriteString("It never demotes; the issue stays `merged`.\n")
	b.WriteString("D14 warns when an issue is still `done` while its parent is already `merged`.\n")
	b.WriteString("Merged children under a cancelled parent (ORCRUN) are not reported.\n")
	b.WriteString("D15 warns when a `done` leaf's delivery tip is not on the integration branch.\n")
	b.WriteString("`done` is not `merged`; merge the tip, then run `arm merged`.\n\n")
	b.WriteString("<!-- live-check-ids: generated; do not hand-edit -->\n")
	b.WriteString("| ID |\n")
	b.WriteString("|----|\n")
	for _, id := range live {
		fmt.Fprintf(&b, "| `%s` |\n", id)
	}
	b.WriteString("\n## Open reservations\n\n")
	b.WriteString("Git-tracked in `internal/doctor/reservations.go` (`OpenReservations`).\n")
	b.WriteString("A held story may reserve a future ID here; it must not ship a DoD that\n")
	b.WriteString("claims a live ID. D11 is live for `TOPTIER-S12-T2`, D13 is live for\n")
	b.WriteString("`LNGHZN-S11-T4`, and D14 is live for `TOPTIER-S18-T4` (all no longer reserved).\n\n")
	b.WriteString("<!-- open-reservations: generated from OpenReservations() -->\n")
	b.WriteString("| ID | Issue | Planned |\n")
	b.WriteString("|----|-------|--------|\n")
	if len(reservations) == 0 {
		b.WriteString("| — | — | _none_ |\n")
	} else {
		for _, r := range reservations {
			fmt.Fprintf(&b, "| `%s` | `%s` | %s |\n", r.ID, r.Issue, r.Planned)
		}
	}
	b.WriteString("\n## Allocating a new ID\n\n")
	b.WriteString("1. Read `LiveCheckIDs()` and `OpenReservations()` (or this document after a\n")
	b.WriteString("   green drift test).\n")
	b.WriteString("2. Take the next unused `Dn` that appears in neither table.\n")
	b.WriteString("3. If the check is not yet wired into `Run`, add a reservation row (and put\n")
	b.WriteString("   `internal/doctor/doctor.go` in the task scope, or rewrite the DoD as\n")
	b.WriteString("   helper-only / not wired — see `internal/taskcontract`).\n")
	b.WriteString("4. When the check lands in `Run`, remove the reservation. `LiveCheckIDs`\n")
	b.WriteString("   stays in lockstep with `Run` via `TestLiveCheckIDsMatchesRun_REQ_TOPTIER_S18_T0`.\n")
	return b.String(), nil
}
