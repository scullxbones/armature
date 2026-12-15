package doctor

import (
	"fmt"
	"sort"
	"strings"

	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/ready"
	"github.com/scullxbones/armature/internal/worktree"
)

// Doctor recovery is one table: (status, lease, owner, binding) -> action.
// First match wins, which is the one-action-per-issue rule. Lease expiry does
// not consult binding. Worktree rows apply only to the doctor's own live claim
// after a successful inventory. Status moves use the row's to-status and still
// go through ops.DoctorMove.
type recoveryRule struct {
	status  string
	expired bool
	self    bool
	bind    bindReq
	to      string
	outcome string
	reason  string
	note    noteKind
	label   string
}

type noteKind int

const (
	noteExpiredRelease noteKind = iota
	noteExpiredBlock
	noteMissing
	noteDrift
	noteAmbiguous
)

type bindReq int

const (
	bindAny bindReq = iota
	bindNone
	bindElsewhere
	bindAmbiguous
)

func recoveryRules() []recoveryRule {
	return []recoveryRule{
		{
			status: ops.StatusClaimed, expired: true, bind: bindAny,
			to: ops.StatusOpen, outcome: "Claim expired without worker transition; re-opening",
			reason: "claimed + claim-expired: released stale claim, reset to open",
			note:   noteExpiredRelease, label: "release",
		},
		{
			status: ops.StatusInProgress, expired: true, bind: bindAny,
			to: ops.StatusBlocked, outcome: "Claim expired mid-work; worker unreachable. Manual investigation required.",
			reason: "in-progress + claim-expired: transitioned to blocked pending investigation",
			note:   noteExpiredBlock, label: "block",
		},
		{
			status: ops.StatusClaimed, self: true, bind: bindNone,
			to: ops.StatusOpen, outcome: "Claimed task's worktree/branch no longer exists; releasing claim for re-dispatch.",
			reason: "claimed + missing-worktree: no live task branch worktree found, released for re-dispatch",
			note:   noteMissing, label: "release-missing",
		},
		{
			status: ops.StatusInProgress, self: true, bind: bindNone,
			to: ops.StatusBlocked, outcome: "In-progress task's worktree/branch no longer exists; blocked pending investigation (possible in-flight work loss).",
			reason: "in-progress + missing-worktree: no live task branch worktree found, blocked pending investigation",
			note:   noteMissing, label: "release-missing",
		},
		{status: ops.StatusClaimed, self: true, bind: bindElsewhere, note: noteDrift, label: "report-drift"},
		{status: ops.StatusInProgress, self: true, bind: bindElsewhere, note: noteDrift, label: "report-drift"},
		{status: ops.StatusClaimed, self: true, bind: bindAmbiguous, note: noteAmbiguous, label: "report-ambiguous"},
		{status: ops.StatusInProgress, self: true, bind: bindAmbiguous, note: noteAmbiguous, label: "report-ambiguous"},
	}
}

