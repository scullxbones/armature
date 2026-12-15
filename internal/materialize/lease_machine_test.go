package materialize

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/scullxbones/armature/internal/claim"
	"github.com/scullxbones/armature/internal/ops"
	"pgregory.net/rapid"
)

// TestIssueLeaseStateMachine draws create, claim, heartbeat, transition
// (including an empty or unknown to), compensating transition, and reopen
// across three workers with clocks around a one-minute TTL.
// Each check evaluates four properties on every prefix: materialized lease
// fields match claim.Owner, a compensating transition does not change an issue
// held by a different claim, replaying the log twice matches, and status is
// one of the seven known statuses.
// The proof run is `go test -rapid.checks=1000`.
func TestIssueLeaseStateMachine(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		m := &leaseMachine{
			createdAt: map[string]int64{},
			workers:   []string{"w1", "w2", "w3"},
			ttl:       1,
			clock:     1_700_000_000,
		}
		t.Repeat(rapid.StateMachineActions(m))
	})
}

// leaseMachine draws claim/transition sequences and checks the materialized
// lease against claim.Owner. Clocks step across a 1-minute TTL boundary.
type leaseMachine struct {
	log       []ops.Op
	issues    []string
	createdAt map[string]int64
	workers   []string
	ttl       int
	clock     int64
	seq       int
}

func drawnStatuses() []string {
	return []string{
		"", "bogus",
		ops.StatusOpen, ops.StatusClaimed, ops.StatusInProgress,
		ops.StatusDone, ops.StatusMerged, ops.StatusBlocked, ops.StatusCancelled,
	}
}

func (m *leaseMachine) Create(t *rapid.T) {
	if len(m.issues) >= 3 {
		t.SkipNow()
	}
	id := fmt.Sprintf("i%d", len(m.issues))
	m.issues = append(m.issues, id)
	ts := m.stamp(t, "")
	m.createdAt[id] = ts
	m.log = append(m.log, ops.Op{
		Type: ops.OpCreate, TargetID: id, Timestamp: ts, WorkerID: m.worker(t),
		Payload: ops.Payload{Title: id, NodeType: "task"},
	})
}

func (m *leaseMachine) Claim(t *rapid.T) {
	id := m.pickIssue(t)
	m.seq++
	m.log = append(m.log, ops.Op{
		Type: ops.OpClaim, TargetID: id, Timestamp: m.stamp(t, id), WorkerID: m.worker(t),
		Payload: ops.Payload{
			TTL: m.ttl, ClaimToken: fmt.Sprintf("tok-%d", m.seq), WorktreePath: "wt/" + id,
		},
	})
}

func (m *leaseMachine) Heartbeat(t *rapid.T) {
	id := m.pickIssue(t)
	m.log = append(m.log, ops.Op{
		Type: ops.OpHeartbeat, TargetID: id, Timestamp: m.stamp(t, id), WorkerID: m.worker(t),
	})
}

func (m *leaseMachine) Transition(t *rapid.T) {
	id := m.pickIssue(t)
	m.log = append(m.log, transitionOp(id, m.stamp(t, id), m.worker(t), rapid.SampledFrom(drawnStatuses()).Draw(t, "to"), ""))
}

func (m *leaseMachine) Reopen(t *rapid.T) {
	id := m.pickIssue(t)
	m.log = append(m.log, transitionOp(id, m.stamp(t, id), m.worker(t), ops.StatusOpen, ""))
}

func (m *leaseMachine) Compensate(t *rapid.T) {
	id := m.pickIssue(t)
	token := rapid.SampledFrom([]string{"", "tok-other", m.heldToken(id)}).Draw(t, "ifToken")
	m.log = append(m.log, transitionOp(id, m.stamp(t, id), m.worker(t), rapid.SampledFrom(drawnStatuses()).Draw(t, "to"), token))
}

func (m *leaseMachine) Check(t *rapid.T) {
	ordered := append([]ops.Op(nil), m.log...)
	claim.SortForReplay(ordered)
	state := NewState()
	for i, op := range ordered {
		before := copyIssue(state.Issues[op.TargetID])
		if err := state.ApplyOp(op); err != nil && !sameIssue(before, state.Issues[op.TargetID]) {
			t.Fatalf("%s %s rejected but changed state", op.Type, op.TargetID)
		}
		prefix := ordered[:i+1]
		assertLeaseFold(t, state, claim.Owners(prefix))
		assertKnownStatuses(t, state)
		assertOneCompensation(t, before, state.Issues[op.TargetID], op)
	}
	if !reflect.DeepEqual(replayLog(m.log), replayLog(m.log)) {
		t.Fatalf("replaying the log twice diverged")
	}
}

func (m *leaseMachine) pickIssue(t *rapid.T) string {
	if len(m.issues) == 0 {
		t.SkipNow()
	}
	return rapid.SampledFrom(m.issues).Draw(t, "issue")
}

