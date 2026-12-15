package ops

import "fmt"

// TransitionResult is what the shell prints after ApplyTransition.
// NoOp selects the identical-payload line. Amendment selects the
// amendment record. Human is the plain-text line, including its newline.
type TransitionResult struct {
	To        string
	NoOp      bool
	Amendment bool
	Human     string
}

// ApplyTransition runs one plan. The function arguments are the effects, and
// ApplyTransition calls them in order. issueID is the issue a parent warning
// names. index is the parent-warning view of the snapshot. note receives
// stderr text at the moment it is produced. requireOwner runs when the plan
// gates on the published owner, and the same check is the recheck passed into
// publish and appendOp. publish runs only for an identical no-op. pre, gate,
// snapshot, afterIdempotency, and appendOp run only when the plan writes.
// The result is what the shell prints. This function does not read the clock,
// git, the filesystem, or the network.
func ApplyTransition(
	plan TransitionPlan,
	issueID string,
	index map[string]TransitionIndexEntry,
	note func(string),
	requireOwner func() error,
	publish func(recheck func() error) error,
	pre func(from, to string) error,
	gate func() error,
	snapshot func(Payload) (Payload, error),
	afterIdempotency func(),
	appendOp func(Payload, func() error) (bool, error),
) (TransitionResult, error) {
	recheck := ownerRecheck(plan, requireOwner)
	if plan.gateOwner {
		if err := requireOwner(); err != nil {
			return TransitionResult{}, err
		}
	}
	if plan.noOp {
		return publishNoOp(plan, publish, recheck)
	}
	return commitTransition(plan, issueID, index, note, pre, gate, snapshot, afterIdempotency, appendOp, recheck)
}

func ownerRecheck(plan TransitionPlan, require func() error) func() error {
	return func() error {
		if !plan.gateOwner {
			return nil
		}
		return require()
	}
}

func publishNoOp(plan TransitionPlan, publish func(func() error) error, recheck func() error) (TransitionResult, error) {
	if err := publish(recheck); err != nil {
		return TransitionResult{}, err
	}
	return noopResult(plan.payload.To, plan.human), nil
}

func commitTransition(
	plan TransitionPlan,
	issueID string,
	index map[string]TransitionIndexEntry,
	note func(string),
	pre func(from, to string) error,
	gate func() error,
	snapshot func(Payload) (Payload, error),
	afterIdempotency func(),
	appendOp func(Payload, func() error) (bool, error),
	recheck func() error,
) (TransitionResult, error) {
	noteWarning(note, plan.uncitedWarning)
	if err := pre(plan.fromStatus, plan.payload.To); err != nil {
		return TransitionResult{}, err
	}
	if err := runDeliveryGate(plan, gate); err != nil {
		return TransitionResult{}, err
	}
	payload, err := recordedPayload(plan, snapshot)
	if err != nil {
		return TransitionResult{}, err
	}
	afterIdempotency()
	wrote, err := appendOp(payload, recheck)
	if err != nil {
		return TransitionResult{}, err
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

func runDeliveryGate(plan TransitionPlan, gate func() error) error {
	if !plan.runDeliveryGate {
		return nil
	}
	return gate()
}

func recordedPayload(plan TransitionPlan, snapshot func(Payload) (Payload, error)) (Payload, error) {
	if !plan.recordSnapshot {
		return plan.payload, nil
	}
	return snapshot(plan.payload)
}

func parentWarning(issueID string, index map[string]TransitionIndexEntry) string {
	notice, err := ParentStoryWarning(issueID, index)
	if err != nil {
		return fmt.Sprintf("warning: could not check parent story status: %v\n", err)
	}
	return notice
}

func noopResult(to, human string) TransitionResult {
	return TransitionResult{To: to, NoOp: true, Human: human}
}

func outcomeResult(to string, plan TransitionPlan) TransitionResult {
	return TransitionResult{To: to, Amendment: plan.amendment, Human: plan.human}
}
