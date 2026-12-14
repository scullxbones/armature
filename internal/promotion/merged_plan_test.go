package promotion

import (
	"errors"
	"testing"

	"github.com/scullxbones/armature/internal/ops"
	"github.com/stretchr/testify/require"
)

func TestPlanMergedRejectsUnknownAndWrongStatus_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	t.Run("missing", func(t *testing.T) {
		t.Parallel()
		got := PlanMerged(MergedFacts{IssueID: "THIN-NO", Status: ops.StatusDone})
		require.EqualError(t, got.Err, "issue THIN-NO not found")
		require.Equal(t, "stop", mergedAction(got))
	})

	t.Run("open", func(t *testing.T) {
		t.Parallel()
		got := PlanMerged(MergedFacts{IssueID: "THIN-OPEN", Found: true, Status: ops.StatusOpen, Loaded: true})
		require.EqualError(t, got.Err, `issue THIN-OPEN is in status "open"; arm merged requires status=done (transition it to done first)`)
		require.False(t, got.LoadIssue)
	})

	t.Run("in-progress", func(t *testing.T) {
		t.Parallel()
		got := PlanMerged(MergedFacts{IssueID: "THIN-IP", Found: true, Status: "in-progress"})
		require.EqualError(t, got.Err, `issue THIN-IP is in status "in-progress"; arm merged requires status=done (transition it to done first)`)
	})

	t.Run("done loads before the violation gate", func(t *testing.T) {
		t.Parallel()
		got := PlanMerged(MergedFacts{IssueID: "T", Found: true, Status: ops.StatusDone, HasViolations: true})
		require.Equal(t, "load", mergedAction(got))
		require.NoError(t, got.Err)
	})

	t.Run("merged loads before the violation gate", func(t *testing.T) {
		t.Parallel()
		got := PlanMerged(MergedFacts{IssueID: "T", Found: true, Status: ops.StatusMerged, Force: true})
		require.Equal(t, "load", mergedAction(got))
	})
}

func TestPlanMergedViolationGate_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	base := MergedFacts{IssueID: "T", Found: true, Status: ops.StatusDone, Loaded: true}
	verifyErr := errors.New("boom")

	t.Run("needs the hook log", func(t *testing.T) {
		t.Parallel()
		facts := base
		facts.HasViolations = true
		facts.ViolationErr = verifyErr
		got := PlanMerged(facts)
		require.Equal(t, "violations", mergedAction(got))
		require.NoError(t, got.Err)
	})

	t.Run("unreadable hook log", func(t *testing.T) {
		t.Parallel()
		facts := base
		facts.ViolationsChecked = true
		facts.ViolationErr = verifyErr
		facts.HasViolations = true
		got := PlanMerged(facts)
		require.Equal(t, "Error: cannot verify hook log for T: boom\n", got.Stderr)
		require.EqualError(t, got.Err, "issue T cannot be merged: worktree inventory unreadable (use --force to override): boom")
		require.ErrorIs(t, got.Err, verifyErr)
		require.Equal(t, "stop", mergedAction(got))
	})

	t.Run("violations", func(t *testing.T) {
		t.Parallel()
		facts := base
		facts.ViolationsChecked = true
		facts.HasViolations = true
		got := PlanMerged(facts)
		require.Equal(t, "Error: T has violation entries in armature-hook.log\n", got.Stderr)
		require.EqualError(t, got.Err, "issue T cannot be merged: hook log contains violations (use --force to override)")
		require.Equal(t, "stop", mergedAction(got))
	})

	t.Run("clean log continues", func(t *testing.T) {
		t.Parallel()
		facts := base
		facts.ViolationsChecked = true
		got := PlanMerged(facts)
		require.Equal(t, "evaluate", mergedAction(got))
	})

	t.Run("force skips an unread log", func(t *testing.T) {
		t.Parallel()
		facts := base
		facts.Force = true
		facts.HasViolations = true
		facts.ViolationErr = verifyErr
		got := PlanMerged(facts)
		require.Equal(t, "evaluate", mergedAction(got))
		require.Empty(t, got.Stderr)
	})

	t.Run("force skips a recorded violation", func(t *testing.T) {
		t.Parallel()
		facts := base
		facts.Force = true
		facts.ViolationsChecked = true
		facts.HasViolations = true
		facts.ViolationErr = verifyErr
		got := PlanMerged(facts)
		require.Equal(t, "evaluate", mergedAction(got))
	})
}

