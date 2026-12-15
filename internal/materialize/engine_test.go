package materialize

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scullxbones/armature/internal/attestation"
	"github.com/scullxbones/armature/internal/claim"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/portfake"

	"github.com/leanovate/gopter"
	"github.com/leanovate/gopter/gen"
	"github.com/leanovate/gopter/prop"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestApplyCreateOp(t *testing.T) {
	t.Parallel()
	state := NewState()
	op := ops.Op{
		Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{Title: "Fix auth", Parent: "story-01", NodeType: "task",
			Scope: []string{"src/auth/**"}, DefinitionOfDone: "Tests pass"},
	}
	require.NoError(t, state.ApplyOp(op))
	issue := state.Issues["task-01"]
	assert.Equal(t, "task-01", issue.ID)
	assert.Equal(t, "open", issue.Status)
	assert.Equal(t, "Fix auth", issue.Title)
	assert.Equal(t, "story-01", issue.Parent)
}

func TestApplyClaimOp(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{TTL: 60}}))
	issue := state.Issues["task-01"]
	assert.Equal(t, "claimed", issue.Status)
	assert.Equal(t, "w1", issue.ClaimedBy)
	assert.Equal(t, int64(200), issue.ClaimedAt)
}

func TestApplyClaimOp_SetsClaimToken(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{TTL: 60, ClaimToken: "token-a"}}))
	assert.Equal(t, "token-a", state.Issues["task-01"].ClaimToken)
}

func TestApplyTransition_IfClaimTokenMismatchIsNoOp_REQ_LNGHZN_S5_T9(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 200,
		WorkerID: "worker-a", Payload: ops.Payload{TTL: 60, ClaimToken: "token-a"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 200 + 60*60 + 1,
		WorkerID: "worker-b", Payload: ops.Payload{TTL: 60, ClaimToken: "token-b"}}))

	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "task-01", Timestamp: 200 + 60*60 + 2,
		WorkerID: "worker-a", Payload: ops.Payload{To: ops.StatusOpen, IfClaimToken: "token-a"}}))

	issue := state.Issues["task-01"]
	assert.Equal(t, "worker-b", issue.ClaimedBy, "worker-b's claim must survive a stale rollback for a different token")
	assert.Equal(t, "token-b", issue.ClaimToken)
	assert.Equal(t, ops.StatusClaimed, issue.Status, "the stale rollback must not have transitioned the issue back to open")
}

func TestApplyTransition_IfClaimTokenMismatchIsNoOp_ReverseOrder_REQ_LNGHZN_S5_T9(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 200,
		WorkerID: "worker-a", Payload: ops.Payload{TTL: 60, ClaimToken: "token-a"}}))

	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "task-01", Timestamp: 200 + 60*60 + 2,
		WorkerID: "worker-a", Payload: ops.Payload{To: ops.StatusOpen, IfClaimToken: "token-a"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 200 + 60*60 + 1,
		WorkerID: "worker-b", Payload: ops.Payload{TTL: 60, ClaimToken: "token-b"}}))

	issue := state.Issues["task-01"]
	assert.Equal(t, "worker-b", issue.ClaimedBy)
	assert.Equal(t, "token-b", issue.ClaimToken)
	assert.Equal(t, ops.StatusClaimed, issue.Status)
}

func TestApplyTransition_IfClaimTokenMatchAppliesAsBefore_REQ_LNGHZN_S5_T9(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 200,
		WorkerID: "worker-a", Payload: ops.Payload{TTL: 60, ClaimToken: "token-a"}}))

	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "task-01", Timestamp: 300,
		WorkerID: "worker-a", Payload: ops.Payload{To: ops.StatusOpen, IfClaimToken: "token-a"}}))

	issue := state.Issues["task-01"]
	assert.Equal(t, ops.StatusOpen, issue.Status)
	assert.Equal(t, "", issue.ClaimedBy)
	assert.Equal(t, "", issue.ClaimToken)
}

func TestApplyTransition_IfClaimTokenAgainstTerminalIssueIsNoOp_REQ_LNGHZN_S5_T9(t *testing.T) {
	t.Parallel()
	for _, terminal := range []string{ops.StatusDone, ops.StatusMerged, ops.StatusCancelled} {
		t.Run(terminal, func(t *testing.T) {
			t.Parallel()
			state := NewState()
			require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
				WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
			require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 200,
				WorkerID: "worker-a", Payload: ops.Payload{TTL: 60, ClaimToken: "token-a"}}))
			require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "task-01", Timestamp: 250,
				WorkerID: "worker-a", Payload: ops.Payload{To: terminal}}))
			require.Equal(t, terminal, state.Issues["task-01"].Status)

			require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "task-01", Timestamp: 300,
				WorkerID: "worker-a", Payload: ops.Payload{To: ops.StatusOpen, IfClaimToken: "token-a"}}))

			issue := state.Issues["task-01"]
			assert.Equal(t, terminal, issue.Status, "a conditional rollback must never reopen a terminal issue")
			assert.Equal(t, "worker-a", issue.ClaimedBy)
		})
	}
}

func TestApplyTransition_IfClaimTokenAgainstLiveNonTerminalTransitionIsNoOp_REQ_LNGHZN_S5_T9(t *testing.T) {
	t.Parallel()
	for _, liveStatus := range []string{ops.StatusInProgress, ops.StatusBlocked} {
		t.Run(liveStatus, func(t *testing.T) {
			t.Parallel()
			state := NewState()
			require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
				WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
			require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 200,
				WorkerID: "worker-a", Payload: ops.Payload{TTL: 60, ClaimToken: "token-a"}}))
			require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "task-01", Timestamp: 250,
				WorkerID: "worker-a", Payload: ops.Payload{To: liveStatus}}))
			require.Equal(t, liveStatus, state.Issues["task-01"].Status)
			require.Equal(t, "worker-a", state.Issues["task-01"].ClaimedBy)
			require.Equal(t, "token-a", state.Issues["task-01"].ClaimToken)

			require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "task-01", Timestamp: 300,
				WorkerID: "worker-a", Payload: ops.Payload{To: ops.StatusOpen, IfClaimToken: "token-a"}}))

			issue := state.Issues["task-01"]
			assert.Equal(t, liveStatus, issue.Status, "a conditional rollback must not revert a live non-terminal transition made by another command")
			assert.Equal(t, "worker-a", issue.ClaimedBy, "claimant must be untouched by the no-op rollback")
			assert.Equal(t, "token-a", issue.ClaimToken, "claim token must be untouched by the no-op rollback")
		})
	}
}

func TestApplyTransition_RestoreClaimTokenRestoresPriorToken_REQ_LNGHZN_S5_T9(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{TTL: 60, ClaimToken: "token-original"}}))
	state.Issues["task-01"].Status = ops.StatusInProgress

	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 300,
		WorkerID: "w1", Payload: ops.Payload{TTL: 60, ClaimToken: "token-retry"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "task-01", Timestamp: 400,
		WorkerID: "w1", Payload: ops.Payload{
			To: ops.StatusInProgress, IfClaimToken: "token-retry",
			RestoreClaim: true, RestoreClaimedBy: "w1", RestoreClaimedAt: 200, RestoreClaimToken: "token-original",
		}}))

	assert.Equal(t, "token-original", state.Issues["task-01"].ClaimToken)
}

func TestApplyTransition_RestoresWorktreePathFromPayload_REQ_LNGHZN_S5_T1(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{TTL: 60, WorktreePath: "/repo/.worktrees/task-01"}}))
	require.Equal(t, "/repo/.worktrees/task-01", state.Issues["task-01"].WorktreePath)

	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "task-01", Timestamp: 300,
		WorkerID: "w1", Payload: ops.Payload{To: ops.StatusInProgress, WorktreePath: "/legacy/path/task-01"}}))
	assert.Equal(t, "/legacy/path/task-01", state.Issues["task-01"].WorktreePath,
		"a transition carrying a WorktreePath must restore it")
	assert.Equal(t, "w1", state.Issues["task-01"].ClaimedBy, "the claim must remain with the same worker")
}

func TestApplyTransition_NoWorktreePathPreservesExisting_REQ_LNGHZN_S5_T1(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{TTL: 60, WorktreePath: "/repo/.worktrees/task-01"}}))

	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "task-01", Timestamp: 300,
		WorkerID: "w1", Payload: ops.Payload{To: ops.StatusDone}}))
	assert.Equal(t, "/repo/.worktrees/task-01", state.Issues["task-01"].WorktreePath,
		"a normal transition must not clear the existing WorktreePath")
}

func TestApplyTransition_ClearWorktreePathRestoresEmpty_REQ_LNGHZN_S5_T1(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{TTL: 60, WorktreePath: "/repo/.worktrees/task-01"}}))
	require.Equal(t, "/repo/.worktrees/task-01", state.Issues["task-01"].WorktreePath)

	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "task-01", Timestamp: 300,
		WorkerID: "w1", Payload: ops.Payload{To: ops.StatusInProgress, ClearWorktreePath: true}}))
	assert.Equal(t, "", state.Issues["task-01"].WorktreePath,
		"ClearWorktreePath must restore the WorktreePath to empty")
}

func TestApplyTransition_RestoresCompleteClaimSnapshot_REQ_LNGHZN_S5_T1(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{TTL: 60, WorktreePath: "/legacy/task-01"}}))
	issue := state.Issues["task-01"]
	issue.Status = ops.StatusInProgress
	issue.LastHeartbeat = 240
	issue.LastClaimingWorkerActivity = 250
	issue.ClaimTTL = 90
	before := *issue

	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "task-01", Timestamp: 300,
		WorkerID: "w1", Payload: ops.Payload{
			To:                                before.Status,
			WorktreePath:                      before.WorktreePath,
			RestoreClaim:                      true,
			RestoreClaimedBy:                  before.ClaimedBy,
			RestoreClaimedAt:                  before.ClaimedAt,
			RestoreClaimTTL:                   before.ClaimTTL,
			RestoreLastHeartbeat:              before.LastHeartbeat,
			RestoreLastClaimingWorkerActivity: before.LastClaimingWorkerActivity,
		}}))
	after := state.Issues["task-01"]
	assert.Equal(t, before.Status, after.Status)
	assert.Equal(t, before.ClaimedBy, after.ClaimedBy)
	assert.Equal(t, before.ClaimedAt, after.ClaimedAt)
	assert.Equal(t, before.ClaimTTL, after.ClaimTTL)
	// Lease clocks are the claim fold's single LastActivity, the max of the restored clocks.
	assert.Equal(t, int64(250), after.LastHeartbeat)
	assert.Equal(t, int64(250), after.LastClaimingWorkerActivity)
	assert.Equal(t, before.WorktreePath, after.WorktreePath)
}

