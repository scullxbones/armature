package doctor

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/ports"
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

// PlanFixes evaluates recoveryRules. A failed worktree listing returns expiry
// actions in claimed-then-map order and does not sort; every other path sorts
// by issue id.
func PlanFixes(pio ports.IO, allIssues map[string]*materialize.Issue, workerID string, now time.Time, repoPath string) []FixAction {
	nowUnix := now.Unix()
	if repoPath == "" {
		return planRecovery(allIssues, workerID, nowUnix, nil, false)
	}
	items, err := worktree.List(pio, repoPath)
	if err != nil {
		return expiryActions(allIssues, workerID, nowUnix)
	}
	return planRecovery(allIssues, workerID, nowUnix, items, true)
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
