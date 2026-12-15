package ops

import (
	"errors"
	"fmt"
)

// MergedTransitionError is the refusal of `arm transition --to merged`.
// The shell maps Cause and NextAction into the command failure envelope.
type MergedTransitionError struct{}

func (MergedTransitionError) Error() string {
	return "arm transition --to merged is refused"
}

func (MergedTransitionError) Cause() string {
	return "arm transition --to merged is refused; use arm merged --issue to promote a done leaf"
}

func (MergedTransitionError) NextAction(issueID string) string {
	return "arm merged --issue " + issueID
}

// DeliverySnapshotAbsent is a done transition with no base/tip and no bound worktree.
// The shell maps it to the delivery missing-snapshot failure.
type DeliverySnapshotAbsent struct {
	IssueID string
}

func (e *DeliverySnapshotAbsent) Error() string {
	return fmt.Sprintf("done requires a delivery snapshot for %s", e.IssueID)
}

// transitionLive is the replayed issue fields the transition decision reads.
type transitionLive struct {
	Status            string
	Outcome           string
	Branch            string
	PR                string
	Base              string
	Tip               string
	IntegrationBranch string
}

// transitionFacts is the flag set plus the state the shell has already loaded.
// Zero WorktreeFound means the lookup did not find a bound worktree.
type transitionFacts struct {
	IssueID            string
	To                 string
	Outcome            string
	Branch             string
	PR                 string
	Base               string
	Tip                string
	Force              bool
	SkipDeliveryGate   bool
	IntegrationDefault string

	ReplayErr error
	Live      *transitionLive
	Ops       []Op

	IndexStatus string
	IndexHit    bool
	IndexParent string

	WorktreeErr   error
	WorktreeFound bool

	BranchKnown   bool
	CurrentBranch string
	Uncited       bool
}

// transitionPlan is the opaque decision planTransition returns.
// The shell passes it to applyTransition and does not read its fields.
type transitionPlan struct {
	payload         Payload
	fromStatus      string
	gateOwner       bool
	noOp            bool
	amendment       bool
	runDeliveryGate bool
	recordSnapshot  bool
	warnParent      bool
	uncitedWarning  string
	human           string
}

// transitionIndexEntry is the parent-warning view of one index row.
type transitionIndexEntry struct {
	Status   string
	Parent   string
	Children []string
}

// rejectTransitionTarget reports flag refusals that do not need loaded state.
// Merged is refused before the target set is consulted, and an empty --to is
// refused before an invalid-status report. --skip-delivery-gate is only
// meaningful on the way to done.
func rejectTransitionTarget(to string, skipDeliveryGate bool) error {
	if to == StatusMerged {
		return MergedTransitionError{}
	}
	if to == "" {
		return errors.New(`required flag(s) "to" not set`)
	}
	if !validTransitionTargets()[to] {
		return fmt.Errorf("invalid status %q: valid values are %v", to, transitionTargetNames())
	}
	if skipDeliveryGate && to != StatusDone {
		return errors.New("--skip-delivery-gate is only valid with --to done")
	}
	return nil
}

func transitionTargetNames() []string {
	return []string{
		StatusBlocked,
		StatusCancelled,
		StatusDone,
		StatusInProgress,
		StatusMerged,
		StatusOpen,
	}
}

// transitionNeedsWorktree reports that a done transition still has an empty
// base or tip after seeding, so the shell must look up the bound worktree
// before planning. An earlier flag or replay refusal does not need the lookup.
func transitionNeedsWorktree(facts transitionFacts) bool {
	if facts.To != StatusDone {
		return false
	}
	_, err := seededDonePayload(facts)
	return errors.Is(err, errNeedBoundWorktree)
}

// transitionNeedsBranchGuard reports that the shell must read the current
// branch. Identical retries and --force skip the protected-branch refusal.
func transitionNeedsBranchGuard(facts transitionFacts) bool {
	if facts.To != StatusDone || facts.Force {
		return false
	}
	payload, _, err := resolvePayload(facts)
	if err != nil {
		return false
	}
	return !identicalPayload(facts, payload)
}

