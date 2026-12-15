package ops

import "fmt"

// transitionResult is what the shell prints after applyTransition.
// NoOp selects the identical-payload line. Amendment selects the
// amendment record. Human is the plain-text line, including its newline.
type transitionResult struct {
	To        string
	NoOp      bool
	Amendment bool
	Human     string
}

// applyTransition runs one plan. The function arguments are the effects, and
// applyTransition calls them in order. issueID is the issue a parent warning
// names. index is the parent-warning view of the snapshot. note receives
// stderr text at the moment it is produced. requireOwner runs when the plan
// gates on the published owner, and the same check is the recheck passed into
// publish and appendOp. publish runs only for an identical no-op. pre, gate,
// snapshot, afterIdempotency, and appendOp run only when the plan writes.
// The result is what the shell prints. This function does not read the clock,
// git, the filesystem, or the network.
func applyTransition(
	plan transitionPlan,
	issueID string,
	index indexLookup,
	note func(string),
	requireOwner func() error,
	publish func(recheck func() error) error,
	pre func(from, to string) error,
	gate func() error,
	snapshot func(Payload) (Payload, error),
	afterIdempotency func(),
	appendOp func(Payload, func() error) (bool, error),
) (transitionResult, error) {
	recheck := ownerRecheck(plan, requireOwner)
	if plan.gateOwner {
		if err := requireOwner(); err != nil {
			return transitionResult{}, err
		}
	}
	if plan.noOp {
		return publishNoOp(plan, publish, recheck)
	}
	return commitTransition(plan, issueID, index, note, pre, gate, snapshot, afterIdempotency, appendOp, recheck)
}

func ownerRecheck(plan transitionPlan, require func() error) func() error {
	return func() error {
		if !plan.gateOwner {
			return nil
		}
		return require()
	}
}

func publishNoOp(plan transitionPlan, publish func(func() error) error, recheck func() error) (transitionResult, error) {
	if err := publish(recheck); err != nil {
		return transitionResult{}, err
	}
	return noopResult(plan.payload.To, plan.human), nil
}

func commitTransition(
	plan transitionPlan,
	issueID string,
	index indexLookup,
	note func(string),
	pre func(from, to string) error,
	gate func() error,
	snapshot func(Payload) (Payload, error),
	afterIdempotency func(),
	appendOp func(Payload, func() error) (bool, error),
	recheck func() error,
) (transitionResult, error) {
	noteWarning(note, plan.uncitedWarning)
	if err := pre(plan.fromStatus, plan.payload.To); err != nil {
		return transitionResult{}, err
	}
	if err := runDeliveryGate(plan, gate); err != nil {
		return transitionResult{}, err
	}
	payload, err := recordedPayload(plan, snapshot)
	if err != nil {
		return transitionResult{}, err
	}
	afterIdempotency()
	wrote, err := appendOp(payload, recheck)
	if err != nil {
		return transitionResult{}, err
	}
	if !wrote {
		return noopResult(payload.To, noOpTransitionLine()), nil
	}
	if plan.warnParent {
		noteWarning(note, parentWarning(issueID, index))
	}
	return outcomeResult(payload.To, plan), nil
}

func noteWarning(note func(string), msg string) {
	if msg != "" {
		note(msg)
	}
}

func runDeliveryGate(plan transitionPlan, gate func() error) error {
	if !plan.runDeliveryGate {
		return nil
	}
	return gate()
}

func recordedPayload(plan transitionPlan, snapshot func(Payload) (Payload, error)) (Payload, error) {
	if !plan.recordSnapshot {
		return plan.payload, nil
	}
	return snapshot(plan.payload)
}

func parentWarning(issueID string, index indexLookup) string {
	notice, err := storyWarning(issueID, index)
	if err != nil {
		return fmt.Sprintf("warning: could not check parent story status: %v\n", err)
	}
	return notice
}

func noopResult(to, human string) transitionResult {
	return transitionResult{To: to, NoOp: true, Human: human}
}

func outcomeResult(to string, plan transitionPlan) transitionResult {
	return transitionResult{To: to, Amendment: plan.amendment, Human: plan.human}
}