func TestApplyClaimOp_DoesNotOverrideActiveClaimFromDifferentWorker(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 200,
		WorkerID: "worker-a", Payload: ops.Payload{TTL: 60}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 210,
		WorkerID: "worker-b", Payload: ops.Payload{TTL: 60}}))
	issue := state.Issues["task-01"]
	assert.Equal(t, "claimed", issue.Status)
	assert.Equal(t, "worker-a", issue.ClaimedBy)
	assert.Equal(t, int64(200), issue.ClaimedAt)
}

func TestApplyHeartbeatOp_NonClaimantHeartbeatDoesNotBumpLastHeartbeat(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 200,
		WorkerID: "claimant", Payload: ops.Payload{TTL: 60}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpHeartbeat, TargetID: "task-01", Timestamp: 900,
		WorkerID: "other-worker"}))
	issue := state.Issues["task-01"]
	assert.Equal(t, int64(200), issue.LastHeartbeat, "non-claimant heartbeat must not bump LastHeartbeat beyond the claim's own timestamp")
	assert.Equal(t, int64(200), issue.LastClaimingWorkerActivity,
		"non-claimant heartbeat must not bump LastClaimingWorkerActivity beyond the claim's own timestamp")
}

func TestApplyHeartbeatOp_ClaimantHeartbeatBumpsLastHeartbeat(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 200,
		WorkerID: "claimant", Payload: ops.Payload{TTL: 60}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpHeartbeat, TargetID: "task-01", Timestamp: 900,
		WorkerID: "claimant"}))
	issue := state.Issues["task-01"]
	assert.Equal(t, int64(900), issue.LastHeartbeat)
	assert.Equal(t, int64(900), issue.LastClaimingWorkerActivity)
}

func TestApplyTransitionOp_ClaimantTransitionBumpsLastClaimingWorkerActivity(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 200,
		WorkerID: "claimant", Payload: ops.Payload{TTL: 60}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "task-01", Timestamp: 900,
		WorkerID: "claimant", Payload: ops.Payload{To: ops.StatusOpen}}))
	issue := state.Issues["task-01"]
	assert.Equal(t, int64(900), issue.LastClaimingWorkerActivity,
		"claimant's own transition (even to open, which clears ClaimedBy) must bump LastClaimingWorkerActivity")
}

func TestApplyTransitionOp_NonClaimantTransitionDoesNotBumpLastClaimingWorkerActivity(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 200,
		WorkerID: "claimant", Payload: ops.Payload{TTL: 60}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "task-01", Timestamp: 900,
		WorkerID: "other-worker", Payload: ops.Payload{To: ops.StatusInProgress}}))
	issue := state.Issues["task-01"]
	assert.Equal(t, int64(200), issue.LastClaimingWorkerActivity,
		"non-claimant transition must not bump LastClaimingWorkerActivity")
}

// historicalInProgressPrefix is the first eight records of
// ops/936c1188-4116-403f-a5ca-5ed7d9c6bf2b.log at b20fa979.
// Line 8 records {"to":"in_progress"} for E2-001.
const historicalInProgressPrefix = `["create","E2-001",1773604016,"936c1188-4116-403f-a5ca-5ed7d9c6bf2b",{"title":"Implement multi-branch mode","type":"story"}]
["create","E2-002",1773604016,"936c1188-4116-403f-a5ca-5ed7d9c6bf2b",{"title":"Branch isolation","type":"story"}]
["create","E2-003",1773604016,"936c1188-4116-403f-a5ca-5ed7d9c6bf2b",{"title":"Cross-branch merge","type":"story"}]
["create","E2-004",1773604016,"936c1188-4116-403f-a5ca-5ed7d9c6bf2b",{"title":"PR-based workflow","type":"story"}]
["link","E2-002",1773604028,"936c1188-4116-403f-a5ca-5ed7d9c6bf2b",{"dep":"E2-001","rel":"blocked_by"}]
["link","E2-003",1773604028,"936c1188-4116-403f-a5ca-5ed7d9c6bf2b",{"dep":"E2-001","rel":"blocked_by"}]
["link","E2-004",1773604028,"936c1188-4116-403f-a5ca-5ed7d9c6bf2b",{"dep":"E2-001","rel":"blocked_by"}]
["transition","E2-001",1773604104,"936c1188-4116-403f-a5ca-5ed7d9c6bf2b",{"to":"in_progress"}]
`

func TestReplayHistoricalInProgressSpelling_REQ_STATUSMACHINE(t *testing.T) {
	t.Parallel()
	var log []ops.Op
	for line := range strings.SplitSeq(strings.TrimSpace(historicalInProgressPrefix), "\n") {
		op, err := ops.ParseLine([]byte(line))
		require.NoError(t, err)
		log = append(log, op)
	}
	state := NewState()
	require.NoError(t, ApplyOpsSorted(state, log))
	require.Equal(t, ops.StatusInProgress, state.Issues["E2-001"].Status)
	require.Equal(t, ops.StatusInProgress, claim.Owner(log, "E2-001").Status)
}

func TestApplyTransition_RecordsPRAndKeepsIt_REQ_STATUSMACHINE(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{To: ops.StatusInProgress, PR: "9"}}))
	assert.Equal(t, "9", state.Issues["task-01"].PR)
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "task-01", Timestamp: 300,
		WorkerID: "w1", Payload: ops.Payload{To: ops.StatusDone}}))
	assert.Equal(t, "9", state.Issues["task-01"].PR)
}

func TestApplyTransition_UnknownStatusDoesNotLand_REQ_STATUSMACHINE(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{TTL: 60, ClaimToken: "tok-1"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "task-01", Timestamp: 250,
		WorkerID: "w1", Payload: ops.Payload{To: ops.StatusInProgress}}))
	before := *state.Issues["task-01"]

	err := state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "task-01", Timestamp: 260,
		WorkerID: "w1", Payload: ops.Payload{To: ""}})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown status")
	assert.Equal(t, before, *state.Issues["task-01"])

	err = state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "task-01", Timestamp: 261,
		WorkerID: "w2", Payload: ops.Payload{To: "bogus"}})
	require.Error(t, err)
	assert.Equal(t, before, *state.Issues["task-01"])

	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 262,
		WorkerID: "w2", Payload: ops.Payload{TTL: 60, ClaimToken: "tok-2"}}))
	issue := state.Issues["task-01"]
	assert.Equal(t, ops.StatusInProgress, issue.Status)
	assert.Equal(t, "w1", issue.ClaimedBy)
	assert.Equal(t, "tok-1", issue.ClaimToken)
}

func TestApplyUnknownOpType_ReturnsError(t *testing.T) {
	t.Parallel()
	state := NewState()
	err := state.ApplyOp(ops.Op{
		Type:      "worker-runtime-decision",
		TargetID:  "task-01",
		Timestamp: 100,
		WorkerID:  "worker-a",
		Payload:   ops.Payload{Msg: "runtime decision"},
	})
	require.Error(t, err, "unknown op type must return an error")
	assert.Contains(t, err.Error(), "unknown op type")
}

func TestRegisteredOpTypes_ReturnsAllSupportedTypes(t *testing.T) {
	t.Parallel()
	registered := RegisteredOpTypes()

	require.NotEmpty(t, registered)
	for _, opType := range registered {
		assert.NotEmpty(t, opType, "registered op type must not be empty")
	}

	expectedTypes := []string{
		ops.OpCreate, ops.OpClaim, ops.OpHeartbeat, ops.OpTransition,
		ops.OpNote, ops.OpNoteDelete, ops.OpLink, ops.OpUnlink,
		ops.OpDecision, ops.OpAssign, ops.OpExternalRef, ops.OpAmend, ops.OpSourceLink,
		ops.OpSourceFingerprint, ops.OpCitationAccepted, ops.OpDAGTransition,
		ops.OpScopeRename, ops.OpScopeDelete, ops.OpReparent, ops.OpAssessmentAttested,
		ops.OpGateEvidence, ops.OpPromotionCheck, ops.OpPromotionStop, ops.OpLogQuarantine,
	}

	for _, expected := range expectedTypes {
		assert.Contains(t, registered, expected, "op type %q must be in RegisteredOpTypes", expected)
	}
}

func TestRegisteredOpTypes_ManagedExecutionOpsNotRegistered(t *testing.T) {
	t.Parallel()
	registered := RegisteredOpTypes()
	registeredSet := make(map[string]bool, len(registered))
	for _, opType := range registered {
		registeredSet[opType] = true
	}

	managedOps := []string{
		"orchestrate-start",
		"orchestrate-dispatch",
		"orchestrate-dispatch-complete",
		"orchestrate-verify-fail",
		"orchestrate-retry",
		"orchestrate-escalate",
		"orchestrate-complete",
		"orchestrate-check-result",
		"worker-runtime-decision",
	}
	for _, opType := range managedOps {
		assert.False(t, registeredSet[opType], "managed-execution op type %q must NOT be in RegisteredOpTypes", opType)
	}

	standardOps := []string{
		ops.OpCreate, ops.OpClaim, ops.OpHeartbeat, ops.OpTransition,
		ops.OpNote, ops.OpNoteDelete, ops.OpLink, ops.OpUnlink,
		ops.OpDecision, ops.OpAssign, ops.OpExternalRef, ops.OpAmend, ops.OpSourceLink,
		ops.OpSourceFingerprint, ops.OpCitationAccepted, ops.OpDAGTransition,
		ops.OpScopeRename, ops.OpScopeDelete, ops.OpReparent,
		ops.OpGateEvidence, ops.OpPromotionCheck, ops.OpPromotionStop, ops.OpLogQuarantine,
	}
	for _, opType := range standardOps {
		assert.True(t, registeredSet[opType], "standard op type %q must be in RegisteredOpTypes", opType)
	}
}