// transitionNeedsUncitedWarning reports that the shell must read citation
// state. A protected branch fails before the warning is considered.
func transitionNeedsUncitedWarning(facts transitionFacts) bool {
	if !transitionNeedsBranchGuard(facts) {
		return false
	}
	return !onProtectedBranch(facts)
}

// planTransition decides the transition. Call rejectTransitionTarget before
// loading state; planTransition repeats it so a caller cannot skip the refusals.
func planTransition(facts transitionFacts) (transitionPlan, error) {
	if err := rejectTransitionTarget(facts.To, facts.SkipDeliveryGate); err != nil {
		return transitionPlan{}, err
	}
	if err := refuseIllegalMove(facts); err != nil {
		return transitionPlan{}, err
	}
	payload, amendment, err := resolvePayload(facts)
	if err != nil {
		return transitionPlan{}, err
	}
	from := observedStatus(facts)
	if identicalPayload(facts, payload) {
		return finishPlan(facts, payload, from, false, true), nil
	}
	if facts.To == StatusDone && !facts.Force && onProtectedBranch(facts) {
		return transitionPlan{}, protectedBranchError(facts.CurrentBranch)
	}
	return finishPlan(facts, payload, from, amendment, false), nil
}

type indexLookup func(id string) (status, parent string, children []string, ok bool)

// parentStoryWarning is the stderr notice when every sibling of issueID is
// done and the parent is still in progress. A missing current or parent row
// is an error the shell prints as a warning without failing the transition.
func parentStoryWarning(issueID string, index map[string]transitionIndexEntry) (string, error) {
	return storyWarning(issueID, func(id string) (string, string, []string, bool) {
		entry, ok := index[id]
		if !ok {
			return "", "", nil, false
		}
		return entry.Status, entry.Parent, entry.Children, true
	})
}

func storyWarning(issueID string, index indexLookup) (string, error) {
	if index == nil {
		return "", fmt.Errorf("current issue not found in index: %s", issueID)
	}
	_, parent, _, ok := index(issueID)
	if !ok {
		return "", fmt.Errorf("current issue not found in index: %s", issueID)
	}
	if parent == "" {
		return "", nil
	}
	parentStatus, _, children, found := index(parent)
	if !found {
		return "", fmt.Errorf("parent issue not found: %s", parent)
	}
	if parentStatus != StatusInProgress {
		return "", nil
	}
	allDone := true
	for _, id := range children {
		if id == issueID {
			continue
		}
		sibStatus, _, _, sibOK := index(id)
		if !sibOK {
			continue
		}
		if sibStatus != StatusDone {
			allDone = false
		}
	}
	if !allDone {
		return "", nil
	}
	return fmt.Sprintf("\n"+
		"WARNING: All tasks under %s are done but the story is still in-progress.\n"+
		"Run: arm transition %s --to done --outcome \"...\"\n\n",
		parent, parent), nil
}

var errNeedBoundWorktree = errors.New("bound worktree needed")

func noOpTransitionLine() string {
	return "no-op: identical payload, nothing appended\n"
}

func transitionOutcomeHuman(issueID, to string, amendment bool) string {
	if amendment {
		return fmt.Sprintf("%s → %s (amendment)\n", issueID, to)
	}
	return fmt.Sprintf("%s → %s\n", issueID, to)
}

func uncitedWarning(issueID string) string {
	return fmt.Sprintf("WARNING: issue %s has no source citation.\n"+
		"Run 'arm sources link --issue %s --source-id <UUID>' to link to a source document,\n"+
		"or 'arm sources accept-citation --issue %s --rationale \"...\"' to accept a citation.\n"+
		"Use --force to suppress this warning.\n",
		issueID, issueID, issueID)
}

func protectedBranchError(branch string) error {
	return fmt.Errorf("cannot transition to done while on %s branch: create a feature branch and open a PR\nUse --force to override", branch)
}

func onProtectedBranch(facts transitionFacts) bool {
	if !facts.BranchKnown {
		return false
	}
	return facts.CurrentBranch == "main" || facts.CurrentBranch == "master"
}

func refuseIllegalMove(facts transitionFacts) error {
	if facts.Live == nil || TransitionMove(facts.Live.Status, facts.To) {
		return nil
	}
	return fmt.Errorf("cannot transition %s from %q to %q", facts.IssueID, facts.Live.Status, facts.To)
}