func planRecovery(issues map[string]*materialize.Issue, worker string, now int64, items []worktree.Meta, have bool) []FixAction {
	ids := make([]string, 0, len(issues))
	for id := range issues {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var actions []FixAction
	for _, id := range ids {
		if action, ok := recoveryAction(issues[id], id, worker, now, items, have); ok {
			actions = append(actions, action)
		}
	}
	return actions
}

// expiryActions is the git-list failure path: expiry rows only, claimed ids
// first (already sorted), then whatever else the map yields. No final sort.
func expiryActions(issues map[string]*materialize.Issue, worker string, now int64) []FixAction {
	actions := claimedExpiry(issues, worker, now)
	seen := map[string]bool{}
	for _, action := range actions {
		seen[action.IssueID] = true
	}
	for id, issue := range issues {
		if seen[id] {
			continue
		}
		if action, ok := recoveryAction(issue, id, worker, now, nil, false); ok {
			actions = append(actions, action)
		}
	}
	return actions
}

func claimedExpiry(issues map[string]*materialize.Issue, worker string, now int64) []FixAction {
	var actions []FixAction
	for _, id := range ready.StaleClaims(readyClaimFacts(issues, now)) {
		action, ok := recoveryAction(issues[id], id, worker, now, nil, false)
		if ok {
			actions = append(actions, action)
		}
	}
	return actions
}

func recoveryAction(issue *materialize.Issue, id, worker string, now int64, items []worktree.Meta, have bool) (FixAction, bool) {
	if issue == nil {
		return FixAction{}, false
	}
	rule, ok := findRule(id, issue, worker, now, items, have)
	if !ok {
		return FixAction{}, false
	}
	return renderRule(rule, id, issue, worker, now, items), true
}

func findRule(id string, issue *materialize.Issue, worker string, now int64, items []worktree.Meta, have bool) (recoveryRule, bool) {
	loc, _ := worktree.LocateBinding(items, id, issue.WorktreePath)
	self := issue.ClaimedBy == worker
	for _, rule := range recoveryRules() {
		if rule.matches(issue.Status, issue.ClaimStale(now), self, loc, have) {
			return rule, true
		}
	}
	return recoveryRule{}, false
}

func (r recoveryRule) matches(status string, expired, self bool, loc worktree.BindingLocation, have bool) bool {
	if r.status != status || r.expired != expired {
		return false
	}
	if r.self && !self {
		return false
	}
	if r.bind == bindAny {
		return true
	}
	if !have || !bindIs(r.bind, loc) {
		return false
	}
	return true
}

func bindIs(req bindReq, loc worktree.BindingLocation) bool {
	switch req {
	case bindNone:
		return loc == worktree.BindingNone
	case bindElsewhere:
		return loc == worktree.BindingElsewhere
	case bindAmbiguous:
		return loc == worktree.BindingAmbiguous
	default:
		return false
	}
}

func renderRule(rule recoveryRule, id string, issue *materialize.Issue, worker string, now int64, items []worktree.Meta) FixAction {
	switch rule.note {
	case noteDrift:
		_, live := worktree.LocateBinding(items, id, issue.WorktreePath)
		return reportWorktreePathDrift(id, issue.WorktreePath, live)
	case noteAmbiguous:
		return reportAmbiguousWorktreeBinding(id)
	default:
		return statusFix(rule, id, issue, worker, now)
	}
}

func statusFix(rule recoveryRule, id string, issue *materialize.Issue, worker string, now int64) FixAction {
	op, ok := doctorStatusOp(id, worker, now, statusOf(issue), rule.to, rule.outcome)
	if !ok {
		return FixAction{IssueID: id, Reason: "doctor: status move refused"}
	}
	return FixAction{
		IssueID: id,
		Reason:  rule.reason,
		Ops:     []ops.Op{op, recoveryNote(rule.note, id, issue, worker, now)},
	}
}

func recoveryNote(kind noteKind, id string, issue *materialize.Issue, worker string, now int64) ops.Op {
	msg, noteID := recoveryNoteText(kind, id, issue, now)
	return ops.Op{
		Type: ops.OpNote, TargetID: id, Timestamp: now, WorkerID: worker,
		Payload: ops.Payload{Msg: msg, NoteID: noteID},
	}
}

func recoveryNoteText(kind noteKind, id string, issue *materialize.Issue, now int64) (string, string) {
	switch kind {
	case noteExpiredRelease:
		return fmt.Sprintf("doctor --fix: released expired claim (previously claimed by %s)", issue.ClaimedBy),
			fmt.Sprintf("doctor-fix-%s-%d", id, now)
	case noteExpiredBlock:
		return fmt.Sprintf(
			"doctor --fix: claim expired mid-work (previously claimed by %s, last heartbeat unix %d); blocked pending investigation",
			issue.ClaimedBy, issue.LastHeartbeat,
		), fmt.Sprintf("doctor-fix-%s-%d", id, now)
	default:
		return fmt.Sprintf("doctor --fix: no live worktree for task/%s (previously claimed by %s)", id, issue.ClaimedBy),
			fmt.Sprintf("doctor-fix-worktree-%s-%d", id, now)
	}
}

func ruleFor(status string, expired, self bool, bind bindReq) (recoveryRule, bool) {
	for _, rule := range recoveryRules() {
		if rule.status == status && rule.expired == expired && rule.self == self && rule.bind == bind {
			return rule, true
		}
	}
	return recoveryRule{}, false
}

func recoveryDiagram() string {
	var b strings.Builder
	b.WriteString("stateDiagram-v2\n")
	for _, rule := range recoveryRules() {
		fmt.Fprintf(&b, "  %s\n", recoveryEdge(rule))
	}
	return b.String()
}

func recoveryEdge(rule recoveryRule) string {
	to := rule.to
	if to == "" {
		to = rule.fromState()
	}
	return fmt.Sprintf("%s --> %s: %s", mermaidToken(rule.fromState()), mermaidToken(to), rule.label)
}

func (r recoveryRule) fromState() string {
	lease := "live"
	if r.expired {
		lease = "expired"
	}
	owner := "any"
	if r.self {
		owner = "self"
	}
	return strings.Join([]string{r.status, lease, owner, bindName(r.bind)}, "_")
}

func bindName(bind bindReq) string {
	switch bind {
	case bindNone:
		return "none"
	case bindElsewhere:
		return "elsewhere"
	case bindAmbiguous:
		return "ambiguous"
	default:
		return "any"
	}
}

func mermaidToken(state string) string {
	return strings.ReplaceAll(state, "-", "_")
}