func TestMissingTarget_REQ_MATENC_S1_T5(t *testing.T) {
	t.Parallel()

	t.Run("handler table encodes Error or Ignore", func(t *testing.T) {
		t.Parallel()
		wantError := map[string]struct{}{
			ops.OpClaim: {}, ops.OpTransition: {}, ops.OpLink: {}, ops.OpUnlink: {},
			ops.OpAssessmentAttested: {},
		}
		wantIgnore := map[string]struct{}{
			ops.OpHeartbeat: {}, ops.OpNote: {}, ops.OpNoteDelete: {}, ops.OpDecision: {},
			ops.OpAssign: {}, ops.OpExternalRef: {}, ops.OpAmend: {}, ops.OpSourceLink: {}, ops.OpCitationAccepted: {},
			ops.OpDAGTransition: {}, ops.OpScopeRename: {}, ops.OpScopeDelete: {}, ops.OpReparent: {},
			ops.OpPromotionCheck: {},
		}
		wantUnspecified := map[string]struct{}{
			ops.OpCreate: {}, ops.OpSourceFingerprint: {}, ops.OpGateEvidence: {},
			ops.OpPromotionStop: {}, ops.OpLogQuarantine: {},
		}
		require.Equal(t, len(opHandlers()), len(wantError)+len(wantIgnore)+len(wantUnspecified))
		for opType, handler := range opHandlers() {
			switch {
			case mapHas(wantError, opType):
				assert.Equal(t, onMissingError, handler.missingTarget, opType)
			case mapHas(wantIgnore, opType):
				assert.Equal(t, onMissingIgnore, handler.missingTarget, opType)
			case mapHas(wantUnspecified, opType):
				assert.Empty(t, handler.missingTarget, opType)
			default:
				t.Errorf("unclassified op type %q in handler table", opType)
			}
		}
	})

	t.Run("assign missing-target stays success", func(t *testing.T) {
		t.Parallel()
		assert.Equal(t, onMissingIgnore, opHandlers()[ops.OpAssign].missingTarget)
		err := NewState().ApplyOp(ops.Op{
			Type: ops.OpAssign, TargetID: "unknown-01", Timestamp: 200, WorkerID: "w1",
			Payload: ops.Payload{AssignedTo: "worker-x"},
		})
		assert.NoError(t, err)
	})

	t.Run("pipeline does not parse claim-not-found strings", func(t *testing.T) {
		t.Parallel()
		id, ok := missingTargetReplayID(fmt.Errorf("claim: issue task-01 not found"))
		assert.False(t, ok, "exclude-worker must not classify claim-not-found by string prefix")
		assert.Empty(t, id)

		typed := NewState().ApplyOp(ops.Op{
			Type: ops.OpClaim, TargetID: "task-01", Timestamp: 200, WorkerID: "w1",
			Payload: ops.Payload{TTL: 60},
		})
		require.Error(t, typed)
		gotID, gotOK := missingTargetReplayID(typed)
		assert.True(t, gotOK)
		assert.Equal(t, "task-01", gotID)
		assert.Contains(t, typed.Error(), "claim: issue task-01 not found")
	})

	t.Run("exclude-worker swallows typed missing-target for excluded creates", func(t *testing.T) {
		t.Parallel()
		allOps := []ops.Op{
			{Type: ops.OpCreate, TargetID: "task-02", Timestamp: 100, WorkerID: "worker-b",
				Payload: ops.Payload{Title: "Task two", NodeType: "task"}},
			{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 200, WorkerID: "worker-b",
				Payload: ops.Payload{TTL: 60}},
			{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 300, WorkerID: "worker-a",
				Payload: ops.Payload{Title: "Task one", NodeType: "task"}},
		}
		state, result, err := materializeExcludeWorker(allOps, "worker-a")
		require.NoError(t, err)
		assert.Equal(t, 1, result.IssueCount)
		assert.Equal(t, 2, result.OpsProcessed)
		_, hasTaskTwo := state.Issues["task-02"]
		assert.True(t, hasTaskTwo)
		_, hasTaskOne := state.Issues["task-01"]
		assert.False(t, hasTaskOne)
	})
}

func mapHas(m map[string]struct{}, key string) bool {
	_, ok := m[key]
	return ok
}

func TestGenerateSchema_DocumentsEveryRegisteredOpType(t *testing.T) {
	t.Parallel()

	schema := ops.GenerateSchema()
	documented := make(map[string]bool)
	for line := range strings.SplitSeq(schema, "\n") {
		if !strings.HasPrefix(line, "#   ") {
			continue
		}
		opType, _, found := strings.Cut(strings.TrimPrefix(line, "#   "), ":")
		if found {
			documented[opType] = true
		}
	}

	for _, opType := range RegisteredOpTypes() {
		assert.True(t, documented[opType], "schema payload docs must include registered op type %q", opType)
	}
}

func TestApplyTransitionOp(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{TTL: 60}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "task-01", Timestamp: 300,
		WorkerID: "w1", Payload: ops.Payload{To: "done", Outcome: "Fixed it"}}))
	issue := state.Issues["task-01"]
	assert.Equal(t, "done", issue.Status)
	assert.Equal(t, "Fixed it", issue.Outcome)
}

func TestApplyTransitionOp_RecordsDeliverySnapshot_REQ_LNGHZN_S11_T1(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "task-01", Timestamp: 300,
		WorkerID: "w1", Payload: ops.Payload{
			To: "done", Branch: "task/task-01", Base: "aaa", Tip: "bbb", IntegrationBranch: "main",
		}}))
	issue := state.Issues["task-01"]
	assert.Equal(t, "task/task-01", issue.Branch)
	assert.Equal(t, "aaa", issue.Base)
	assert.Equal(t, "bbb", issue.Tip)
	assert.Equal(t, "main", issue.IntegrationBranch)
}

func TestApplyTransitionOp_RecordsMergedMatch_REQ_LNGHZN_S11_T2(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "task-01", Timestamp: 300,
		WorkerID: "w1", Payload: ops.Payload{
			To: ops.StatusMerged, TargetSHA: "tgt", CombinedPatchID: "pid", MatchedCommit: "cmt",
		}}))
	issue := state.Issues["task-01"]
	assert.Equal(t, "tgt", issue.TargetSHA)
	assert.Equal(t, "pid", issue.CombinedPatchID)
	assert.Equal(t, "cmt", issue.MatchedCommit)
}

func TestApplyNoteOp(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpNote, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{Msg: "Found edge case"}}))
	assert.Len(t, state.Issues["task-01"].Notes, 1)
	assert.Equal(t, "Found edge case", state.Issues["task-01"].Notes[0].Msg)
}

func TestApplyNoteOp_AutoGeneratedIDCollisionGetsDisambiguatedSuffix(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpNote, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{Msg: "first"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpNote, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{Msg: "second"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpNote, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{Msg: "third"}}))

	notes := state.Issues["task-01"].Notes
	require.Len(t, notes, 3)
	ids := map[string]bool{}
	for _, n := range notes {
		assert.False(t, ids[n.ID], "note IDs must be unique, got duplicate %q", n.ID)
		ids[n.ID] = true
	}
	assert.Equal(t, "note-200-w1", notes[0].ID)
	assert.Equal(t, "note-200-w1-2", notes[1].ID)
	assert.Equal(t, "note-200-w1-3", notes[2].ID)
}

func TestApplyNoteDeleteOp_TombstonesExistingNote(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpNote, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{Msg: "Found edge case", NoteID: "note-1"}}))

	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpNoteDelete, TargetID: "task-01", Timestamp: 300,
		WorkerID: "w1", Payload: ops.Payload{NoteID: "note-1"}}))

	require.Len(t, state.Issues["task-01"].Notes, 1)
	assert.Equal(t, "note-1", state.Issues["task-01"].Notes[0].ID)
	assert.True(t, state.Issues["task-01"].Notes[0].Deleted)
}

func TestNoteDeleteAtSameTimestampAsAdd_TombstonesViaSort(t *testing.T) {
	t.Parallel()
	allOps := []ops.Op{
		{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100, WorkerID: "w1",
			Payload: ops.Payload{Title: "T", NodeType: "task"}},
		{Type: ops.OpNoteDelete, TargetID: "task-01", Timestamp: 200, WorkerID: "w2",
			Payload: ops.Payload{NoteID: "note-1"}},
		{Type: ops.OpNote, TargetID: "task-01", Timestamp: 200, WorkerID: "w1",
			Payload: ops.Payload{Msg: "Found edge case", NoteID: "note-1"}},
	}
	sortOpsByTimestamp(allOps)

	state := NewState()
	for _, op := range allOps {
		require.NoError(t, state.ApplyOp(op))
	}

	require.Len(t, state.Issues["task-01"].Notes, 1)
	assert.True(t, state.Issues["task-01"].Notes[0].Deleted, "tombstone from w2 must survive same-tick sort")
}

func TestReplayOpsTolerant_CountsSkippedApplyErrors(t *testing.T) {
	t.Parallel()
	allOps := []ops.Op{
		{Type: ops.OpLink, TargetID: "task-01", Timestamp: 50, WorkerID: "w1",
			Payload: ops.Payload{Dep: "other", Rel: "blocked_by"}},
		{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100, WorkerID: "w1",
			Payload: ops.Payload{Title: "T", NodeType: "task"}},
	}
	state, skipped, firstErr := ReplayOpsTolerant(allOps)
	require.NotNil(t, state)
	assert.Equal(t, 1, skipped)
	require.Error(t, firstErr)
	assert.Contains(t, firstErr.Error(), "source issue")
	require.Contains(t, state.Issues, "task-01")
}

func TestApplyLinkOp(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "A", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-02", Timestamp: 101,
		WorkerID: "w1", Payload: ops.Payload{Title: "B", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpLink, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{Dep: "task-02", Rel: "blocked_by"}}))
	assert.Contains(t, state.Issues["task-01"].BlockedBy, "task-02")
	assert.Contains(t, state.Issues["task-02"].Blocks, "task-01")
}

func TestApplyLinkOp_LegacyNonBlockedByRelIsNoOp(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "A", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-02", Timestamp: 101,
		WorkerID: "w1", Payload: ops.Payload{Title: "B", NodeType: "task"}}))

	for _, rel := range []string{"blocks", "depends-on", "relates-to"} {
		err := state.ApplyOp(ops.Op{Type: ops.OpLink, TargetID: "task-01", Timestamp: 200,
			WorkerID: "w1", Payload: ops.Payload{Dep: "task-02", Rel: rel}})
		require.NoError(t, err, "legacy rel=%q must replay as a no-op", rel)
		assert.NotContains(t, state.Issues["task-01"].BlockedBy, "task-02")
		assert.NotContains(t, state.Issues["task-02"].Blocks, "task-01")
		assert.Equal(t, int64(200), state.Issues["task-01"].Updated, "no-op must retain historical Updated semantics")
	}
}

func TestApplyDecisionOp_LastWriteWins(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpDecision, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{Topic: "db", Choice: "postgres", Rationale: "mature"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpDecision, TargetID: "task-01", Timestamp: 300,
		WorkerID: "w2", Payload: ops.Payload{Topic: "db", Choice: "sqlite", Rationale: "simpler"}}))
	decisions := state.Issues["task-01"].Decisions
	var latest Decision
	for _, d := range decisions {
		if d.Topic == "db" && d.Timestamp > latest.Timestamp {
			latest = d
		}
	}
	assert.Equal(t, "sqlite", latest.Choice)
}

