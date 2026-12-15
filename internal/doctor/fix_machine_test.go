package doctor

import (
	"fmt"
	"strings"
	"testing"

	"github.com/scullxbones/armature/internal/claim"
	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/worktree"
	"pgregory.net/rapid"
)

const recoveryNow int64 = 1_700_000_000

// TestDoctorRecoveryIdempotent_REQ_STATUSMACHINE plans, materializes the ops,
// and plans again. The second plan has no status transition.
func TestDoctorRecoveryIdempotent_REQ_STATUSMACHINE(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		worker, issues, items, have := drawRecovery(t)
		first := planRecovery(issues, worker, recoveryNow, items, have)
		assertOneSortedAction(t, first)
		second := planRecovery(applyPlannedOps(t, issues, first), worker, recoveryNow, items, have)
		assertNoTransition(t, second)
	})
}

func TestRecoveryRows_DriftAmbiguousMissingAndOpenClaim(t *testing.T) {
	t.Parallel()
	live := recoveryNow - 30
	issues := map[string]*materialize.Issue{
		"drift":    {Status: ops.StatusClaimed, ClaimedBy: "doctor", ClaimedAt: live, ClaimTTL: 60, WorktreePath: "/rec/drift"},
		"drift-ip": {Status: ops.StatusInProgress, ClaimedBy: "doctor", ClaimedAt: live, ClaimTTL: 60, WorktreePath: "/rec/dip"},
		"amb":      {Status: ops.StatusClaimed, ClaimedBy: "doctor", ClaimedAt: live, ClaimTTL: 60, WorktreePath: "/rec/amb"},
		"miss-ip":  {Status: ops.StatusInProgress, ClaimedBy: "doctor", ClaimedAt: live, ClaimTTL: 60, WorktreePath: "/rec/miss"},
		"open":     {Status: ops.StatusOpen, ClaimedBy: "doctor", ClaimedAt: recoveryNow - 7200, ClaimTTL: 60},
	}
	items := []worktree.Meta{
		{Path: "/live/drift", Binding: "drift"},
		{Path: "/live/dip", Binding: "drift-ip"},
		{Path: "/a", Binding: "amb"},
		{Path: "/b", Binding: "amb"},
	}
	got := recoveryByID(planRecovery(issues, "doctor", recoveryNow, items, true))
	assertRecoveryRow(t, got["drift"], "recorded /rec/drift, live binding at /live/drift", "")
	assertRecoveryRow(t, got["drift-ip"], "path drift", "")
	assertRecoveryRow(t, got["amb"], "ambiguous worktree binding", "")
	assertRecoveryRow(t, got["miss-ip"], "in-progress + missing-worktree", ops.StatusBlocked)
	if _, ok := got["open"]; ok {
		t.Fatal("open with a leftover claim is not a doctor fix")
	}
}

func recoveryByID(actions []FixAction) map[string]FixAction {
	got := make(map[string]FixAction, len(actions))
	for _, action := range actions {
		got[action.IssueID] = action
	}
	return got
}

func assertRecoveryRow(t *testing.T, action FixAction, reason, to string) {
	t.Helper()
	if !strings.Contains(action.Reason, reason) {
		t.Fatalf("reason %q does not contain %q", action.Reason, reason)
	}
	if to == "" {
		if len(action.Ops) != 0 {
			t.Fatalf("report emitted ops: %s", action.Reason)
		}
		return
	}
	if len(action.Ops) == 0 || action.Ops[0].Payload.To != to {
		t.Fatalf("status move %s to %q", action.Reason, to)
	}
}

func TestRecoveryDiagramListsEveryRule(t *testing.T) {
	t.Parallel()
	if len(recoveryRules()) != 8 {
		t.Fatalf("recovery rules: %d", len(recoveryRules()))
	}
	diagram := recoveryDiagram()
	for _, rule := range recoveryRules() {
		if rule.to != "" && !ops.DoctorMove(rule.status, rule.to) {
			t.Fatalf("rule %s -> %s is not a doctor move", rule.status, rule.to)
		}
		if !strings.Contains(diagram, recoveryEdge(rule)) {
			t.Fatalf("diagram missing %s\n%s", recoveryEdge(rule), diagram)
		}
	}
	for _, line := range []string{
		"claimed_expired_any_any --> open: release",
		"in_progress_expired_any_any --> blocked: block",
		"claimed_live_self_none --> open: release-missing",
		"in_progress_live_self_none --> blocked: release-missing",
		"claimed_live_self_elsewhere --> claimed_live_self_elsewhere: report-drift",
		"in_progress_live_self_ambiguous --> in_progress_live_self_ambiguous: report-ambiguous",
	} {
		if !strings.Contains(diagram, line) {
			t.Fatalf("diagram missing %s\n%s", line, diagram)
		}
	}
}