func TestPlanMergedAlreadyMerged_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	base := MergedFacts{
		IssueID: "T", Found: true, Status: ops.StatusMerged, Loaded: true, Force: true,
	}

	t.Run("no pr", func(t *testing.T) {
		t.Parallel()
		facts := base
		facts.RecordedPR = "9"
		got := PlanMerged(facts)
		require.Equal(t, "teardown", mergedAction(got))
		require.Equal(t, "T is already merged\n", got.Line)
		require.False(t, got.AppendPR)
	})

	t.Run("same pr", func(t *testing.T) {
		t.Parallel()
		facts := base
		facts.PR = "9"
		facts.RecordedPR = "9"
		got := PlanMerged(facts)
		require.Equal(t, "teardown", mergedAction(got))
		require.Equal(t, "T is already merged (PR #9)\n", got.Line)
	})

	t.Run("new pr", func(t *testing.T) {
		t.Parallel()
		facts := base
		facts.PR = "10"
		facts.RecordedPR = "9"
		got := PlanMerged(facts)
		require.Equal(t, "append-pr", mergedAction(got))
		require.Equal(t, ops.Payload{To: ops.StatusMerged, PR: "10"}, got.Payload)
	})

	t.Run("pr recorded", func(t *testing.T) {
		t.Parallel()
		facts := base
		facts.PR = "10"
		facts.RecordedPR = "9"
		facts.PRAppended = true
		got := PlanMerged(facts)
		require.Equal(t, "teardown", mergedAction(got))
		require.Equal(t, "T is already merged (PR #10)\n", got.Line)
	})
}

func TestPlanMergedPromotePath_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	base := MergedFacts{
		IssueID: "T", PR: "4", Found: true, Status: ops.StatusDone, Loaded: true, Force: true,
	}
	graph := Graph{"T": {Status: ops.StatusDone}}
	opts := PlanOpts{Viewer: "worker-a"}

	t.Run("append check before promote", func(t *testing.T) {
		t.Parallel()
		facts := base
		facts.Evaluated = true
		facts.Result = Result{AppendCheck: true, Promote: true, Kind: KindPromote}
		got := PlanMerged(facts)
		require.Equal(t, "append-check", mergedAction(got))
	})

	t.Run("promote after the check", func(t *testing.T) {
		t.Parallel()
		facts := base
		facts.Evaluated = true
		facts.CheckAppended = true
		facts.Result = Result{AppendCheck: true, Promote: true}
		got := PlanMerged(facts)
		require.Equal(t, "promote", mergedAction(got))
	})

	t.Run("promote without a check", func(t *testing.T) {
		t.Parallel()
		facts := base
		facts.Evaluated = true
		facts.Result = Result{Promote: true}
		got := PlanMerged(facts)
		require.Equal(t, "promote", mergedAction(got))
	})

	t.Run("wrote tears down and marks merged", func(t *testing.T) {
		t.Parallel()
		facts := base
		facts.Evaluated = true
		facts.CheckAppended = true
		facts.PromoteAttempted = true
		facts.PromoteWrote = true
		facts.Result = Result{Promote: true, AppendCheck: true}
		got := PlanMerged(facts)
		require.Equal(t, "teardown", mergedAction(got))
		require.Equal(t, "Marked T as merged (PR #4)\n", got.Line)
	})

	t.Run("wrote without a pr", func(t *testing.T) {
		t.Parallel()
		facts := base
		facts.PR = ""
		facts.Evaluated = true
		facts.PromoteAttempted = true
		facts.PromoteWrote = true
		facts.Result = Result{Promote: true}
		got := PlanMerged(facts)
		require.Equal(t, "Marked T as merged\n", got.Line)
	})

	t.Run("check then refusal", func(t *testing.T) {
		t.Parallel()
		facts := base
		facts.Evaluated = true
		facts.Result = Result{AppendCheck: true, Kind: KindNotDone}
		got := PlanMerged(facts)
		require.Equal(t, "append-check", mergedAction(got))
	})

	t.Run("returns the check error", func(t *testing.T) {
		t.Parallel()
		boom := errors.New("not on target")
		facts := base
		facts.Evaluated = true
		facts.CheckAppended = true
		facts.Graph = graph
		facts.Opts = opts
		facts.Result = Result{Err: boom, Kind: kindNotOnTarget}
		got := PlanMerged(facts)
		require.Equal(t, "stop", mergedAction(got))
		require.ErrorIs(t, got.Err, boom)
	})

	t.Run("synthesizes a refusal when evaluate returned none", func(t *testing.T) {
		t.Parallel()
		facts := base
		facts.Evaluated = true
		facts.Graph = graph
		facts.Opts = opts
		facts.Result = Result{Kind: KindNotDone}
		got := PlanMerged(facts)
		require.Equal(t, "stop", mergedAction(got))
		var promo *Error
		require.ErrorAs(t, got.Err, &promo)
		require.Equal(t, "T", promo.IssueID)
		require.Equal(t, KindNotDone, promo.Kind)
		require.Equal(t, "promotion check did not pass for T", promo.Msg)
		require.Equal(t, graph, promo.Graph)
		require.Equal(t, "worker-a", promo.Opts.Viewer)
	})
}