func TestMaterializePipeline(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	opsDir := filepath.Join(dir, "ops")
	stateDir := filepath.Join(dir, "state")
	issuesDir := filepath.Join(stateDir, "issues")
	require.NoError(t, os.MkdirAll(opsDir, 0755))
	require.NoError(t, os.MkdirAll(issuesDir, 0755))

	logPath := filepath.Join(opsDir, "worker-a1.log")
	require.NoError(t, ops.AppendOp(portfake.IO(), logPath, ops.Op{Type: ops.OpCreate, TargetID: "epic-01", Timestamp: 100,
		WorkerID: "worker-a1", Payload: ops.Payload{Title: "Epic", NodeType: "epic"}}))
	require.NoError(t, ops.AppendOp(portfake.IO(), logPath, ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 101,
		WorkerID: "worker-a1", Payload: ops.Payload{Title: "Task", NodeType: "task", Parent: "epic-01"}}))
	require.NoError(t, ops.AppendOp(portfake.IO(), logPath, ops.Op{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 200,
		WorkerID: "worker-a1", Payload: ops.Payload{TTL: 60}}))

	allOps, err := ops.ReadLog(portfake.IO(), logPath)
	require.NoError(t, err)
	_, result, err := materializeAndReturn(filepath.Join(dir, "state"), allOps, nil)
	require.NoError(t, err)
	assert.Equal(t, 2, result.IssueCount)

	assert.FileExists(t, filepath.Join(stateDir, "index.json"))
	assert.FileExists(t, filepath.Join(issuesDir, "task-01.json"))
	assert.FileExists(t, filepath.Join(stateDir, "checkpoint.json"))
}

func TestPropRandomOpsNeverCrash(t *testing.T) {
	t.Parallel()
	params := gopter.DefaultTestParameters()
	params.MinSuccessfulTests = 500

	properties := gopter.NewProperties(params)

	opTypeGen := gen.OneConstOf(ops.OpCreate, ops.OpClaim, ops.OpHeartbeat,
		ops.OpTransition, ops.OpNote, ops.OpLink, ops.OpDecision)

	properties.Property("random op sequences never panic", prop.ForAll(
		func(opType string, targetID string, ts int64) bool {
			if targetID == "" {
				return true
			}
			state := NewState()

			applyIgnoringError(state, ops.Op{Type: ops.OpCreate, TargetID: targetID, Timestamp: ts,
				WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}})

			applyIgnoringError(state, ops.Op{Type: opType, TargetID: targetID, Timestamp: ts + 1,
				WorkerID: "w1", Payload: ops.Payload{TTL: 60, To: "done", Msg: "test",
					Dep: "other", Rel: "blocked_by", Topic: "t", Choice: "c"}})

			return true
		},
		opTypeGen,
		gen.AlphaString(),
		gen.Int64Range(0, 1<<50),
	))

	properties.TestingRun(t)
}

func TestPropCreateIdempotent(t *testing.T) {
	t.Parallel()
	params := gopter.DefaultTestParameters()
	params.MinSuccessfulTests = 100

	properties := gopter.NewProperties(params)

	properties.Property("duplicate creates are idempotent", prop.ForAll(
		func(id string) bool {
			if id == "" {
				return true
			}
			state := NewState()
			op := ops.Op{Type: ops.OpCreate, TargetID: id, Timestamp: 100,
				WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}

			applyIgnoringError(state, op)
			applyIgnoringError(state, op)

			return len(state.Issues) == 1 && state.Issues[id].Title == "T"
		},
		gen.AlphaString(),
	))

	properties.TestingRun(t)
}

func TestApplyCreateOp_DraftConfidence_Propagated(t *testing.T) {
	t.Parallel()
	state := NewState()
	op := ops.Op{
		Type: ops.OpCreate, TargetID: "task-draft", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{Title: "Draft task", NodeType: "task", Confidence: "draft"},
	}
	require.NoError(t, state.ApplyOp(op))
	assert.Equal(t, "draft", state.Issues["task-draft"].Provenance.Confidence)
}

func TestApplyCreateOp_NoConfidence_DefaultsToVerified(t *testing.T) {
	t.Parallel()
	state := NewState()
	op := ops.Op{
		Type: ops.OpCreate, TargetID: "task-legacy", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{Title: "Legacy task", NodeType: "task"},
	}
	require.NoError(t, state.ApplyOp(op))
	assert.Equal(t, "verified", state.Issues["task-legacy"].Provenance.Confidence)
}

func TestApplyCreateOp_VerifiedConfidence_Propagated(t *testing.T) {
	t.Parallel()
	state := NewState()
	op := ops.Op{
		Type: ops.OpCreate, TargetID: "task-verified", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{Title: "Verified task", NodeType: "task", Confidence: "verified"},
	}
	require.NoError(t, state.ApplyOp(op))
	assert.Equal(t, "verified", state.Issues["task-verified"].Provenance.Confidence)
}

func TestApplyDagTransitionOp_PromotesDraftSubtreeToVerified(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "epic-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "Epic", NodeType: "epic", Confidence: "draft"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "story-01", Timestamp: 101,
		WorkerID: "w1", Payload: ops.Payload{Title: "Story", NodeType: "story", Parent: "epic-01", Confidence: "draft"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 102,
		WorkerID: "w1", Payload: ops.Payload{Title: "Task under story", NodeType: "task", Parent: "story-01", Confidence: "draft"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-outside", Timestamp: 103,
		WorkerID: "w1", Payload: ops.Payload{Title: "Outside task", NodeType: "task", Confidence: "draft"}}))

	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpDAGTransition, TargetID: "epic-01", Timestamp: 200, WorkerID: "w1",
		Payload: ops.Payload{IssueID: "epic-01"},
	}))

	assert.Equal(t, "verified", state.Issues["epic-01"].Provenance.Confidence)
	assert.Equal(t, "verified", state.Issues["story-01"].Provenance.Confidence)
	assert.Equal(t, "verified", state.Issues["task-01"].Provenance.Confidence)
	assert.Equal(t, "draft", state.Issues["task-outside"].Provenance.Confidence)
}

func TestApplyDagTransitionOp_CustomTargetConfidence(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task", Confidence: "draft"}}))

	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpDAGTransition, TargetID: "task-01", Timestamp: 200, WorkerID: "w1",
		Payload: ops.Payload{IssueID: "task-01", To: "verified"},
	}))

	assert.Equal(t, "verified", state.Issues["task-01"].Provenance.Confidence)
}

func TestApplyDagTransitionOp_NodesOutsideSubtreeUnaffected(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "epic-A", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "Epic A", NodeType: "epic", Confidence: "draft"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "epic-B", Timestamp: 101,
		WorkerID: "w1", Payload: ops.Payload{Title: "Epic B", NodeType: "epic", Confidence: "draft"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-A1", Timestamp: 102,
		WorkerID: "w1", Payload: ops.Payload{Title: "Task A1", NodeType: "task", Parent: "epic-A", Confidence: "draft"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-B1", Timestamp: 103,
		WorkerID: "w1", Payload: ops.Payload{Title: "Task B1", NodeType: "task", Parent: "epic-B", Confidence: "draft"}}))

	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpDAGTransition, TargetID: "epic-A", Timestamp: 200, WorkerID: "w1",
		Payload: ops.Payload{IssueID: "epic-A"},
	}))

	assert.Equal(t, "verified", state.Issues["epic-A"].Provenance.Confidence)
	assert.Equal(t, "verified", state.Issues["task-A1"].Provenance.Confidence)
	assert.Equal(t, "draft", state.Issues["epic-B"].Provenance.Confidence)
	assert.Equal(t, "draft", state.Issues["task-B1"].Provenance.Confidence)
}

func TestApplyDagTransitionOp_BackwardCompatExistingConfirmedBehavior(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
	assert.False(t, state.Issues["task-01"].Provenance.DAGConfirmed)

	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpDAGTransition, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{Confirmed: true}}))
	assert.True(t, state.Issues["task-01"].Provenance.DAGConfirmed)
}

func TestApplySourceLinkOp(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpSourceLink, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{SourceID: "entry-42", SourceURL: "https://example.com/doc", Title: "Ref Doc"}}))
	issue := state.Issues["task-01"]
	require.Len(t, issue.SourceLinks, 1)
	assert.Equal(t, "entry-42", issue.SourceLinks[0].SourceEntryID)
	assert.Equal(t, "https://example.com/doc", issue.SourceLinks[0].SourceURL)
	assert.Equal(t, "Ref Doc", issue.SourceLinks[0].Title)
}

func TestApplyDAGTransitionOp(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
	assert.False(t, state.Issues["task-01"].Provenance.DAGConfirmed)
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpDAGTransition, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{Confirmed: true}}))
	assert.True(t, state.Issues["task-01"].Provenance.DAGConfirmed)
}

func TestApplyAssignOp(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpAssign, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{AssignedTo: "worker-x"}}))
	assert.Equal(t, "worker-x", state.Issues["task-01"].AssignedWorker)
}

func TestApplyUnassignOp(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpAssign, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{AssignedTo: "worker-x"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpAssign, TargetID: "task-01", Timestamp: 300,
		WorkerID: "w1", Payload: ops.Payload{AssignedTo: ""}}))
	assert.Equal(t, "", state.Issues["task-01"].AssignedWorker)
}

func TestApplyAssignOp_ToleratesUnknownIssue(t *testing.T) {
	t.Parallel()
	state := NewState()
	err := state.ApplyOp(ops.Op{Type: ops.OpAssign, TargetID: "unknown-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{AssignedTo: "worker-x"}})
	assert.NoError(t, err)
}

func TestBuildIndex_IncludesAssignedWorker(t *testing.T) {
	t.Parallel()
	s := NewState()
	s.Issues["T-001"] = &Issue{
		ID: "T-001", Type: "task", Status: "open", Title: "task",
		AssignedWorker: "worker-x",
		Children:       []string{}, BlockedBy: []string{}, Blocks: []string{},
	}
	index := s.BuildIndex()
	entry := index["T-001"]
	assert.Equal(t, "worker-x", entry.AssignedWorker)
}

func TestBuildIndex_IncludesBranchAndPR(t *testing.T) {
	t.Parallel()
	s := NewState()
	s.Issues["T-001"] = &Issue{
		ID: "T-001", Type: "task", Status: "done",
		Title: "some task", Branch: "feature/my-work", PR: "42",
		Children: []string{}, BlockedBy: []string{}, Blocks: []string{},
	}

	index := s.BuildIndex()
	entry, ok := index["T-001"]
	require.True(t, ok)
	assert.Equal(t, "feature/my-work", entry.Branch)
	assert.Equal(t, "42", entry.PR)
}

func TestMaterializeAndReturn_BasicPipeline(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	opsDir := filepath.Join(dir, "ops")
	stateDir := filepath.Join(dir, "state")
	issuesDir := filepath.Join(stateDir, "issues")
	require.NoError(t, os.MkdirAll(opsDir, 0755))
	require.NoError(t, os.MkdirAll(issuesDir, 0755))

	logPath := filepath.Join(opsDir, "worker-b1.log")
	require.NoError(t, ops.AppendOp(portfake.IO(), logPath, ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "worker-b1", Payload: ops.Payload{Title: "My Task", NodeType: "task"}}))

	allOps, err := ops.ReadLog(portfake.IO(), logPath)
	require.NoError(t, err)
	state, result, err := materializeAndReturn(filepath.Join(dir, "state"), allOps, nil)
	require.NoError(t, err)
	assert.Equal(t, 1, result.IssueCount)
	require.NotNil(t, state)
	assert.Contains(t, state.Issues, "task-01")
	assert.Equal(t, "My Task", state.Issues["task-01"].Title)
}

func TestMaterializeAndReturn_EmptyDir(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	state, result, err := materializeAndReturn(filepath.Join(dir, "state"), []ops.Op{}, nil)
	require.NoError(t, err)
	assert.NotNil(t, state)
	assert.Equal(t, 0, result.IssueCount)
	assert.Equal(t, 0, result.OpsProcessed)
}

func TestAppendUnique_AddsNew(t *testing.T) {
	t.Parallel()
	slice := []string{"a", "b"}
	result := appendUnique(slice, "c")
	assert.Equal(t, []string{"a", "b", "c"}, result)
}

func TestAppendUnique_SkipsDuplicate(t *testing.T) {
	t.Parallel()
	slice := []string{"a", "b", "c"}
	result := appendUnique(slice, "b")
	assert.Equal(t, []string{"a", "b", "c"}, result)
	assert.Len(t, result, 3, "duplicate should not be added")
}

func TestRunRollup_PromotesStoryWhenAllChildrenMerged(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "story-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "Story", NodeType: "story"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 101,
		WorkerID: "w1", Payload: ops.Payload{Title: "Task", NodeType: "task", Parent: "story-01"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{TTL: 60}}))

	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "task-01", Timestamp: 300,
		WorkerID: "w1", Payload: ops.Payload{To: "done", Outcome: "done"}}))
	state.Issues["task-01"].Status = ops.StatusMerged

	state.RunRollup()
	assert.Equal(t, "merged", state.Issues["story-01"].Status)
}