func observedStatus(facts transitionFacts) string {
	if facts.ReplayErr == nil && facts.Live != nil {
		return facts.Live.Status
	}
	return facts.IndexStatus
}

func sameStatusAmendment(facts transitionFacts) bool {
	return facts.ReplayErr == nil && facts.Live != nil && facts.Live.Status == facts.To
}

func basePayload(facts transitionFacts) Payload {
	return Payload{
		To:                  facts.To,
		Outcome:             facts.Outcome,
		Branch:              facts.Branch,
		PR:                  facts.PR,
		SkippedDeliveryGate: facts.SkipDeliveryGate,
	}
}

func seedDonePayload(payload *Payload, live *transitionLive, sameStatus bool) {
	if !sameStatus {
		return
	}
	if payload.Base == "" && payload.Tip == "" && live.Base != "" && live.Tip != "" {
		payload.Base = live.Base
		payload.Tip = live.Tip
	}
	if payload.Branch == "" {
		payload.Branch = live.Branch
	}
	if payload.IntegrationBranch == "" {
		payload.IntegrationBranch = live.IntegrationBranch
	}
}

// seededDonePayload builds the done payload after flag checks and seeding.
// errNeedBoundWorktree means base or tip is still empty.
func seededDonePayload(facts transitionFacts) (Payload, error) {
	if facts.Live == nil {
		if facts.ReplayErr != nil {
			return Payload{}, facts.ReplayErr
		}
		return Payload{}, fmt.Errorf("issue %s not found", facts.IssueID)
	}
	if (facts.Base == "") != (facts.Tip == "") {
		return Payload{}, fmt.Errorf(`required flag(s) "base" and "tip" must be set together`)
	}
	payload := basePayload(facts)
	payload.Base = facts.Base
	payload.Tip = facts.Tip
	seedDonePayload(&payload, facts.Live, sameStatusAmendment(facts))
	if payload.IntegrationBranch == "" {
		payload.IntegrationBranch = facts.IntegrationDefault
	}
	if snapshotRangeMissing(payload.Base, payload.Tip) {
		return payload, errNeedBoundWorktree
	}
	return payload, nil
}

func snapshotRangeMissing(base, tip string) bool {
	return base == "" || tip == ""
}

func resolvePayload(facts transitionFacts) (Payload, bool, error) {
	amendment := sameStatusAmendment(facts)
	if facts.To != StatusDone {
		return basePayload(facts), amendment, nil
	}
	payload, err := seededDonePayload(facts)
	if err == nil {
		return payload, amendment, nil
	}
	if !errors.Is(err, errNeedBoundWorktree) {
		return Payload{}, amendment, err
	}
	if facts.WorktreeErr != nil {
		return Payload{}, amendment, facts.WorktreeErr
	}
	if !facts.WorktreeFound {
		return Payload{}, amendment, &DeliverySnapshotAbsent{IssueID: facts.IssueID}
	}
	return payload, amendment, nil
}

func identicalPayload(facts transitionFacts, payload Payload) bool {
	if facts.ReplayErr != nil || facts.Live == nil {
		return false
	}
	return IdenticalTransition(facts.Ops, facts.IssueID, facts.Live.Status, facts.Live.Outcome, facts.Live.Branch, facts.Live.PR, payload)
}

func finishPlan(facts transitionFacts, payload Payload, from string, amendment, noop bool) transitionPlan {
	plan := transitionPlan{
		payload:    payload,
		fromStatus: from,
		gateOwner:  from == StatusClaimed || from == StatusInProgress,
		noOp:       noop,
	}
	if noop {
		plan.human = noOpTransitionLine()
		return plan
	}
	plan.amendment = amendment
	plan.human = transitionOutcomeHuman(facts.IssueID, facts.To, amendment)
	if facts.To == StatusDone {
		plan.runDeliveryGate = !facts.SkipDeliveryGate
		plan.recordSnapshot = true
		plan.warnParent = facts.IndexHit && facts.IndexParent != ""
		if !facts.Force && facts.Uncited {
			plan.uncitedWarning = uncitedWarning(facts.IssueID)
		}
	}
	return plan
}
