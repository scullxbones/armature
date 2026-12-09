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

// TransitionLive is the replayed issue fields the transition decision reads.
type TransitionLive struct {
	Status            string
	Outcome           string
	Branch            string
	PR                string
	Base              string
	Tip               string
	IntegrationBranch string
}

// TransitionFacts is the flag set plus the state the shell has already loaded.
// Zero WorktreeFound means the lookup did not find a bound worktree.
type TransitionFacts struct {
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
	Live      *TransitionLive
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

// TransitionPlan is the state change and the messages for one transition.
// The shell performs the effects the flags name and prints Human.
type TransitionPlan struct {
	Payload         Payload
	FromStatus      string
	GateOwner       bool
	NoOp            bool
	Amendment       bool
	RunDeliveryGate bool
	RecordSnapshot  bool
	WarnParent      bool
	UncitedWarning  string
	Human           string
}

// TransitionIndexEntry is the parent-warning view of one index row.
type TransitionIndexEntry struct {
	Status   string
	Parent   string
	Children []string
}

// RejectTransitionTarget reports flag refusals that do not need loaded state.
// Merged is refused before the target set is consulted, and an empty --to is
// refused before an invalid-status report. --skip-delivery-gate is only
// meaningful on the way to done.
func RejectTransitionTarget(to string, skipDeliveryGate bool) error {
	if to == StatusMerged {
		return MergedTransitionError{}
	}
	if to == "" {
		return errors.New(`required flag(s) "to" not set`)
	}
	if !ValidTransitionTargets()[to] {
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

// TransitionNeedsWorktree reports that a done transition still has an empty
// base or tip after seeding, so the shell must look up the bound worktree
// before planning. An earlier flag or replay refusal does not need the lookup.
func TransitionNeedsWorktree(facts TransitionFacts) bool {
	if facts.To != StatusDone {
		return false
	}
	_, err := seededDonePayload(facts)
	return errors.Is(err, errNeedBoundWorktree)
}

// TransitionNeedsBranchGuard reports that the shell must read the current
// branch. Identical retries and --force skip the protected-branch refusal.
func TransitionNeedsBranchGuard(facts TransitionFacts) bool {
	if facts.To != StatusDone || facts.Force {
		return false
	}
	payload, _, err := resolvePayload(facts)
	if err != nil {
		return false
	}
	return !identicalPayload(facts, payload)
}

// TransitionNeedsUncitedWarning reports that the shell must read citation
// state. A protected branch fails before the warning is considered.
func TransitionNeedsUncitedWarning(facts TransitionFacts) bool {
	if !TransitionNeedsBranchGuard(facts) {
		return false
	}
	return !onProtectedBranch(facts)
}

// PlanTransition decides the transition. Call RejectTransitionTarget before
// loading state; PlanTransition repeats it so a caller cannot skip the refusals.
func PlanTransition(facts TransitionFacts) (TransitionPlan, error) {
	if err := RejectTransitionTarget(facts.To, facts.SkipDeliveryGate); err != nil {
		return TransitionPlan{}, err
	}
	payload, amendment, err := resolvePayload(facts)
	if err != nil {
		return TransitionPlan{}, err
	}
	from := observedStatus(facts)
	if identicalPayload(facts, payload) {
		return finishPlan(facts, payload, from, false, true), nil
	}
	if facts.To == StatusDone && !facts.Force && onProtectedBranch(facts) {
		return TransitionPlan{}, protectedBranchError(facts.CurrentBranch)
	}
	return finishPlan(facts, payload, from, amendment, false), nil
}

// ParentStoryWarning is the stderr notice when every sibling of issueID is
// done and the parent is still in progress. A missing current or parent row
// is an error the shell prints as a warning without failing the transition.
func ParentStoryWarning(issueID string, index map[string]TransitionIndexEntry) (string, error) {
	entry, ok := index[issueID]
	if !ok {
		return "", fmt.Errorf("current issue not found in index: %s", issueID)
	}
	if entry.Parent == "" {
		return "", nil
	}
	parent, found := index[entry.Parent]
	if !found {
		return "", fmt.Errorf("parent issue not found: %s", entry.Parent)
	}
	if parent.Status != StatusInProgress {
		return "", nil
	}
	allDone := true
	for _, id := range parent.Children {
		if id == issueID {
			continue
		}
		sib, ok := index[id]
		if !ok {
			continue
		}
		if sib.Status != StatusDone {
			allDone = false
		}
	}
	if !allDone {
		return "", nil
	}
	return fmt.Sprintf("\n"+
		"WARNING: All tasks under %s are done but the story is still in-progress.\n"+
		"Run: arm transition %s --to done --outcome \"...\"\n\n",
		entry.Parent, entry.Parent), nil
}

var errNeedBoundWorktree = errors.New("bound worktree needed")

// NoOpTransitionLine is the stdout line for an identical transition.
func NoOpTransitionLine() string {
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

func onProtectedBranch(facts TransitionFacts) bool {
	if !facts.BranchKnown {
		return false
	}
	return facts.CurrentBranch == "main" || facts.CurrentBranch == "master"
}

func observedStatus(facts TransitionFacts) string {
	if facts.ReplayErr == nil && facts.Live != nil {
		return facts.Live.Status
	}
	return facts.IndexStatus
}

func sameStatusAmendment(facts TransitionFacts) bool {
	return facts.ReplayErr == nil && facts.Live != nil && facts.Live.Status == facts.To
}

func basePayload(facts TransitionFacts) Payload {
	return Payload{
		To:                  facts.To,
		Outcome:             facts.Outcome,
		Branch:              facts.Branch,
		PR:                  facts.PR,
		SkippedDeliveryGate: facts.SkipDeliveryGate,
	}
}

func seedDonePayload(payload *Payload, live *TransitionLive, sameStatus bool) {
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
func seededDonePayload(facts TransitionFacts) (Payload, error) {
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

func resolvePayload(facts TransitionFacts) (Payload, bool, error) {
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

func identicalPayload(facts TransitionFacts, payload Payload) bool {
	if facts.ReplayErr != nil || facts.Live == nil {
		return false
	}
	return IdenticalTransition(facts.Ops, facts.IssueID, facts.Live.Status, facts.Live.Outcome, facts.Live.Branch, facts.Live.PR, payload)
}

func finishPlan(facts TransitionFacts, payload Payload, from string, amendment, noop bool) TransitionPlan {
	plan := TransitionPlan{
		Payload:    payload,
		FromStatus: from,
		GateOwner:  from == StatusClaimed || from == StatusInProgress,
		NoOp:       noop,
	}
	if noop {
		plan.Human = NoOpTransitionLine()
		return plan
	}
	plan.Amendment = amendment
	plan.Human = transitionOutcomeHuman(facts.IssueID, facts.To, amendment)
	if facts.To == StatusDone {
		plan.RunDeliveryGate = !facts.SkipDeliveryGate
		plan.RecordSnapshot = true
		plan.WarnParent = facts.IndexHit && facts.IndexParent != ""
		if !facts.Force && facts.Uncited {
			plan.UncitedWarning = uncitedWarning(facts.IssueID)
		}
	}
	return plan
}