func TestRunRollup_DoesNotPromoteWithUnmergedChild(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "story-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "Story", NodeType: "story"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 101,
		WorkerID: "w1", Payload: ops.Payload{Title: "Task A", NodeType: "task", Parent: "story-01"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-02", Timestamp: 102,
		WorkerID: "w1", Payload: ops.Payload{Title: "Task B", NodeType: "task", Parent: "story-01"}}))

	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{TTL: 60}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "task-01", Timestamp: 300,
		WorkerID: "w1", Payload: ops.Payload{To: "done"}}))
	state.Issues["task-01"].Status = ops.StatusMerged

	state.RunRollup()
	assert.NotEqual(t, "merged", state.Issues["story-01"].Status, "story should not be merged with open task-02")
}

func TestRunRollup_CascadesToEpic(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "epic-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "Epic", NodeType: "epic"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "story-01", Timestamp: 101,
		WorkerID: "w1", Payload: ops.Payload{Title: "Story", NodeType: "story", Parent: "epic-01"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 102,
		WorkerID: "w1", Payload: ops.Payload{Title: "Task", NodeType: "task", Parent: "story-01"}}))

	state.Issues["task-01"].Status = ops.StatusMerged

	state.RunRollup()
	assert.Equal(t, "merged", state.Issues["story-01"].Status, "story should cascade-merge when all tasks merged")
	assert.Equal(t, "merged", state.Issues["epic-01"].Status, "epic should cascade-merge when all stories merged")
}

func TestRunRollup_PromotesStoryWithCancelledChild_REQ_TOPTIER_B1(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "story-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "Story", NodeType: "story"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 101,
		WorkerID: "w1", Payload: ops.Payload{Title: "Task A", NodeType: "task", Parent: "story-01"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-02", Timestamp: 102,
		WorkerID: "w1", Payload: ops.Payload{Title: "Task B", NodeType: "task", Parent: "story-01"}}))

	state.Issues["task-01"].Status = ops.StatusMerged
	state.Issues["task-02"].Status = ops.StatusCancelled

	state.RunRollup()
	assert.Equal(t, "merged", state.Issues["story-01"].Status,
		"story should roll up when every child is merged or cancelled")
}

func TestRunRollup_DoesNotPromoteWhenAllChildrenCancelled_REQ_TOPTIER_B1(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "story-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "Story", NodeType: "story"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 101,
		WorkerID: "w1", Payload: ops.Payload{Title: "Task A", NodeType: "task", Parent: "story-01"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-02", Timestamp: 102,
		WorkerID: "w1", Payload: ops.Payload{Title: "Task B", NodeType: "task", Parent: "story-01"}}))

	state.Issues["task-01"].Status = ops.StatusCancelled
	state.Issues["task-02"].Status = ops.StatusCancelled

	state.RunRollup()
	assert.NotEqual(t, "merged", state.Issues["story-01"].Status,
		"a wholly-cancelled story must not claim delivery")
}

func TestRunRollup_CascadesThroughCancelledChild_REQ_TOPTIER_B1(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "epic-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "Epic", NodeType: "epic"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "story-01", Timestamp: 101,
		WorkerID: "w1", Payload: ops.Payload{Title: "Story", NodeType: "story", Parent: "epic-01"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 102,
		WorkerID: "w1", Payload: ops.Payload{Title: "Task A", NodeType: "task", Parent: "story-01"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-02", Timestamp: 103,
		WorkerID: "w1", Payload: ops.Payload{Title: "Task B", NodeType: "task", Parent: "story-01"}}))

	state.Issues["task-01"].Status = ops.StatusMerged
	state.Issues["task-02"].Status = ops.StatusCancelled

	state.RunRollup()
	assert.Equal(t, "merged", state.Issues["story-01"].Status)
	assert.Equal(t, "merged", state.Issues["epic-01"].Status,
		"epic should cascade once the cancelled child stops blocking its story")
}

func TestRunRollup_RetractsPromotionWhenCancelledChildReopens_REQ_TOPTIER_B1(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "story-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "Story", NodeType: "story"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 101,
		WorkerID: "w1", Payload: ops.Payload{Title: "Task A", NodeType: "task", Parent: "story-01"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-02", Timestamp: 102,
		WorkerID: "w1", Payload: ops.Payload{Title: "Task B", NodeType: "task", Parent: "story-01"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "task-01", Timestamp: 103,
		WorkerID: "w1", Payload: ops.Payload{To: ops.StatusMerged}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "task-02", Timestamp: 104,
		WorkerID: "w1", Payload: ops.Payload{To: ops.StatusCancelled}}))

	state.RunRollup()
	require.Equal(t, ops.StatusMerged, state.Issues["story-01"].Status, "precondition: story rolled up")

	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "task-02", Timestamp: 105,
		WorkerID: "w1", Payload: ops.Payload{To: ops.StatusOpen}}))
	state.RunRollup()

	assert.Equal(t, ops.StatusOpen, state.Issues["story-01"].Status,
		"story must fall back to its op-asserted status once the cancelled child reopens")
}

func TestRunRollup_IncrementalMatchesColdReplayAfterReopen_REQ_TOPTIER_B1(t *testing.T) {
	t.Parallel()
	opLog := []ops.Op{
		{Type: ops.OpCreate, TargetID: "epic-01", Timestamp: 100, WorkerID: "w1",
			Payload: ops.Payload{Title: "Epic", NodeType: "epic"}},
		{Type: ops.OpCreate, TargetID: "story-01", Timestamp: 101, WorkerID: "w1",
			Payload: ops.Payload{Title: "Story", NodeType: "story", Parent: "epic-01"}},
		{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 102, WorkerID: "w1",
			Payload: ops.Payload{Title: "Task A", NodeType: "task", Parent: "story-01"}},
		{Type: ops.OpCreate, TargetID: "task-02", Timestamp: 103, WorkerID: "w1",
			Payload: ops.Payload{Title: "Task B", NodeType: "task", Parent: "story-01"}},
		{Type: ops.OpTransition, TargetID: "task-01", Timestamp: 104, WorkerID: "w1",
			Payload: ops.Payload{To: ops.StatusMerged}},
		{Type: ops.OpTransition, TargetID: "task-02", Timestamp: 105, WorkerID: "w1",
			Payload: ops.Payload{To: ops.StatusCancelled}},
		{Type: ops.OpTransition, TargetID: "task-02", Timestamp: 106, WorkerID: "w1",
			Payload: ops.Payload{To: ops.StatusOpen}},
	}

	cold := NewState()
	for _, op := range opLog {
		require.NoError(t, cold.ApplyOp(op))
	}
	cold.RunRollup()

	incremental := NewState()
	for _, op := range opLog {
		require.NoError(t, incremental.ApplyOp(op))
		incremental.RunRollup()
	}

	for _, id := range []string{"epic-01", "story-01", "task-01", "task-02"} {
		assert.Equal(t, cold.Issues[id].Status, incremental.Issues[id].Status,
			"%s: incremental materialization must agree with cold replay", id)
	}
}

func TestRunRollup_KeepsOpAssertedMergedStatus_REQ_TOPTIER_B1(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "story-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "Story", NodeType: "story"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 101,
		WorkerID: "w1", Payload: ops.Payload{Title: "Task A", NodeType: "task", Parent: "story-01"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "story-01", Timestamp: 102,
		WorkerID: "w1", Payload: ops.Payload{To: ops.StatusMerged}}))

	state.RunRollup()

	assert.Equal(t, ops.StatusMerged, state.Issues["story-01"].Status,
		"an op-asserted merged status must survive rollup")
}

func TestRunRollup_OpAssertedStatusWinsOverCachedPromotion_REQ_TOPTIER_B1(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "story-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "Story", NodeType: "story"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 101,
		WorkerID: "w1", Payload: ops.Payload{Title: "Task A", NodeType: "task", Parent: "story-01"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "task-01", Timestamp: 102,
		WorkerID: "w1", Payload: ops.Payload{To: ops.StatusMerged}}))
	state.RunRollup()
	require.Equal(t, ops.StatusMerged, state.Issues["story-01"].Status, "precondition: story rolled up")

	issuesDir := t.TempDir()
	for _, issue := range state.Issues {
		require.NoError(t, WriteIssue(portfake.IO(), issuesDir, *issue))
	}
	reloaded, err := LoadAllIssues(portfake.IO(), issuesDir)
	require.NoError(t, err)
	cached := NewState()
	cached.Issues = reloaded

	require.NoError(t, cached.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "story-01", Timestamp: 103,
		WorkerID: "w1", Payload: ops.Payload{To: ops.StatusCancelled}}))
	cached.RunRollup()

	assert.Equal(t, ops.StatusCancelled, cached.Issues["story-01"].Status,
		"an op asserted after a rollup promotion must win over the retraction marker")
}

func TestApplyUnlinkOp_BlockedByRel(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "A", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-02", Timestamp: 101,
		WorkerID: "w1", Payload: ops.Payload{Title: "B", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpLink, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{Dep: "task-02", Rel: "blocked_by"}}))
	require.Contains(t, state.Issues["task-01"].BlockedBy, "task-02")

	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpUnlink, TargetID: "task-01", Timestamp: 300,
		WorkerID: "w1", Payload: ops.Payload{Dep: "task-02", Rel: "blocked_by"}}))
	assert.NotContains(t, state.Issues["task-01"].BlockedBy, "task-02")
	assert.NotContains(t, state.Issues["task-02"].Blocks, "task-01")
}

