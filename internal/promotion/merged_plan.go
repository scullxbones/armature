package promotion

import (
	"fmt"

	"github.com/scullxbones/armature/internal/ops"
)

// mergedFacts is the state the arm merged shell has already loaded.
// Zero observation fields mean that load has not happened yet. The shell
// records each observation, calls planMerged, and performs the one effect
// the plan names.
type mergedFacts struct {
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

	// Promotion check. Evaluated is false until evaluate has returned.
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

// mergedPlan is the next effect for arm merged. At most one action flag is set.
// When none are set, the shell tears down what the plan names, prints Line, and returns Err.
type mergedPlan struct {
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

// MergedShell is the I/O arm merged performs between planner steps.
type MergedShell interface {
	LoadIssue() (recordedPR string, err error)
	Violations() (has bool, err error)
	Prepare() (result Result, graph Graph, opts PlanOpts, err error)
	AppendCheck(payload ops.Payload) error
	AppendPR(payload ops.Payload) error
	Promote() (wrote bool, err error)
	Reload() (present bool, status string, err error)
	Reevaluate() (Result, error)
	Teardown() error
	TeardownLive() error
	Stderr(string)
	Stdout(string)
}

// RunMerged walks planMerged until the shell finishes or a step fails.
func RunMerged(issueID, pr string, force, found bool, status string, sh MergedShell) error {
	f := mergedFacts{IssueID: issueID, PR: pr, Force: force, Found: found, Status: status}
	for {
		plan := planMerged(f)
		if plan.Stderr != "" {
			sh.Stderr(plan.Stderr)
		}
		switch {
		case plan.LoadIssue:
			recorded, err := sh.LoadIssue()
			if err != nil {
				return err
			}
			f.Loaded = true
			f.RecordedPR = recorded
		case plan.CheckViolations:
			has, err := sh.Violations()
			f.ViolationsChecked = true
			f.HasViolations = has
			f.ViolationErr = err
		case plan.Evaluate:
			res, graph, opts, err := sh.Prepare()
			if err != nil {
				return err
			}
			f.Graph = graph
			f.Opts = opts
			f.Result = res
			f.Evaluated = true
		case plan.AppendCheck:
			if err := sh.AppendCheck(f.Result.CheckPayload); err != nil {
				return err
			}
			f.CheckAppended = true
		case plan.AppendPR:
			if err := sh.AppendPR(plan.Payload); err != nil {
				return err
			}
			f.PRAppended = true
		case plan.Promote:
			wrote, err := sh.Promote()
			if err != nil {
				return err
			}
			f.PromoteAttempted = true
			f.PromoteWrote = wrote
		case plan.LoadRace:
			present, liveStatus, err := sh.Reload()
			if err != nil {
				return err
			}
			f.RaceLoaded = true
			f.LivePresent = present
			f.LiveStatus = liveStatus
		case plan.EvaluateRace:
			res, err := sh.Reevaluate()
			if err != nil {
				return err
			}
			f.Result = res
			f.RaceEvaluated = true
		default:
			if plan.Teardown {
				if err := sh.Teardown(); err != nil {
					return err
				}
			}
			if plan.TeardownLive {
				if err := sh.TeardownLive(); err != nil {
					return err
				}
			}
			if plan.Line != "" {
				sh.Stdout(plan.Line)
			}
			return plan.Err
		}
	}
}

// planMerged decides the next arm merged effect from facts the shell has loaded.
// It does not read git, the clock, or the filesystem.
func planMerged(f mergedFacts) mergedPlan {
	if plan, stop := planPreconditions(f); stop {
		return plan
	}
	if f.Status == ops.StatusMerged {
		return planAlreadyMerged(f)
	}
	return planPromote(f)
}

func planPreconditions(f mergedFacts) (mergedPlan, bool) {
	if !f.Found {
		return mergedPlan{Err: fmt.Errorf("issue %s not found", f.IssueID)}, true
	}
	if f.Status != ops.StatusDone && f.Status != ops.StatusMerged {
		return mergedPlan{Err: fmt.Errorf("issue %s is in status %q; arm merged requires status=done (transition it to done first)", f.IssueID, f.Status)}, true
	}
	if !f.Loaded {
		return mergedPlan{LoadIssue: true}, true
	}
	if !f.Force && !f.ViolationsChecked {
		return mergedPlan{CheckViolations: true}, true
	}
	if !f.Force && f.ViolationErr != nil {
		return mergedPlan{
			Stderr: fmt.Sprintf("Error: cannot verify hook log for %s: %v\n", f.IssueID, f.ViolationErr),
			Err:    fmt.Errorf("issue %s cannot be merged: worktree inventory unreadable (use --force to override): %w", f.IssueID, f.ViolationErr),
		}, true
	}
	if !f.Force && f.HasViolations {
		return mergedPlan{
			Stderr: fmt.Sprintf("Error: %s has violation entries in armature-hook.log\n", f.IssueID),
			Err:    fmt.Errorf("issue %s cannot be merged: hook log contains violations (use --force to override)", f.IssueID),
		}, true
	}
	return mergedPlan{}, false
}

func planAlreadyMerged(f mergedFacts) mergedPlan {
	if f.PR != "" && f.RecordedPR != f.PR && !f.PRAppended {
		return mergedPlan{
			AppendPR: true,
			Payload:  ops.Payload{To: ops.StatusMerged, PR: f.PR},
		}
	}
	return mergedPlan{Teardown: true, Line: alreadyMergedLine(f.IssueID, f.PR)}
}

func planPromote(f mergedFacts) mergedPlan {
	if f.PromoteAttempted && !f.PromoteWrote {
		return planRace(f)
	}
	if !f.Evaluated {
		return mergedPlan{Evaluate: true}
	}
	if f.Result.AppendCheck && !f.CheckAppended {
		return mergedPlan{AppendCheck: true}
	}
	if !f.Result.Promote {
		return planRefusal(f)
	}
	if !f.PromoteAttempted {
		return mergedPlan{Promote: true}
	}
	return mergedPlan{Teardown: true, Line: mergedLine(f.IssueID, f.PR)}
}

func planRace(f mergedFacts) mergedPlan {
	if !f.RaceLoaded {
		return mergedPlan{LoadRace: true}
	}
	if f.LivePresent && f.LiveStatus == ops.StatusMerged {
		return mergedPlan{TeardownLive: true, Line: alreadyMergedLine(f.IssueID, f.PR)}
	}
	if !f.RaceEvaluated {
		return mergedPlan{EvaluateRace: true}
	}
	return planRefusal(f)
}

func planRefusal(f mergedFacts) mergedPlan {
	if f.Result.err != nil {
		return mergedPlan{Err: f.Result.err}
	}
	return mergedPlan{Err: &Error{
		issueID: f.IssueID,
		kind:    f.Result.Kind,
		msg:     "promotion check did not pass for " + f.IssueID,
		graph:   f.Graph,
		opts:    f.Opts,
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
