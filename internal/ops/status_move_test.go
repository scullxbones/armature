package ops

import (
	"fmt"
	"strings"
	"testing"
)

func TestClaimMoves_REQ_STATUSMACHINE(t *testing.T) {
	t.Parallel()
	for _, from := range []string{StatusOpen, StatusClaimed, StatusInProgress, StatusBlocked, StatusCancelled, StatusMerged} {
		if !ClaimMove(from) {
			t.Fatalf("claim from %s", from)
		}
	}
	if ClaimMove(StatusDone) || ClaimMove("") || ClaimMove("bogus") {
		t.Fatal("claim refuses done and unknown statuses")
	}
}

func TestReopenMoves_REQ_STATUSMACHINE(t *testing.T) {
	t.Parallel()
	for _, from := range []string{StatusDone, StatusBlocked, StatusClaimed, StatusCancelled, StatusMerged} {
		if !ReopenMove(from) {
			t.Fatalf("reopen from %s", from)
		}
	}
	if ReopenMove(StatusOpen) || ReopenMove(StatusInProgress) {
		t.Fatal("reopen is not a general transition to open")
	}
}

func TestMergedAndDoctorMoves_REQ_STATUSMACHINE(t *testing.T) {
	t.Parallel()
	if !MergedMove(StatusDone) || MergedMove(StatusOpen) || MergedMove(StatusMerged) {
		t.Fatal("merged moves only done to merged")
	}
	if !DoctorMove(StatusClaimed, StatusOpen) || !DoctorMove(StatusInProgress, StatusBlocked) {
		t.Fatal("doctor moves")
	}
	if DoctorMove(StatusDone, StatusOpen) || DoctorMove(StatusInProgress, StatusOpen) {
		t.Fatal("doctor does not reopen")
	}
}

func TestTransitionMoves_REQ_STATUSMACHINE(t *testing.T) {
	t.Parallel()
	if !TransitionMove(StatusOpen, StatusDone) || !TransitionMove(StatusDone, StatusDone) || !TransitionMove(StatusClaimed, StatusCancelled) {
		t.Fatal("transition allows known targets including same-status amendments")
	}
	if TransitionMove(StatusOpen, StatusMerged) || TransitionMove(StatusOpen, StatusClaimed) || TransitionMove("bogus", StatusDone) {
		t.Fatal("transition does not target merged or claimed and does not start from an unknown status")
	}
	if !KnownStatus(StatusOpen) || KnownStatus("") || KnownStatus("bogus") || KnownStatus("in_progress") {
		t.Fatal("known status")
	}
}

func TestReplayStatusGrandfathersInProgress_REQ_STATUSMACHINE(t *testing.T) {
	t.Parallel()
	got, ok := ReplayStatus("in_progress")
	if !ok || got != StatusInProgress {
		t.Fatalf("legacy spelling: %q %v", got, ok)
	}
	if got, ok = ReplayStatus(StatusDone); !ok || got != StatusDone {
		t.Fatalf("canonical: %q %v", got, ok)
	}
	if _, ok = ReplayStatus(""); ok {
		t.Fatal("empty to is not a replay status")
	}
	if _, ok = ReplayStatus("bogus"); ok {
		t.Fatal("bogus is not a replay status")
	}
}

func TestStatusMoveCounts_REQ_STATUSMACHINE(t *testing.T) {
	t.Parallel()
	counts := map[string]int{}
	for _, move := range buildStatusMoves() {
		counts[move.command]++
	}
	if counts[moveClaim] != 6 || counts[moveReopen] != 5 || counts[moveMerged] != 1 || counts[moveDoctor] != 2 || counts[moveTransition] != 35 {
		t.Fatalf("move counts: %v", counts)
	}
}

func TestStatusDiagramListsEveryMove(t *testing.T) {
	t.Parallel()
	diagram := statusDiagram()
	for _, move := range buildStatusMoves() {
		line := fmt.Sprintf("%s --> %s: %s", mermaidStatus(move.from), mermaidStatus(move.to), move.command)
		if !strings.Contains(diagram, line) {
			t.Fatalf("diagram missing %s\n%s", line, diagram)
		}
	}
}

func statusDiagram() string {
	var b strings.Builder
	b.WriteString("stateDiagram-v2\n")
	for _, move := range buildStatusMoves() {
		fmt.Fprintf(&b, "  %s --> %s: %s\n", mermaidStatus(move.from), mermaidStatus(move.to), move.command)
	}
	return b.String()
}

func mermaidStatus(status string) string {
	return strings.ReplaceAll(status, "-", "_")
}