func drawRecovery(t *rapid.T) (string, map[string]*materialize.Issue, []worktree.Meta, bool) {
	worker := rapid.SampledFrom([]string{"", "doctor"}).Draw(t, "worker")
	have := rapid.Bool().Draw(t, "haveInventory")
	n := rapid.IntRange(0, 4).Draw(t, "issues")
	issues := make(map[string]*materialize.Issue, n)
	var items []worktree.Meta
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("i%d", i)
		issue, metas := drawRecoveryIssue(t, id)
		issues[id] = issue
		if have {
			items = append(items, metas...)
		}
	}
	return worker, issues, items, have
}

func drawRecoveryIssue(t *rapid.T, id string) (*materialize.Issue, []worktree.Meta) {
	if rapid.IntRange(0, 9).Draw(t, "nil") == 0 {
		return nil, nil
	}
	issue := &materialize.Issue{
		ID:        id,
		Status:    rapid.SampledFrom(recoveryStatuses()).Draw(t, "status"),
		ClaimedBy: rapid.SampledFrom([]string{"", "doctor", "other"}).Draw(t, "owner"),
		ClaimTTL:  rapid.SampledFrom([]int{0, 1, 60}).Draw(t, "ttl"),
	}
	applyEdgeClocks(t, issue)
	return issue, drawBinding(t, id, issue)
}

func recoveryStatuses() []string {
	return []string{
		"", "bogus",
		ops.StatusOpen, ops.StatusClaimed, ops.StatusInProgress,
		ops.StatusDone, ops.StatusMerged, ops.StatusBlocked, ops.StatusCancelled,
	}
}

func applyEdgeClocks(t *rapid.T, issue *materialize.Issue) {
	span := int64(claim.DefaultReplayTTLMinutes) * 60
	if issue.ClaimTTL > 0 {
		span = int64(issue.ClaimTTL) * 60
	}
	activity := recoveryNow - span + rapid.SampledFrom([]int64{-120, -2, -1, 0, 1, 2, 120}).Draw(t, "ttlEdge")
	switch rapid.IntRange(0, 2).Draw(t, "clock") {
	case 0:
		issue.ClaimedAt = activity
	case 1:
		issue.LastHeartbeat = activity
	default:
		issue.LastClaimingWorkerActivity = activity
	}
}

func drawBinding(t *rapid.T, id string, issue *materialize.Issue) []worktree.Meta {
	recorded := "/rec/" + id
	live := "/live/" + id
	switch rapid.SampledFrom([]string{"none", "at", "at-empty", "elsewhere", "ambiguous"}).Draw(t, "binding") {
	case "at":
		issue.WorktreePath = recorded
		return []worktree.Meta{{Path: recorded, Binding: id}}
	case "at-empty":
		return []worktree.Meta{{Path: live, Binding: id}}
	case "elsewhere":
		issue.WorktreePath = recorded
		return []worktree.Meta{{Path: live, Binding: id}}
	case "ambiguous":
		issue.WorktreePath = recorded
		return []worktree.Meta{{Path: recorded, Binding: id}, {Path: live, Binding: id}}
	default:
		issue.WorktreePath = recorded
		return nil
	}
}

func applyPlannedOps(t *rapid.T, issues map[string]*materialize.Issue, actions []FixAction) map[string]*materialize.Issue {
	state := materialize.NewState()
	for id, issue := range issues {
		if issue == nil {
			continue
		}
		copied := *issue
		state.Issues[id] = &copied
	}
	for _, action := range actions {
		for _, op := range action.Ops {
			if err := state.ApplyOp(op); err != nil {
				t.Fatalf("apply %s %s: %v", op.Type, op.TargetID, err)
			}
		}
	}
	return state.Issues
}

func assertOneSortedAction(t *rapid.T, actions []FixAction) {
	seen := map[string]bool{}
	for i, action := range actions {
		if i > 0 && action.IssueID < actions[i-1].IssueID {
			t.Fatalf("order %s before %s", actions[i-1].IssueID, action.IssueID)
		}
		if seen[action.IssueID] {
			t.Fatalf("two actions for %s", action.IssueID)
		}
		seen[action.IssueID] = true
	}
}

func assertNoTransition(t *rapid.T, actions []FixAction) {
	for _, action := range actions {
		for _, op := range action.Ops {
			if op.Type == ops.OpTransition {
				t.Fatalf("status move %s -> %s (%s)", action.IssueID, op.Payload.To, action.Reason)
			}
		}
	}
}
