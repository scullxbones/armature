package doctor

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/ports"
	"github.com/scullxbones/armature/internal/ready"
	"github.com/scullxbones/armature/internal/worktree"
)

// FixAction is a single deterministic remediation planned by PlanFixes.
// Ops is the exact sequence of ops that `arm doctor --fix` will append.
type FixAction struct {
	IssueID string   `json:"issue_id"`
	Reason  string   `json:"reason"`
	Ops     []ops.Op `json:"ops"`
}

// UnhealthyConfig is the D10 fail-closed gate for `arm doctor --fix`.
// A missing config file is healthy (same as the live D10 check).
func UnhealthyConfig(issuesDir string) error {
	health := checkD10ConfigHealth(filepath.Join(issuesDir, "config.json"))
	if health.Severity != SeverityError {
		return nil
	}
	msg := health.Message
	if len(health.Items) > 0 {
		msg = msg + ": " + strings.Join(health.Items, "; ")
	}
	return fmt.Errorf("doctor: %s: %s", health.Check, msg)
}

func LoadState(pio ports.IO, issuesDir, stateDir string) (materialize.Index, map[string]*materialize.Issue, error) {
	loaded, err := loadMaterializedState(pio, issuesDir, stateDir)
	if err != nil {
		return nil, nil, err
	}
	return loaded.index, loaded.issues, nil
}

func PlanFixes(pio ports.IO, allIssues map[string]*materialize.Issue, workerID string, now time.Time, repoPath string) []FixAction {
	nowUnix := now.Unix()
	var actions []FixAction
	fixed := make(map[string]bool)

	for _, id := range ready.StaleClaims(readyClaimFacts(allIssues, nowUnix)) {
		actions = append(actions, releaseExpiredClaim(id, allIssues[id], workerID, nowUnix))
		fixed[id] = true
	}

	for id, issue := range allIssues {
		if issue == nil || issue.Status != ops.StatusInProgress || fixed[id] {
			continue
		}
		if !issue.ClaimStale(nowUnix) {
			continue
		}
		actions = append(actions, blockStarvedInProgress(id, issue, workerID, nowUnix))
		fixed[id] = true
	}

	if repoPath != "" {
		inventory, err := worktree.List(pio, repoPath)
		if err != nil {
			return actions
		}
		for id, issue := range allIssues {
			if issue == nil || fixed[id] {
				continue
			}
			if issue.Status != ops.StatusClaimed && issue.Status != ops.StatusInProgress {
				continue
			}
			if issue.ClaimedBy != workerID {
				continue
			}
			location, livePath := worktree.LocateBinding(inventory, id, issue.WorktreePath)
			switch location {
			case worktree.BindingAtRecordedPath:
				continue
			case worktree.BindingElsewhere:
				actions = append(actions, reportWorktreePathDrift(id, issue.WorktreePath, livePath))
				continue
			case worktree.BindingAmbiguous:
				actions = append(actions, reportAmbiguousWorktreeBinding(id))
				continue
			case worktree.BindingNone:
				actions = append(actions, releaseMissingWorktreeClaim(id, issue, workerID, nowUnix))
				fixed[id] = true
			}
		}
	}

	sort.Slice(actions, func(i, j int) bool { return actions[i].IssueID < actions[j].IssueID })
	return actions
}

func reportWorktreePathDrift(id, recordedPath, livePath string) FixAction {
	return FixAction{
		IssueID: id,
		Reason:  fmt.Sprintf("claimed + worktree path drift: recorded %s, live binding at %s; claim preserved", recordedPath, livePath),
	}
}

func statusOf(issue *materialize.Issue) string {
	if issue == nil {
		return ""
	}
	return issue.Status
}

func doctorStatusOp(id, worker string, now int64, from, to, outcome string) (ops.Op, bool) {
	if !ops.DoctorMove(from, to) {
		return ops.Op{}, false
	}
	return ops.Op{
		Type: ops.OpTransition, TargetID: id, Timestamp: now, WorkerID: worker,
		Payload: ops.Payload{To: to, Outcome: outcome},
	}, true
}

func reportAmbiguousWorktreeBinding(id string) FixAction {
	return FixAction{
		IssueID: id,
		Reason:  "claimed + ambiguous worktree binding: claim preserved; disambiguate manually",
	}
}

func releaseExpiredClaim(id string, issue *materialize.Issue, workerID string, now int64) FixAction {
	claimedBy := ""
	if issue != nil {
		claimedBy = issue.ClaimedBy
	}
	op, ok := doctorStatusOp(id, workerID, now, statusOf(issue), ops.StatusOpen, "Claim expired without worker transition; re-opening")
	if !ok {
		return FixAction{IssueID: id, Reason: "doctor: status move refused"}
	}
	return FixAction{
		IssueID: id,
		Reason:  "claimed + claim-expired: released stale claim, reset to open",
		Ops: []ops.Op{
			op,
			{
				Type: ops.OpNote, TargetID: id, Timestamp: now, WorkerID: workerID,
				Payload: ops.Payload{
					Msg:    fmt.Sprintf("doctor --fix: released expired claim (previously claimed by %s)", claimedBy),
					NoteID: fmt.Sprintf("doctor-fix-%s-%d", id, now),
				},
			},
		},
	}
}

func releaseMissingWorktreeClaim(id string, issue *materialize.Issue, workerID string, now int64) FixAction {
	toStatus := ops.StatusOpen
	outcome := "Claimed task's worktree/branch no longer exists; releasing claim for re-dispatch."
	reason := "claimed + missing-worktree: no live task branch worktree found, released for re-dispatch"
	if issue.Status == ops.StatusInProgress {
		toStatus = ops.StatusBlocked
		outcome = "In-progress task's worktree/branch no longer exists; blocked pending investigation (possible in-flight work loss)."
		reason = "in-progress + missing-worktree: no live task branch worktree found, blocked pending investigation"
	}
	op, ok := doctorStatusOp(id, workerID, now, issue.Status, toStatus, outcome)
	if !ok {
		return FixAction{IssueID: id, Reason: "doctor: status move refused"}
	}
	return FixAction{
		IssueID: id,
		Reason:  reason,
		Ops: []ops.Op{
			op,
			{
				Type: ops.OpNote, TargetID: id, Timestamp: now, WorkerID: workerID,
				Payload: ops.Payload{
					Msg:    fmt.Sprintf("doctor --fix: no live worktree for task/%s (previously claimed by %s)", id, issue.ClaimedBy),
					NoteID: fmt.Sprintf("doctor-fix-worktree-%s-%d", id, now),
				},
			},
		},
	}
}

func blockStarvedInProgress(id string, issue *materialize.Issue, workerID string, now int64) FixAction {
	op, ok := doctorStatusOp(id, workerID, now, issue.Status, ops.StatusBlocked, "Claim expired mid-work; worker unreachable. Manual investigation required.")
	if !ok {
		return FixAction{IssueID: id, Reason: "doctor: status move refused"}
	}
	return FixAction{
		IssueID: id,
		Reason:  "in-progress + claim-expired: transitioned to blocked pending investigation",
		Ops: []ops.Op{
			op,
			{
				Type: ops.OpNote, TargetID: id, Timestamp: now, WorkerID: workerID,
				Payload: ops.Payload{
					Msg: fmt.Sprintf(
						"doctor --fix: claim expired mid-work (previously claimed by %s, last heartbeat unix %d); blocked pending investigation",
						issue.ClaimedBy, issue.LastHeartbeat,
					),
					NoteID: fmt.Sprintf("doctor-fix-%s-%d", id, now),
				},
			},
		},
	}
}
