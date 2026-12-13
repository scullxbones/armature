package promotion

import (
	"fmt"

	"github.com/scullxbones/armature/internal/ops"
)

// MergedFacts is the state the arm merged shell has already loaded.
// Zero observation fields mean that load has not happened yet. The shell
// records each observation, calls PlanMerged, and performs the one effect
// the plan names.
type MergedFacts struct {
	IssueID string
	PR      string
	Force   bool
	Found   bool
	Status  string

	// RecordedPR is the PR on the loaded issue. Loaded is false until that read succeeds.
	RecordedPR string
	Loaded     bool

	// Violation gate. ViolationsChecked is false until the shell has read the hook log.
	ViolationsChecked bool
	HasViolations     bool
	ViolationErr      error

	// Promotion check. Evaluated is false until Evaluate has returned.
	Evaluated bool
	Result    Result
	Graph     Graph
	Opts      PlanOpts

	// Progress after an effect succeeds. The shell sets these so the next plan advances.
	CheckAppended    bool
	PromoteAttempted bool
	PromoteWrote     bool
	PRAppended       bool
	RaceLoaded       bool
	LivePresent      bool
	LiveStatus       string
	RaceEvaluated    bool
}

// MergedPlan is the next effect for arm merged. At most one action flag is set.
// When none are set, the shell tears down what the plan names, prints Line, and returns Err.
type MergedPlan struct {
	LoadIssue       bool
	CheckViolations bool
	Evaluate        bool
	AppendCheck     bool
	AppendPR        bool
	Payload         ops.Payload
	Promote         bool
	LoadRace        bool
	EvaluateRace    bool
	Teardown        bool
	TeardownLive    bool
	Stderr          string
	Line            string
	Err             error
}

// PlanMerged decides the next arm merged effect from facts the shell has loaded.
// It does not read git, the clock, or the filesystem.
func PlanMerged(f MergedFacts) MergedPlan {
	if plan, stop := planPreconditions(f); stop {
		return plan
	}
	if f.Status == ops.StatusMerged {
		return planAlreadyMerged(f)
	}
	return planPromote(f)
}

func planPreconditions(f MergedFacts) (MergedPlan, bool) {
	if !f.Found {
		return MergedPlan{Err: fmt.Errorf("issue %s not found", f.IssueID)}, true
	}
	if f.Status != ops.StatusDone && f.Status != ops.StatusMerged {
		return MergedPlan{Err: fmt.Errorf("issue %s is in status %q; arm merged requires status=done (transition it to done first)", f.IssueID, f.Status)}, true
	}
	if !f.Loaded {
		return MergedPlan{LoadIssue: true}, true
	}
	if !f.Force && !f.ViolationsChecked {
		return MergedPlan{CheckViolations: true}, true
	}
	if !f.Force && f.ViolationErr != nil {
		return MergedPlan{
			Stderr: fmt.Sprintf("Error: cannot verify hook log for %s: %v\n", f.IssueID, f.ViolationErr),
			Err:    fmt.Errorf("issue %s cannot be merged: worktree inventory unreadable (use --force to override): %w", f.IssueID, f.ViolationErr),
		}, true
	}
	if !f.Force && f.HasViolations {
		return MergedPlan{
			Stderr: fmt.Sprintf("Error: %s has violation entries in armature-hook.log\n", f.IssueID),
			Err:    fmt.Errorf("issue %s cannot be merged: hook log contains violations (use --force to override)", f.IssueID),
		}, true
	}
	return MergedPlan{}, false
}

func planAlreadyMerged(f MergedFacts) MergedPlan {
	if f.PR != "" && f.RecordedPR != f.PR && !f.PRAppended {
		return MergedPlan{
			AppendPR: true,
			Payload:  ops.Payload{To: ops.StatusMerged, PR: f.PR},
		}
	}
	return MergedPlan{Teardown: true, Line: alreadyMergedLine(f.IssueID, f.PR)}
}

func planPromote(f MergedFacts) MergedPlan {
	if f.PromoteAttempted && !f.PromoteWrote {
		return planRace(f)
	}
	if !f.Evaluated {
		return MergedPlan{Evaluate: true}
	}
	if f.Result.AppendCheck && !f.CheckAppended {
		return MergedPlan{AppendCheck: true}
	}
	if !f.Result.Promote {
		return planRefusal(f)
	}
	if !f.PromoteAttempted {
		return MergedPlan{Promote: true}
	}
	return MergedPlan{Teardown: true, Line: mergedLine(f.IssueID, f.PR)}
}

func planRace(f MergedFacts) MergedPlan {
	if !f.RaceLoaded {
		return MergedPlan{LoadRace: true}
	}
	if f.LivePresent && f.LiveStatus == ops.StatusMerged {
		return MergedPlan{TeardownLive: true, Line: alreadyMergedLine(f.IssueID, f.PR)}
	}
	if !f.RaceEvaluated {
		return MergedPlan{EvaluateRace: true}
	}
	return planRefusal(f)
}

func planRefusal(f MergedFacts) MergedPlan {
	if f.Result.Err != nil {
		return MergedPlan{Err: f.Result.Err}
	}
	return MergedPlan{Err: &Error{
		IssueID: f.IssueID,
		Kind:    f.Result.Kind,
		Msg:     "promotion check did not pass for " + f.IssueID,
		Graph:   f.Graph,
		Opts:    f.Opts,
	}}
}

func mergedLine(issueID, pr string) string {
	if pr == "" {
		return fmt.Sprintf("Marked %s as merged\n", issueID)
	}
	return fmt.Sprintf("Marked %s as merged (PR #%s)\n", issueID, pr)
}

func alreadyMergedLine(issueID, pr string) string {
	if pr == "" {
		return fmt.Sprintf("%s is already merged\n", issueID)
	}
	return fmt.Sprintf("%s is already merged (PR #%s)\n", issueID, pr)
}