func (m *leaseMachine) worker(t *rapid.T) string {
	return rapid.SampledFrom(m.workers).Draw(t, "worker")
}

func (m *leaseMachine) stamp(t *rapid.T, id string) int64 {
	span := int64(m.ttl)*60 + 2
	m.clock += rapid.Int64Range(-2, span).Draw(t, "delta")
	if id != "" && m.clock < m.createdAt[id] {
		m.clock = m.createdAt[id]
	}
	if m.clock < 1 {
		m.clock = 1
	}
	return m.clock
}

func (m *leaseMachine) heldToken(id string) string {
	token := ""
	for _, op := range m.log {
		if op.TargetID != id {
			continue
		}
		if op.Type == ops.OpClaim {
			token = op.Payload.ClaimToken
		}
		if op.Type == ops.OpTransition && op.Payload.To == ops.StatusOpen {
			token = ""
		}
	}
	return token
}

func transitionOp(id string, ts int64, worker, to, ifToken string) ops.Op {
	return ops.Op{
		Type: ops.OpTransition, TargetID: id, Timestamp: ts, WorkerID: worker,
		Payload: ops.Payload{To: to, IfClaimToken: ifToken},
	}
}

func replayLog(log []ops.Op) *State {
	ordered := append([]ops.Op(nil), log...)
	claim.SortForReplay(ordered)
	state := NewState()
	for _, op := range ordered {
		before := copyIssue(state.Issues[op.TargetID])
		if err := state.ApplyOp(op); err != nil && !sameIssue(before, state.Issues[op.TargetID]) {
			return state
		}
	}
	return state
}

func copyIssue(issue *Issue) *Issue {
	if issue == nil {
		return nil
	}
	copied := *issue
	return &copied
}

func assertLeaseFold(t *rapid.T, state *State, owners map[string]claim.Lease) {
	t.Helper()
	for id, issue := range state.Issues {
		if msg := leaseMismatch(issue, owners[id]); msg != "" {
			t.Fatalf("issue %s: %s", id, msg)
		}
	}
}

func leaseMismatch(issue *Issue, lease claim.Lease) string {
	if issue.ClaimedBy != lease.Holder {
		return fmt.Sprintf("holder materialized %q, owner %q (status %q vs %q)", issue.ClaimedBy, lease.Holder, issue.Status, lease.Status)
	}
	if issue.ClaimToken != lease.Token {
		return fmt.Sprintf("token %q != %q", issue.ClaimToken, lease.Token)
	}
	if issue.ClaimedAt != lease.Since {
		return fmt.Sprintf("since %d != %d", issue.ClaimedAt, lease.Since)
	}
	if issue.ClaimTTL != lease.TTLMinutes {
		return fmt.Sprintf("ttl %d != %d", issue.ClaimTTL, lease.TTLMinutes)
	}
	if issue.WorktreePath != lease.WorktreePath {
		return fmt.Sprintf("worktree %q != %q", issue.WorktreePath, lease.WorktreePath)
	}
	if activityOf(issue) != lease.LastActivity {
		return fmt.Sprintf("activity %d != %d", activityOf(issue), lease.LastActivity)
	}
	if lease.Status == "" && lease.Holder == "" && issue.Status == ops.StatusOpen && issue.ClaimedBy == "" {
		return ""
	}
	if issue.Status != lease.Status {
		return fmt.Sprintf("status %q != owner %q", issue.Status, lease.Status)
	}
	return ""
}

func activityOf(issue *Issue) int64 {
	return max(issue.ClaimedAt, issue.LastHeartbeat, issue.LastClaimingWorkerActivity)
}

func assertKnownStatuses(t *rapid.T, state *State) {
	t.Helper()
	for id, issue := range state.Issues {
		if !statusKnown(issue.Status) {
			t.Fatalf("issue %s status %q is not one of the seven known statuses", id, issue.Status)
		}
	}
}

func statusKnown(status string) bool {
	switch status {
	case ops.StatusOpen, ops.StatusClaimed, ops.StatusInProgress, ops.StatusDone, ops.StatusMerged, ops.StatusBlocked, ops.StatusCancelled:
		return true
	default:
		return false
	}
}

func assertOneCompensation(t *rapid.T, before, after *Issue, op ops.Op) {
	t.Helper()
	if op.Type != ops.OpTransition || op.Payload.IfClaimToken == "" || before == nil {
		return
	}
	if before.ClaimedBy == "" || before.ClaimToken == "" {
		return
	}
	if before.ClaimedBy == op.WorkerID && before.ClaimToken == op.Payload.IfClaimToken {
		return
	}
	if !sameIssue(before, after) {
		t.Fatalf("compensating transition changed %s held by %s", op.TargetID, before.ClaimedBy)
	}
}

func sameIssue(a, b *Issue) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return reflect.DeepEqual(*a, *b)
}