func TestApplyUnlinkOp_NonBlockedByRel_NoOp(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "A", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-02", Timestamp: 101,
		WorkerID: "w1", Payload: ops.Payload{Title: "B", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpLink, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{Dep: "task-02", Rel: "blocked_by"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpUnlink, TargetID: "task-01", Timestamp: 300,
		WorkerID: "w1", Payload: ops.Payload{Dep: "task-02", Rel: "relates-to"}}))
	assert.Contains(t, state.Issues["task-01"].BlockedBy, "task-02", "blocked_by not removed for non-blocked_by unlink")
}

func TestApplyTransition_ReopenClearsPriorOutcome(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{TTL: 60}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "task-01", Timestamp: 300,
		WorkerID: "w1", Payload: ops.Payload{To: "done", Outcome: "First attempt done"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "task-01", Timestamp: 400,
		WorkerID: "w1", Payload: ops.Payload{To: "open"}}))

	issue := state.Issues["task-01"]
	assert.Equal(t, "open", issue.Status)
	assert.Empty(t, issue.Outcome, "outcome should be cleared on reopen")
	assert.Contains(t, issue.PriorOutcomes, "First attempt done")
}

func TestApplyTransition_ClaimedToOpenClearsClaimedBy(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{TTL: 60}}))
	issue := state.Issues["task-01"]
	assert.Equal(t, "claimed", issue.Status)
	assert.Equal(t, "w1", issue.ClaimedBy)
	assert.Equal(t, int64(200), issue.ClaimedAt)

	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpTransition, TargetID: "task-01", Timestamp: 300,
		WorkerID: "w1", Payload: ops.Payload{To: "open"}}))

	issue = state.Issues["task-01"]
	assert.Equal(t, "open", issue.Status)
	assert.Equal(t, "", issue.ClaimedBy, "ClaimedBy should be cleared on transition to open")
	assert.Equal(t, int64(0), issue.ClaimedAt, "ClaimedAt should be cleared on transition to open")
}

func TestPromoteParentToInProgress_SkipsAlreadyInProgress(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "story-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "Story", NodeType: "story"}}))
	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpCreate, TargetID: "task-01", Timestamp: 101,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task", Parent: "story-01"}}))

	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{TTL: 60}}))
	assert.Equal(t, "in-progress", state.Issues["story-01"].Status)

	require.NoError(t, state.ApplyOp(ops.Op{Type: ops.OpClaim, TargetID: "task-01", Timestamp: 300,
		WorkerID: "w2", Payload: ops.Payload{TTL: 60}}))
	assert.Equal(t, "in-progress", state.Issues["story-01"].Status)
}

func TestSortOpsByTimestamp(t *testing.T) {
	t.Parallel()
	allOps := []ops.Op{
		{Timestamp: 300, WorkerID: "w1"},
		{Timestamp: 100, WorkerID: "w1"},
		{Timestamp: 200, WorkerID: "w1"},
	}
	sortOpsByTimestamp(allOps)
	assert.Equal(t, int64(100), allOps[0].Timestamp)
	assert.Equal(t, int64(200), allOps[1].Timestamp)
	assert.Equal(t, int64(300), allOps[2].Timestamp)
}

func TestSortOpsByTimestamp_StableOnEqualTimestamp(t *testing.T) {
	t.Parallel()
	allOps := []ops.Op{
		{Timestamp: 100, WorkerID: "w2", Type: "first"},
		{Timestamp: 100, WorkerID: "w1", Type: "second"},
	}
	sortOpsByTimestamp(allOps)
	assert.Equal(t, "first", allOps[0].Type)
	assert.Equal(t, "second", allOps[1].Type)
}

func TestApplyAmendOp_PatchesType(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpCreate, TargetID: "S1", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{Title: "Story", NodeType: "story"},
	}))
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpAmend, TargetID: "S1", Timestamp: 200, WorkerID: "w2",
		Payload: ops.Payload{NodeType: "epic"},
	}))
	assert.Equal(t, "epic", state.Issues["S1"].Type)
}

func TestApplyAmendOp_PatchesAcceptance(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpCreate, TargetID: "T1", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{Title: "Task", NodeType: "task"},
	}))
	acceptance := json.RawMessage(`[{"type":"test_passes","cmd":"make check"}]`)
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpAmend, TargetID: "T1", Timestamp: 200, WorkerID: "w2",
		Payload: ops.Payload{Acceptance: acceptance},
	}))
	assert.NotEmpty(t, state.Issues["T1"].Acceptance)
	assert.Equal(t, string(acceptance), string(state.Issues["T1"].Acceptance))
}

func TestApplyAmendOp_PatchesScope(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpCreate, TargetID: "T1", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{Title: "Task", NodeType: "task"},
	}))
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpAmend, TargetID: "T1", Timestamp: 200, WorkerID: "w2",
		Payload: ops.Payload{Scope: []string{"internal/**"}},
	}))
	assert.Equal(t, []string{"internal/**"}, state.Issues["T1"].Scope)
}

func TestApplyCreateOp_SetsContextFiles(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpCreate, TargetID: "T1", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{
			Title:        "Task",
			NodeType:     "task",
			ContextFiles: []string{"docs/adr.md", "docs/plan.md"},
		},
	}))
	assert.Equal(t, []string{"docs/adr.md", "docs/plan.md"}, state.Issues["T1"].ContextFiles)
}

func TestApplyCreateOp_PreservesCommaInContextFilePath_REQ_MATENC_S1_T1(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpCreate, TargetID: "T1", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{
			Title:        "Task",
			NodeType:     "task",
			Scope:        []string{"a.go,b.go"},
			ContextFiles: []string{"docs/design,v2.md"},
		},
	}))
	assert.Equal(t, []string{"a.go,b.go"}, state.Issues["T1"].Scope)
	assert.Equal(t, []string{"docs/design,v2.md"}, state.Issues["T1"].ContextFiles)
}

func TestApplyAmendOp_ReplacesAndClearsContextFiles(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpCreate, TargetID: "T1", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{
			Title:        "Task",
			NodeType:     "task",
			ContextFiles: []string{"docs/original.md"},
		},
	}))
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpAmend, TargetID: "T1", Timestamp: 200, WorkerID: "w2",
		Payload: ops.Payload{ContextFiles: []string{"docs/replaced.md", "docs/extra.md"}},
	}))
	assert.Equal(t, []string{"docs/replaced.md", "docs/extra.md"}, state.Issues["T1"].ContextFiles)

	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpAmend, TargetID: "T1", Timestamp: 300, WorkerID: "w2",
		Payload: ops.Payload{ClearContextFiles: true},
	}))
	assert.Empty(t, state.Issues["T1"].ContextFiles)
}

func TestApplyCreateOp_PreservesCommaJoinedScopeEntry(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpCreate, TargetID: "T1", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{
			Title:    "T",
			NodeType: "task",
			Scope:    []string{"cmd/a.go, cmd/b.go, cmd/c.go"},
		},
	}))
	assert.Equal(t, []string{"cmd/a.go, cmd/b.go, cmd/c.go"}, state.Issues["T1"].Scope)
}

func TestApplyAmendOp_PreservesCommaJoinedScopeEntry(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpCreate, TargetID: "T1", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{Title: "T", NodeType: "task"},
	}))
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpAmend, TargetID: "T1", Timestamp: 200, WorkerID: "w1",
		Payload: ops.Payload{Scope: []string{"cmd/x.go, cmd/y.go"}},
	}))
	assert.Equal(t, []string{"cmd/x.go, cmd/y.go"}, state.Issues["T1"].Scope)
}

func TestApplyAmendOp_PreservesCommaInContextFilePath_REQ_MATENC_S1_T1(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpCreate, TargetID: "T1", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{Title: "T", NodeType: "task"},
	}))
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpAmend, TargetID: "T1", Timestamp: 200, WorkerID: "w1",
		Payload: ops.Payload{ContextFiles: []string{"docs/design,v2.md"}},
	}))
	assert.Equal(t, []string{"docs/design,v2.md"}, state.Issues["T1"].ContextFiles)
}

func TestMaterializedStateCollapsesHistoricalClaims(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{Title: "Task", NodeType: "task"},
	}))
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpClaim, TargetID: "task-01", Timestamp: 200, WorkerID: "worker-a",
		Payload: ops.Payload{TTL: 60},
	}))
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpClaim, TargetID: "task-01", Timestamp: 300, WorkerID: "worker-b",
		Payload: ops.Payload{TTL: 90},
	}))

	issue := state.Issues["task-01"]
	require.NotNil(t, issue)
	assert.Equal(t, "claimed", issue.Status)
	assert.Equal(t, "worker-a", issue.ClaimedBy)
	assert.Equal(t, int64(200), issue.ClaimedAt)
	assert.Equal(t, 60, issue.ClaimTTL)
}

func TestMaterializedState_AllowsClaimTakeoverWhenPriorClaimIsStale(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{Title: "Task", NodeType: "task"},
	}))
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpClaim, TargetID: "task-01", Timestamp: 200, WorkerID: "worker-a",
		Payload: ops.Payload{TTL: 1},
	}))
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpClaim, TargetID: "task-01", Timestamp: 400, WorkerID: "worker-b",
		Payload: ops.Payload{TTL: 90},
	}))

	issue := state.Issues["task-01"]
	require.NotNil(t, issue)
	assert.Equal(t, "claimed", issue.Status)
	assert.Equal(t, "worker-b", issue.ClaimedBy)
	assert.Equal(t, int64(400), issue.ClaimedAt)
	assert.Equal(t, 90, issue.ClaimTTL)
}

func TestApplyAmendOp_UnknownIssue_NoError(t *testing.T) {
	t.Parallel()
	state := NewState()
	err := state.ApplyOp(ops.Op{
		Type: ops.OpAmend, TargetID: "NONEXISTENT", Timestamp: 100,
		Payload: ops.Payload{NodeType: "epic"},
	})
	assert.NoError(t, err)
}

func TestApplyCitationAccepted(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{Title: "T", NodeType: "task"},
	}))
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpCitationAccepted, TargetID: "task-01", Timestamp: 200, WorkerID: "w1",
		Payload: ops.Payload{ConfirmedNoninteractively: true},
	}))
	issue := state.Issues["task-01"]
	require.Len(t, issue.CitationAcceptances, 1)
	assert.Equal(t, "w1", issue.CitationAcceptances[0].WorkerID)
	assert.Equal(t, int64(200), issue.CitationAcceptances[0].Timestamp)
	assert.True(t, issue.CitationAcceptances[0].ConfirmedNoninteractively)
	assert.Equal(t, int64(200), issue.Updated)
}