// RunTransition is the shell entry for arm transition. Flag refusals return
// before prepare. The callbacks are the state and effects this package cannot
// see; it calls them in order. outTo and human are what the shell prints.
// noop selects the identical-payload record. amendment selects the amendment record.
func RunTransition(
	issueID, to, outcome, branch, pr, base, tip string,
	force, skipDeliveryGate bool,
	prepare func() (
		integrationDefault string,
		replayErr error,
		liveOK bool,
		liveStatus, liveOutcome, liveBranch, livePR, liveBase, liveTip, liveIntegration string,
		all []Op,
		indexStatus string,
		indexHit bool,
		indexParent string,
		err error,
	),
	worktree func() (found bool, err error),
	currentBranch func() (name string, known bool),
	uncited func() bool,
	index indexLookup,
	note func(string),
	requireOwner func() error,
	publish func(recheck func() error) error,
	pre func(from, to string) error,
	gate func() error,
	snapshot func(Payload) (Payload, error),
	afterIdempotency func(),
	appendOp func(Payload, func() error) (bool, error),
) (outTo, human string, noop, amendment bool, err error) {
	if err = rejectTransitionTarget(to, skipDeliveryGate); err != nil {
		return "", "", false, false, err
	}
	facts, err := prepareFacts(
		issueID, to, outcome, branch, pr, base, tip, force, skipDeliveryGate, prepare, worktree, currentBranch, uncited,
	)
	if err != nil {
		return "", "", false, false, err
	}
	plan, err := planTransition(facts)
	if err != nil {
		return "", "", false, false, err
	}
	result, err := applyTransition(
		plan, issueID, index, note, requireOwner, publish, pre, gate, snapshot, afterIdempotency, appendOp,
	)
	if err != nil {
		return "", "", false, false, err
	}
	return result.To, result.Human, result.NoOp, result.Amendment, nil
}

func prepareFacts(
	issueID, to, outcome, branch, pr, base, tip string,
	force, skipDeliveryGate bool,
	prepare func() (
		integrationDefault string,
		replayErr error,
		liveOK bool,
		liveStatus, liveOutcome, liveBranch, livePR, liveBase, liveTip, liveIntegration string,
		all []Op,
		indexStatus string,
		indexHit bool,
		indexParent string,
		err error,
	),
	worktree func() (found bool, err error),
	currentBranch func() (name string, known bool),
	uncited func() bool,
) (transitionFacts, error) {
	integrationDefault, replayErr, liveOK, liveStatus, liveOutcome, liveBranch, livePR, liveBase, liveTip, liveIntegration,
		all, indexStatus, indexHit, indexParent, err := prepare()
	if err != nil {
		return transitionFacts{}, err
	}
	facts := transitionFacts{
		IssueID:            issueID,
		To:                 to,
		Outcome:            outcome,
		Branch:             branch,
		PR:                 pr,
		Base:               base,
		Tip:                tip,
		Force:              force,
		SkipDeliveryGate:   skipDeliveryGate,
		IntegrationDefault: integrationDefault,
		ReplayErr:          replayErr,
		Ops:                all,
		IndexStatus:        indexStatus,
		IndexHit:           indexHit,
		IndexParent:        indexParent,
	}
	if liveOK {
		facts.Live = &transitionLive{
			Status:            liveStatus,
			Outcome:           liveOutcome,
			Branch:            liveBranch,
			PR:                livePR,
			Base:              liveBase,
			Tip:               liveTip,
			IntegrationBranch: liveIntegration,
		}
	}
	if transitionNeedsWorktree(facts) {
		found, worktreeErr := worktree()
		facts.WorktreeFound = found
		facts.WorktreeErr = worktreeErr
	}
	if transitionNeedsBranchGuard(facts) {
		name, known := currentBranch()
		facts.BranchKnown = known
		facts.CurrentBranch = name
	}
	if transitionNeedsUncitedWarning(facts) {
		facts.Uncited = uncited()
	}
	return facts, nil
}