func TestPlanMergedLostRace_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	base := MergedFacts{
		IssueID: "T", PR: "5", Found: true, Status: ops.StatusDone, Loaded: true, Force: true,
		Evaluated: true, PromoteAttempted: true,
		Result: Result{Promote: true, AppendCheck: true, Kind: KindPromote},
	}
	graph := Graph{"T": {Status: ops.StatusDone}}
	opts := PlanOpts{Viewer: "worker-b"}

	t.Run("load the replay", func(t *testing.T) {
		t.Parallel()
		got := PlanMerged(base)
		require.Equal(t, "load-race", mergedAction(got))
	})

	t.Run("live merged tears down the replayed issue", func(t *testing.T) {
		t.Parallel()
		facts := base
		facts.RaceLoaded = true
		facts.LivePresent = true
		facts.LiveStatus = ops.StatusMerged
		got := PlanMerged(facts)
		require.Equal(t, "teardown-live", mergedAction(got))
		require.Equal(t, "T is already merged (PR #5)\n", got.Line)
		require.False(t, got.Teardown)
	})

	t.Run("live merged without a pr", func(t *testing.T) {
		t.Parallel()
		facts := base
		facts.PR = ""
		facts.RaceLoaded = true
		facts.LivePresent = true
		facts.LiveStatus = ops.StatusMerged
		got := PlanMerged(facts)
		require.Equal(t, "T is already merged\n", got.Line)
	})

	t.Run("live still done rechecks", func(t *testing.T) {
		t.Parallel()
		facts := base
		facts.RaceLoaded = true
		facts.LivePresent = true
		facts.LiveStatus = ops.StatusDone
		got := PlanMerged(facts)
		require.Equal(t, "evaluate-race", mergedAction(got))
	})

	t.Run("absent live rechecks even with a merged status label", func(t *testing.T) {
		t.Parallel()
		facts := base
		facts.RaceLoaded = true
		facts.LiveStatus = ops.StatusMerged
		got := PlanMerged(facts)
		require.Equal(t, "evaluate-race", mergedAction(got))
	})

	t.Run("fresh error is returned as-is", func(t *testing.T) {
		t.Parallel()
		boom := errors.New("fresh")
		facts := base
		facts.RaceLoaded = true
		facts.LivePresent = true
		facts.LiveStatus = ops.StatusDone
		facts.RaceEvaluated = true
		facts.CheckAppended = false
		facts.Result = Result{Err: boom, AppendCheck: true, Promote: true, Kind: KindPromote}
		got := PlanMerged(facts)
		require.Equal(t, "stop", mergedAction(got))
		require.ErrorIs(t, got.Err, boom)
	})

	t.Run("fresh promote still refuses", func(t *testing.T) {
		t.Parallel()
		facts := base
		facts.RaceLoaded = true
		facts.RaceEvaluated = true
		facts.Graph = graph
		facts.Opts = opts
		facts.Result = Result{Promote: true, AppendCheck: true, Kind: KindPromote}
		got := PlanMerged(facts)
		require.Equal(t, "stop", mergedAction(got))
		var promo *Error
		require.ErrorAs(t, got.Err, &promo)
		require.Equal(t, KindPromote, promo.Kind)
		require.Equal(t, "promotion check did not pass for T", promo.Msg)
		require.Equal(t, graph, promo.Graph)
		require.Equal(t, "worker-b", promo.Opts.Viewer)
		require.False(t, got.Promote)
		require.False(t, got.AppendCheck)
	})
}

func mergedAction(p MergedPlan) string {
	n := 0
	name := ""
	set := func(ok bool, action string) {
		if ok {
			n++
			name = action
		}
	}
	set(p.LoadIssue, "load")
	set(p.CheckViolations, "violations")
	set(p.Evaluate, "evaluate")
	set(p.AppendCheck, "append-check")
	set(p.AppendPR, "append-pr")
	set(p.Promote, "promote")
	set(p.LoadRace, "load-race")
	set(p.EvaluateRace, "evaluate-race")
	set(p.Teardown, "teardown")
	set(p.TeardownLive, "teardown-live")
	if n == 0 {
		return "stop"
	}
	if n != 1 {
		return "many:" + name
	}
	return name
}