func TestApplyCitationAccepted_UnknownIssue_NoError(t *testing.T) {
	t.Parallel()
	state := NewState()
	err := state.ApplyOp(ops.Op{
		Type: ops.OpCitationAccepted, TargetID: "NONEXISTENT", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{ConfirmedNoninteractively: false},
	})
	assert.NoError(t, err)
}

func TestApplyCitationAccepted_SourceEntryID_Populated(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{Title: "T", NodeType: "task"},
	}))
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpCitationAccepted, TargetID: "task-01", Timestamp: 200, WorkerID: "w1",
		Payload: ops.Payload{ConfirmedNoninteractively: true, SourceEntryID: "entry-xyz"},
	}))
	issue := state.Issues["task-01"]
	require.Len(t, issue.CitationAcceptances, 1)
	assert.Equal(t, "entry-xyz", issue.CitationAcceptances[0].SourceEntryID)
}

func TestApplyCitationAccepted_SourceEntryID_EmptyWhenAbsent(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{Title: "T", NodeType: "task"},
	}))
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpCitationAccepted, TargetID: "task-01", Timestamp: 200, WorkerID: "w1",
		Payload: ops.Payload{ConfirmedNoninteractively: false},
	}))
	issue := state.Issues["task-01"]
	require.Len(t, issue.CitationAcceptances, 1)
	assert.Equal(t, "", issue.CitationAcceptances[0].SourceEntryID)
}

func TestCitationAcceptance_SourceEntryID_RoundTripsJSON(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	issuesDir := filepath.Join(dir, "issues")
	require.NoError(t, os.MkdirAll(issuesDir, 0755))

	issue := Issue{
		ID:     "task-ca-rtrip",
		Type:   "task",
		Status: "open",
		Title:  "Citation acceptance round-trip",
		CitationAcceptances: []CitationAcceptance{
			{WorkerID: "w1", Timestamp: 100, SourceEntryID: "entry-roundtrip"},
		},
		Children:     []string{},
		BlockedBy:    []string{},
		Blocks:       []string{},
		DecisionRefs: []string{},
	}

	require.NoError(t, WriteIssue(portfake.IO(), issuesDir, issue))

	loaded, err := LoadIssue(portfake.IO(), filepath.Join(issuesDir, "task-ca-rtrip.json"))
	require.NoError(t, err)
	require.Len(t, loaded.CitationAcceptances, 1)
	assert.Equal(t, "entry-roundtrip", loaded.CitationAcceptances[0].SourceEntryID)
}

func TestToTraceabilityRefs_PopulatesCitationAcceptanceCount(t *testing.T) {
	t.Parallel()
	issues := map[string]*Issue{
		"task-01": {
			ID: "task-01",
			CitationAcceptances: []CitationAcceptance{
				{WorkerID: "w1", Timestamp: 100},
				{WorkerID: "w2", Timestamp: 200},
			},
		},
		"task-02": {
			ID:                  "task-02",
			CitationAcceptances: nil,
		},
	}

	refs := coverageRefs(issues)

	refsByID := make(map[string]any)
	for _, r := range refs {
		refsByID[r.ID] = r
	}

	require.Len(t, refs, 2)

	for _, r := range refs {
		switch r.ID {
		case "task-01":
			assert.Equal(t, 2, r.CitationAcceptanceCount)
		case "task-02":
			assert.Equal(t, 0, r.CitationAcceptanceCount)
		}
	}
	_ = refsByID
}

func TestApplyScopeRenameOp_ExactPath(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{Title: "T", NodeType: "task", Scope: []string{"internal/auth/handler.go", "internal/auth/middleware.go"}},
	}))
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpScopeRename, TargetID: "task-01", Timestamp: 200, WorkerID: "w1",
		Payload: ops.Payload{OldPath: "internal/auth/handler.go", NewPath: "internal/auth/router.go"},
	}))
	issue := state.Issues["task-01"]
	assert.Contains(t, issue.Scope, "internal/auth/router.go")
	assert.NotContains(t, issue.Scope, "internal/auth/handler.go")
	assert.Contains(t, issue.Scope, "internal/auth/middleware.go")
}

func TestApplyScopeRenameOp_GlobPattern(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{Title: "T", NodeType: "task", Scope: []string{"internal/auth/**", "internal/util/**"}},
	}))
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpScopeRename, TargetID: "task-01", Timestamp: 200, WorkerID: "w1",
		Payload: ops.Payload{OldPath: "internal/auth/**", NewPath: "internal/authn/**"},
	}))
	issue := state.Issues["task-01"]
	assert.Contains(t, issue.Scope, "internal/authn/**")
	assert.NotContains(t, issue.Scope, "internal/auth/**")
	assert.Contains(t, issue.Scope, "internal/util/**")
}

func TestApplyScopeRenameOp_NoMatch_NoOp(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{Title: "T", NodeType: "task", Scope: []string{"internal/auth/**"}},
	}))
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpScopeRename, TargetID: "task-01", Timestamp: 200, WorkerID: "w1",
		Payload: ops.Payload{OldPath: "internal/nonexistent/**", NewPath: "internal/other/**"},
	}))
	issue := state.Issues["task-01"]
	assert.Equal(t, []string{"internal/auth/**"}, issue.Scope, "scope should be unchanged when OldPath not found")
	assert.Equal(t, int64(200), issue.Updated, "Updated timestamp should be set even on no-match")
}

func TestApplyScopeRenameOp_Idempotent(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{Title: "T", NodeType: "task", Scope: []string{"internal/auth/**"}},
	}))
	renameOp := ops.Op{
		Type: ops.OpScopeRename, TargetID: "task-01", Timestamp: 200, WorkerID: "w1",
		Payload: ops.Payload{OldPath: "internal/auth/**", NewPath: "internal/authn/**"},
	}
	require.NoError(t, state.ApplyOp(renameOp))
	require.NoError(t, state.ApplyOp(renameOp))
	issue := state.Issues["task-01"]
	assert.Equal(t, []string{"internal/authn/**"}, issue.Scope, "applying rename twice should not duplicate entries")
}

func TestApplyScopeRenameOp_UnknownIssue_Tolerated(t *testing.T) {
	t.Parallel()
	state := NewState()
	err := state.ApplyOp(ops.Op{
		Type: ops.OpScopeRename, TargetID: "nonexistent-01", Timestamp: 200, WorkerID: "w1",
		Payload: ops.Payload{OldPath: "internal/auth/**", NewPath: "internal/authn/**"},
	})
	assert.NoError(t, err, "scope-rename on unknown issue should be tolerated")
}

func TestApplyScopeDeleteOp_ExactMatch(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{Title: "T", NodeType: "task", Scope: []string{"internal/auth/handler.go", "internal/auth/middleware.go"}},
	}))
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpScopeDelete, TargetID: "task-01", Timestamp: 200, WorkerID: "w1",
		Payload: ops.Payload{DeletedPath: "internal/auth/handler.go"},
	}))
	issue := state.Issues["task-01"]
	assert.NotContains(t, issue.Scope, "internal/auth/handler.go", "deleted path should be removed from scope")
	assert.Contains(t, issue.Scope, "internal/auth/middleware.go", "non-deleted path should remain in scope")
}

func TestApplyScopeDeleteOp_GlobNotRemoved(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{Title: "T", NodeType: "task", Scope: []string{"internal/auth/**", "internal/auth/handler.go"}},
	}))
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpScopeDelete, TargetID: "task-01", Timestamp: 200, WorkerID: "w1",
		Payload: ops.Payload{DeletedPath: "internal/auth/handler.go"},
	}))
	issue := state.Issues["task-01"]
	assert.Contains(t, issue.Scope, "internal/auth/**", "glob entry should survive exact-match delete")
	assert.NotContains(t, issue.Scope, "internal/auth/handler.go", "exact entry should be removed")
}

func TestApplyScopeDeleteOp_NoMatch_NoOp(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{Title: "T", NodeType: "task", Scope: []string{"internal/auth/**"}},
	}))
	originalUpdated := state.Issues["task-01"].Updated
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpScopeDelete, TargetID: "task-01", Timestamp: 200, WorkerID: "w1",
		Payload: ops.Payload{DeletedPath: "internal/nonexistent.go"},
	}))
	issue := state.Issues["task-01"]
	assert.Equal(t, []string{"internal/auth/**"}, issue.Scope, "scope should be unchanged when DeletedPath not found")
	assert.Equal(t, originalUpdated, issue.Updated, "Updated should be unchanged when no entry matched")
}

func TestApplyScopeDeleteOp_UnknownIssue_Tolerated(t *testing.T) {
	t.Parallel()
	state := NewState()
	err := state.ApplyOp(ops.Op{
		Type: ops.OpScopeDelete, TargetID: "nonexistent-01", Timestamp: 200, WorkerID: "w1",
		Payload: ops.Payload{DeletedPath: "internal/auth/handler.go"},
	})
	assert.NoError(t, err, "scope-delete on unknown issue should be tolerated")
}

func TestApplyCreateOp_PreferredModel_Propagated(t *testing.T) {
	t.Parallel()
	state := NewState()
	op := ops.Op{
		Type: ops.OpCreate, TargetID: "task-pm", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{Title: "Task with model", NodeType: "task", PreferredModel: "claude-opus-4"},
	}
	require.NoError(t, state.ApplyOp(op))
	assert.Equal(t, "claude-opus-4", state.Issues["task-pm"].PreferredModel)
}

func TestApplyCreateOp_PreferredModel_EmptyWhenAbsent(t *testing.T) {
	t.Parallel()
	state := NewState()
	op := ops.Op{
		Type: ops.OpCreate, TargetID: "task-nopm", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{Title: "Task without model", NodeType: "task"},
	}
	require.NoError(t, state.ApplyOp(op))
	assert.Equal(t, "", state.Issues["task-nopm"].PreferredModel)
}

func TestIssue_PreferredModel_RoundTripsJSON(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	issuesDir := filepath.Join(dir, "issues")
	require.NoError(t, os.MkdirAll(issuesDir, 0755))

	issue := Issue{
		ID:             "task-rtrip",
		Type:           "task",
		Status:         "open",
		Title:          "Round-trip test",
		PreferredModel: "claude-sonnet-5",
		Children:       []string{},
		BlockedBy:      []string{},
		Blocks:         []string{},
		DecisionRefs:   []string{},
	}

	require.NoError(t, WriteIssue(portfake.IO(), issuesDir, issue))

	loaded, err := LoadIssue(portfake.IO(), filepath.Join(issuesDir, "task-rtrip.json"))
	require.NoError(t, err)
	assert.Equal(t, "claude-sonnet-5", loaded.PreferredModel)
}

func TestApplyOp_GateEvidenceIsRecognizedNoOp_REQ_LNGHZN_S10_T3(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{Title: "T", NodeType: "task"},
	}))
	before := state.Issues["task-01"].Status

	err := state.ApplyOp(ops.Op{
		Type:      ops.OpGateEvidence,
		TargetID:  "full",
		Timestamp: 200,
		WorkerID:  "w1",
	})
	require.NoError(t, err, "gate-evidence is audit-only and must not be an unknown op")
	assert.Equal(t, before, state.Issues["task-01"].Status)
	assert.Contains(t, RegisteredOpTypes(), ops.OpGateEvidence)
}

