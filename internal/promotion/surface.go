package promotion

import (
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/ports"
)

// Evaluate matches a recorded delivery on the integration branch.
func Evaluate(git ports.Git, issue IssueFacts, prior []ops.Op, integration, pr string, graph Graph, opts PlanOpts) Result {
	return evaluate(git, input{
		Issue:       issue,
		PriorOps:    prior,
		Integration: integration,
		PR:          pr,
		Graph:       graph,
		Opts:        opts,
	})
}

// NotDone is the sync classification for an issue that is no longer done.
func NotDone(id string) Result {
	return Result{issueID: id, Kind: kindNotDone}
}

// NotLeafResult is the sync classification for a non-leaf, with the first remediation.
func NotLeafResult(id string, graph Graph, opts PlanOpts) Result {
	return Result{issueID: id, Kind: kindNotLeaf, Recovery: firstRemediation(Actions(id, graph, opts))}
}

// Actions is the rendered next-action list for one issue.
func Actions(id string, graph Graph, opts PlanOpts) []string {
	return remediationsPlan(id, graph, opts).RenderNextActions()
}

// Choices is each exclusive repair option as runnable argv, in order.
func Choices(id string, graph Graph, opts PlanOpts) [][]string {
	p := remediationsPlan(id, graph, opts)
	out := make([][]string, len(p.Alternatives))
	for i, alt := range p.Alternatives {
		out[i] = alt.RunnableCommands()
	}
	return out
}

// FollowUp is one step after the exclusive repair choice.
type FollowUp struct {
	Kind string
	Argv string
	Help string
}

// FollowUps is the post-choice steps (filled delivery record, required assessment).
func FollowUps(id string, graph Graph, opts PlanOpts) []FollowUp {
	p := remediationsPlan(id, graph, opts)
	out := make([]FollowUp, len(p.MoreSteps))
	for i, step := range p.MoreSteps {
		out[i] = FollowUp{Kind: string(step.Kind), Argv: step.Argv, Help: step.Help}
	}
	return out
}

// ClaimRefusal is the next-action list when id sits under a merged ancestor.
// It is nil when a claim is allowed.
func ClaimRefusal(id string, graph Graph, opts PlanOpts) []string {
	if !wouldViolateTreeConsistency(id, graph) {
		return nil
	}
	acts := Actions(id, graph, opts)
	if len(acts) == 0 {
		return []string{treeRepairGuidance, "arm doctor"}
	}
	return acts
}

// CheckReady verifies R2/R3/R4 for the requested scopes at head.
// history is the promotion-stop log; armed stops are folded inside.
func CheckReady(
	base, head, actionsRunID string,
	ids []string,
	issues map[string]ReadyIssue,
	evidence []ops.GateEvidence,
	history []ops.PromotionStop,
	graph Graph,
) error {
	return checkReady(readyInput{
		BaseSHA:      base,
		HeadSHA:      head,
		IssueIDs:     ids,
		Issues:       issues,
		GateEvidence: evidence,
		Stops:        activeStops(history),
		Graph:        graph,
		ActionsRunID: actionsRunID,
	})
}

// CoveringStop reports the armed stop whose tree covers any of issueIDs.
func CoveringStop(history []ops.PromotionStop, graph Graph, issueIDs []string) (root, issueID, pr, step, kind string, ok bool) {
	stop := stopCovering(activeStops(history), graph, issueIDs)
	if stop == nil {
		return "", "", "", "", "", false
	}
	return stop.TreeRoot, stop.IssueID, stop.PR, stop.Step, stop.Kind, true
}