func TestApplyOp_ManagedExecutionOps_ReturnUnknownError(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{Title: "T", NodeType: "task"},
	}))
	removedOps := []string{
		"orchestrate-start",
		"orchestrate-dispatch",
		"orchestrate-dispatch-complete",
		"orchestrate-verify-fail",
		"orchestrate-retry",
		"orchestrate-escalate",
		"orchestrate-complete",
		"orchestrate-check-result",
		"worker-runtime-decision",
	}
	for _, opType := range removedOps {
		err := state.ApplyOp(ops.Op{
			Type: opType, TargetID: "task-01", Timestamp: 200, WorkerID: "w1",
		})
		assert.Error(t, err, "managed-execution op type %q must return an error", opType)
		assert.Contains(t, err.Error(), "unknown op type", "error must say 'unknown op type'")
	}
}

func BenchmarkRunRollup_10kIssues(b *testing.B) {
	state := NewState()

	timestamp := int64(100)

	epicID := "epic-0"
	require.NoError(b, state.ApplyOp(ops.Op{
		Type: ops.OpCreate, TargetID: epicID, Timestamp: timestamp, WorkerID: "w1",
		Payload: ops.Payload{Title: "Epic", NodeType: "epic"},
	}))
	timestamp++

	storyIDs := make([]string, 100)
	for i := range 100 {
		storyID := "story-" + string(rune('0'+i/10)) + string(rune('0'+i%10))
		storyIDs[i] = storyID
		require.NoError(b, state.ApplyOp(ops.Op{
			Type: ops.OpCreate, TargetID: storyID, Timestamp: timestamp, WorkerID: "w1",
			Payload: ops.Payload{Title: "Story " + string(rune('0'+i/10)) + string(rune('0'+i%10)), NodeType: "story", Parent: epicID},
		}))
		timestamp++
	}

	taskIDs := make([][]string, 100)
	for si := range 100 {
		taskIDs[si] = make([]string, 100)
		for ti := range 100 {
			taskID := "task-" + string(rune('0'+si/10)) + string(rune('0'+si%10)) + "-" + string(rune('0'+ti/10)) + string(rune('0'+ti%10))
			taskIDs[si][ti] = taskID
			require.NoError(b, state.ApplyOp(ops.Op{
				Type: ops.OpCreate, TargetID: taskID, Timestamp: timestamp, WorkerID: "w1",
				Payload: ops.Payload{Title: "Task", NodeType: "task", Parent: storyIDs[si]},
			}))
			timestamp++
		}
	}

	for si := range 100 {
		for ti := range 100 {
			taskID := taskIDs[si][ti]
			require.NoError(b, state.ApplyOp(ops.Op{
				Type: ops.OpClaim, TargetID: taskID, Timestamp: timestamp, WorkerID: "w1",
				Payload: ops.Payload{TTL: 60},
			}))
			timestamp++
			require.NoError(b, state.ApplyOp(ops.Op{
				Type: ops.OpTransition, TargetID: taskID, Timestamp: timestamp, WorkerID: "w1",
				Payload: ops.Payload{To: "done"},
			}))
			timestamp++
			state.Issues[taskID].Status = ops.StatusMerged
		}
	}

	b.ResetTimer()
	for b.Loop() {
		state.RunRollup()
	}
	b.StopTimer()

	if state.Issues[epicID].Status != "merged" {
		b.Fatalf("epic should be merged after rollup, got %s", state.Issues[epicID].Status)
	}
}

func TestApplyReparent_MovesIssueToNewParent(t *testing.T) {
	t.Parallel()
	state := NewState()
	state.Issues["parent-A"] = &Issue{ID: "parent-A", Children: []string{"child-01"}}
	state.Issues["parent-B"] = &Issue{ID: "parent-B", Children: []string{}}
	state.Issues["child-01"] = &Issue{ID: "child-01", Parent: "parent-A"}

	err := state.ApplyOp(ops.Op{
		Type:      ops.OpReparent,
		TargetID:  "child-01",
		Timestamp: 1000,
		WorkerID:  "w1",
		Payload:   ops.Payload{Parent: "parent-B"},
	})
	require.NoError(t, err)

	assert.Equal(t, "parent-B", state.Issues["child-01"].Parent)
	assert.Contains(t, state.Issues["parent-B"].Children, "child-01")
	assert.NotContains(t, state.Issues["parent-A"].Children, "child-01")
}

func TestApplyReparent_MissingTargetIsNoop(t *testing.T) {
	t.Parallel()
	state := NewState()

	err := state.ApplyOp(ops.Op{
		Type:     ops.OpReparent,
		TargetID: "nonexistent",
		WorkerID: "w1",
		Payload:  ops.Payload{Parent: "some-parent"},
	})
	require.NoError(t, err)
}

func TestApplyReparent_EmptyNewParentMakesTopLevel(t *testing.T) {
	t.Parallel()
	state := NewState()
	state.Issues["parent-A"] = &Issue{ID: "parent-A", Children: []string{"child-01"}}
	state.Issues["child-01"] = &Issue{ID: "child-01", Parent: "parent-A"}

	err := state.ApplyOp(ops.Op{
		Type:      ops.OpReparent,
		TargetID:  "child-01",
		Timestamp: 1000,
		WorkerID:  "w1",
		Payload:   ops.Payload{Parent: ""},
	})
	require.NoError(t, err)

	assert.Equal(t, "", state.Issues["child-01"].Parent)
	assert.NotContains(t, state.Issues["parent-A"].Children, "child-01")
}

func TestNormalizeScopeEntries_FiltersEmptyStrings(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{Title: "T", NodeType: "task", ContextFiles: []string{""}},
	}))
	issue := state.Issues["task-01"]
	assert.Empty(t, issue.ContextFiles, "empty string context_files entries must be filtered out")
}

func TestNormalizeScopeEntries_FiltersEmptyStringsViaAmend(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100, WorkerID: "w1",
		Payload: ops.Payload{Title: "T", NodeType: "task"},
	}))
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpAmend, TargetID: "task-01", Timestamp: 200, WorkerID: "w1",
		Payload: ops.Payload{ContextFiles: []string{""}},
	}))
	issue := state.Issues["task-01"]
	assert.Empty(t, issue.ContextFiles, "empty string context_files from amend must be filtered out")
}

func TestApplyAssessmentAttested(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"},
	}))

	att := attestation.AssessmentAttestation{
		SchemaVersion:           1,
		BundleID:                "bundle-1",
		ContractFingerprint:     "cf-hash",
		DeliveryFingerprint:     "df-hash",
		BaseSHA:                 "base-sha",
		HeadSHA:                 "head-sha",
		Rating:                  attestation.Green,
		ResultFingerprint:       "result-fp-1",
		SatisfiedCount:          3,
		PartiallySatisfiedCount: 0,
		NotSatisfiedCount:       0,
		IndeterminateCount:      0,
	}
	assessmentJSON, err := json.Marshal(att)
	require.NoError(t, err)

	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpAssessmentAttested, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{Assessment: assessmentJSON},
	}))

	issue := state.Issues["task-01"]
	require.Len(t, issue.AssessmentAttestations, 1)
	assert.Equal(t, "bundle-1", issue.AssessmentAttestations[0].BundleID)
	assert.Equal(t, "result-fp-1", issue.AssessmentAttestations[0].ResultFingerprint)
	assert.Equal(t, int64(200), issue.Updated)
}

func TestApplyAssessmentAttested_DeduplicatesByResultFingerprint(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"},
	}))

	att := attestation.AssessmentAttestation{
		SchemaVersion:       1,
		BundleID:            "bundle-1",
		ContractFingerprint: "cf-hash",
		DeliveryFingerprint: "df-hash",
		BaseSHA:             "base-sha",
		HeadSHA:             "head-sha",
		Rating:              attestation.Green,
		ResultFingerprint:   "result-fp-1",
		SatisfiedCount:      3,
	}
	assessmentJSON, err := json.Marshal(att)
	require.NoError(t, err)

	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpAssessmentAttested, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{Assessment: assessmentJSON},
	}))
	require.Len(t, state.Issues["task-01"].AssessmentAttestations, 1)

	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpAssessmentAttested, TargetID: "task-01", Timestamp: 300,
		WorkerID: "w2", Payload: ops.Payload{Assessment: assessmentJSON},
	}))

	require.Len(t, state.Issues["task-01"].AssessmentAttestations, 1)
}

func TestApplyAssessmentAttested_DifferentFingerprintAdded(t *testing.T) {
	t.Parallel()
	state := NewState()
	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpCreate, TargetID: "task-01", Timestamp: 100,
		WorkerID: "w1", Payload: ops.Payload{Title: "T", NodeType: "task"},
	}))

	att1 := attestation.AssessmentAttestation{
		SchemaVersion:     1,
		BundleID:          "bundle-1",
		ResultFingerprint: "result-fp-1",
		SatisfiedCount:    3,
	}
	assessmentJSON1, err := json.Marshal(att1)
	require.NoError(t, err)

	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpAssessmentAttested, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{Assessment: assessmentJSON1},
	}))

	att2 := attestation.AssessmentAttestation{
		SchemaVersion:     1,
		BundleID:          "bundle-2",
		ResultFingerprint: "result-fp-2",
		SatisfiedCount:    2,
	}
	assessmentJSON2, err := json.Marshal(att2)
	require.NoError(t, err)

	require.NoError(t, state.ApplyOp(ops.Op{
		Type: ops.OpAssessmentAttested, TargetID: "task-01", Timestamp: 300,
		WorkerID: "w2", Payload: ops.Payload{Assessment: assessmentJSON2},
	}))

	issue := state.Issues["task-01"]
	require.Len(t, issue.AssessmentAttestations, 2)
	assert.Equal(t, "result-fp-1", issue.AssessmentAttestations[0].ResultFingerprint)
	assert.Equal(t, "result-fp-2", issue.AssessmentAttestations[1].ResultFingerprint)
}

func TestApplyAssessmentAttested_IssueNotFound(t *testing.T) {
	t.Parallel()
	state := NewState()

	att := attestation.AssessmentAttestation{
		ResultFingerprint: "result-fp-1",
	}
	assessmentJSON, err := json.Marshal(att)
	require.NoError(t, err)

	err = state.ApplyOp(ops.Op{
		Type: ops.OpAssessmentAttested, TargetID: "task-01", Timestamp: 200,
		WorkerID: "w1", Payload: ops.Payload{Assessment: assessmentJSON},
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "issue task-01 not found")
}

func applyIgnoringError(state *State, op ops.Op) {
	if err := state.ApplyOp(op); err != nil {
		return
	}
}
