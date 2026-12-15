package ops

import (
	"errors"
	"strings"
	"testing"
)

func TestApplyTransitionNoOp_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	payload := Payload{To: StatusInProgress, Outcome: "Waiting on the upstream review to finish"}
	facts := transitionFacts{
		IssueID: "T-1", To: StatusInProgress, Outcome: payload.Outcome,
		Live: &transitionLive{Status: StatusInProgress, Outcome: payload.Outcome},
		Ops:  []Op{{Type: OpTransition, TargetID: "T-1", Payload: payload}},
	}
	plan, err := planTransition(facts)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	fx := &transitionFX{}
	result, err := applyFX(plan, "T-1", nil, fx)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if !result.NoOp || result.Amendment || result.To != StatusInProgress || result.Human != noOpTransitionLine() {
		t.Fatalf("result: %#v", result)
	}
	if fx.requireCalls != 1 || fx.events[0] != "require" || fx.events[1] != "publish" {
		t.Fatalf("owner gate then publish: calls=%d events=%v", fx.requireCalls, fx.events)
	}
	if len(fx.events) != 2 || len(fx.notes) != 0 {
		t.Fatalf("a no-op does not write: events=%v notes=%v", fx.events, fx.notes)
	}
	if err = fx.recheck(); err != nil || fx.requireCalls != 2 {
		t.Fatalf("publish rechecks the owner: %v calls=%d", err, fx.requireCalls)
	}

	fx = &transitionFX{requireErr: errors.New("not owner")}
	if _, err = applyFX(plan, "T-1", nil, fx); err == nil || err.Error() != "not owner" {
		t.Fatalf("owner refusal: %v", err)
	}
	if len(fx.events) != 1 || fx.events[0] != "require" {
		t.Fatalf("owner refusal stops before publish: %v", fx.events)
	}

	fx = &transitionFX{publishErr: errors.New("publish failed")}
	if _, err = applyFX(plan, "T-1", nil, fx); err == nil || err.Error() != "publish failed" {
		t.Fatalf("publish: %v", err)
	}

	open := transitionPlan{noOp: true, payload: Payload{To: StatusOpen}, human: noOpTransitionLine()}
	fx = &transitionFX{}
	result, err = applyFX(open, "T-1", nil, fx)
	if err != nil || !result.NoOp || result.Human != noOpTransitionLine() || fx.requireCalls != 0 {
		t.Fatalf("open no-op skips the owner gate: %#v %v calls=%d", result, err, fx.requireCalls)
	}
	if err = fx.recheck(); err != nil || fx.requireCalls != 0 {
		t.Fatalf("open recheck does not read the owner: %v calls=%d", err, fx.requireCalls)
	}
}

func TestApplyTransitionWrite_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	plan := transitionPlan{
		payload:         Payload{To: StatusDone, Branch: "old"},
		fromStatus:      StatusInProgress,
		gateOwner:       true,
		runDeliveryGate: true,
		recordSnapshot:  true,
		warnParent:      true,
		uncitedWarning:  "WARNING: uncited\n",
		human:           "T-1 → done\n",
	}
	index := map[string]transitionIndexEntry{
		"T-1":      {Status: StatusInProgress, Parent: "story-01"},
		"story-01": {Status: StatusInProgress, Children: []string{"T-1"}},
	}
	fx := &transitionFX{wrote: true, snap: Payload{To: StatusDone, Branch: "feature", Base: "b", Tip: "t"}}
	result, err := applyFX(plan, "T-1", index, fx)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.NoOp || result.Amendment || result.To != StatusDone || result.Human != "T-1 → done\n" {
		t.Fatalf("result: %#v", result)
	}
	want := []string{"require", "note", "pre", "gate", "snapshot", "after", "append", "note"}
	if strings.Join(fx.events, ",") != strings.Join(want, ",") {
		t.Fatalf("order: %v", fx.events)
	}
	wantNotice, noticeErr := parentStoryWarning("T-1", index)
	if noticeErr != nil || fx.notes[0] != "WARNING: uncited\n" || fx.notes[1] != wantNotice {
		t.Fatalf("notes: %#v err=%v", fx.notes, noticeErr)
	}
	if fx.from != StatusInProgress || fx.to != StatusDone {
		t.Fatalf("pre status: %s -> %s", fx.from, fx.to)
	}
	if fx.gotPayload.Branch != "feature" || fx.gotPayload.Base != "b" {
		t.Fatalf("append uses the snapshot: %#v", fx.gotPayload)
	}
	if err = fx.recheck(); err != nil || fx.requireCalls != 2 {
		t.Fatalf("append rechecks the owner: %v calls=%d", err, fx.requireCalls)
	}

	plan.amendment = true
	plan.human = "T-1 → done (amendment)\n"
	plan.uncitedWarning = ""
	plan.warnParent = false
	plan.runDeliveryGate = false
	plan.recordSnapshot = false
	fx = &transitionFX{wrote: true}
	result, err = applyFX(plan, "T-1", nil, fx)
	if err != nil || result.NoOp || !result.Amendment || result.Human != plan.human || result.To != StatusDone {
		t.Fatalf("amendment: %#v %v", result, err)
	}
	if strings.Join(fx.events, ",") != "require,pre,after,append" {
		t.Fatalf("skipped gate and snapshot: %v", fx.events)
	}
	if len(fx.notes) != 0 || fx.gotPayload.Branch != "old" {
		t.Fatalf("no snapshot and no warning: notes=%v payload=%#v", fx.notes, fx.gotPayload)
	}

	plan.gateOwner = false
	fx = &transitionFX{wrote: false}
	result, err = applyFX(plan, "T-1", index, fx)
	if err != nil || !result.NoOp || result.Amendment || result.Human != noOpTransitionLine() || result.To != StatusDone {
		t.Fatalf("lost race: %#v %v", result, err)
	}
	if fx.requireCalls != 0 || len(fx.notes) != 0 {
		t.Fatalf("lost race skips the owner gate and the parent warning: calls=%d notes=%v", fx.requireCalls, fx.notes)
	}
}

func TestApplyTransitionStops_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	plan := writingPlan()
	fx := &transitionFX{preErr: errors.New("hook")}
	if _, err := applyFX(plan, "T-1", nil, fx); err == nil || err.Error() != "hook" {
		t.Fatalf("pre: %v", err)
	}
	if strings.Join(fx.events, ",") != "note,pre" {
		t.Fatalf("pre stops the gate: %v", fx.events)
	}

	fx = &transitionFX{gateErr: errors.New("gate")}
	if _, err := applyFX(plan, "T-1", nil, fx); err == nil || err.Error() != "gate" {
		t.Fatalf("gate: %v", err)
	}
	if strings.Join(fx.events, ",") != "note,pre,gate" {
		t.Fatalf("gate stops the snapshot: %v", fx.events)
	}

	fx = &transitionFX{snapErr: errors.New("snap")}
	if _, err := applyFX(plan, "T-1", nil, fx); err == nil || err.Error() != "snap" {
		t.Fatalf("snapshot: %v", err)
	}
	if strings.Join(fx.events, ",") != "note,pre,gate,snapshot" {
		t.Fatalf("snapshot stops the append: %v", fx.events)
	}

	fx = &transitionFX{appendErr: errors.New("append")}
	if _, err := applyFX(plan, "T-1", nil, fx); err == nil || err.Error() != "append" {
		t.Fatalf("append: %v", err)
	}
	if strings.Join(fx.events, ",") != "note,pre,gate,snapshot,after,append" || len(fx.notes) != 1 {
		t.Fatalf("append stops the parent warning: events=%v notes=%v", fx.events, fx.notes)
	}
}

func TestApplyTransitionParentWarning_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	plan := writingPlan()
	plan.uncitedWarning = ""
	plan.runDeliveryGate = false
	plan.recordSnapshot = false
	fx := &transitionFX{wrote: true}
	if _, err := applyFX(plan, "missing", nil, fx); err != nil {
		t.Fatalf("missing index is a warning: %v", err)
	}
	want := "warning: could not check parent story status: current issue not found in index: missing\n"
	if len(fx.notes) != 1 || fx.notes[0] != want {
		t.Fatalf("notes: %#v", fx.notes)
	}

	index := map[string]transitionIndexEntry{"T-1": {Status: StatusInProgress}}
	fx = &transitionFX{wrote: true}
	if _, err := applyFX(plan, "T-1", index, fx); err != nil || len(fx.notes) != 0 {
		t.Fatalf("no parent is silent: %v notes=%v", err, fx.notes)
	}

	plan.warnParent = false
	fx = &transitionFX{wrote: true}
	if _, err := applyFX(plan, "missing", nil, fx); err != nil || len(fx.notes) != 0 {
		t.Fatalf("without the flag the index is not read: %v notes=%v", err, fx.notes)
	}
}

func writingPlan() transitionPlan {
	return transitionPlan{
		payload:         Payload{To: StatusBlocked},
		fromStatus:      StatusOpen,
		runDeliveryGate: true,
		recordSnapshot:  true,
		warnParent:      true,
		uncitedWarning:  "WARNING: uncited\n",
		human:           "T-1 → blocked\n",
	}
}

func applyFX(plan transitionPlan, issueID string, index map[string]transitionIndexEntry, fx *transitionFX) (transitionResult, error) {
	return applyTransition(
		plan, issueID, indexRows(index), fx.note, fx.require, fx.publish, fx.pre, fx.gate, fx.snapshot, fx.after, fx.append,
	)
}

func indexRows(index map[string]transitionIndexEntry) indexLookup {
	return func(id string) (string, string, []string, bool) {
		entry, ok := index[id]
		if !ok {
			return "", "", nil, false
		}
		return entry.Status, entry.Parent, entry.Children, true
	}
}

type transitionFX struct {
	events       []string
	notes        []string
	requireCalls int
	requireErr   error
	publishErr   error
	preErr       error
	gateErr      error
	snapErr      error
	appendErr    error
	wrote        bool
	snap         Payload
	from, to     string
	gotPayload   Payload
	recheck      func() error
}

func (fx *transitionFX) note(msg string) {
	fx.events = append(fx.events, "note")
	fx.notes = append(fx.notes, msg)
}

func (fx *transitionFX) require() error {
	fx.requireCalls++
	fx.events = append(fx.events, "require")
	return fx.requireErr
}

func (fx *transitionFX) publish(recheck func() error) error {
	fx.events = append(fx.events, "publish")
	fx.recheck = recheck
	return fx.publishErr
}

func (fx *transitionFX) pre(from, to string) error {
	fx.events = append(fx.events, "pre")
	fx.from, fx.to = from, to
	return fx.preErr
}

func (fx *transitionFX) gate() error {
	fx.events = append(fx.events, "gate")
	return fx.gateErr
}

func (fx *transitionFX) snapshot(payload Payload) (Payload, error) {
	fx.events = append(fx.events, "snapshot")
	if fx.snapErr != nil {
		return Payload{}, fx.snapErr
	}
	if fx.snap.To == "" {
		return payload, nil
	}
	return fx.snap, nil
}

func (fx *transitionFX) after() {
	fx.events = append(fx.events, "after")
}

func TestRunTransitionEntry_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	var prepared int
	_, _, _, _, err := RunTransition(
		"T-1", StatusMerged, "", "", "", "", "", false, false,
		func() (string, error, bool, string, string, string, string, string, string, string, []Op, string, bool, string, error) {
			prepared++
			return "", nil, false, "", "", "", "", "", "", "", nil, "", false, "", nil
		},
		func() (bool, error) { t.Fatal("worktree"); return false, nil },
		func() (string, bool) { t.Fatal("branch"); return "", false },
		func() bool { t.Fatal("uncited"); return false },
		nil, nil, nil, nil, nil, nil, nil, nil, nil,
	)
	var merged MergedTransitionError
	if !errors.As(err, &merged) || prepared != 0 {
		t.Fatalf("reject before prepare: prepared=%d err=%v", prepared, err)
	}

	payload := Payload{To: StatusInProgress, Outcome: "Waiting on the upstream review to finish"}
	fx := &transitionFX{}
	outTo, human, noop, amendment, err := runPrepared(t, fx, transitionFacts{
		IssueID: "T-1", To: StatusInProgress, Outcome: payload.Outcome,
		Live: &transitionLive{Status: StatusInProgress, Outcome: payload.Outcome},
		Ops:  []Op{{Type: OpTransition, TargetID: "T-1", Payload: payload}},
	}, false)
	if err != nil || !noop || amendment || outTo != StatusInProgress || human != noOpTransitionLine() {
		t.Fatalf("noop entry: to=%s noop=%v amendment=%v human=%q err=%v", outTo, noop, amendment, human, err)
	}
	if fx.events[0] != "require" || fx.events[1] != "publish" {
		t.Fatalf("noop effects: %v", fx.events)
	}

	fx = &transitionFX{wrote: true}
	outTo, human, noop, amendment, err = runPrepared(t, fx, transitionFacts{
		IssueID: "T-1", To: StatusBlocked, Outcome: "paused",
		Live: &transitionLive{Status: StatusOpen},
	}, false)
	if err != nil || noop || amendment || outTo != StatusBlocked || human != "T-1 → blocked\n" {
		t.Fatalf("write entry: to=%s noop=%v amendment=%v human=%q err=%v", outTo, noop, amendment, human, err)
	}

	var calls []string
	_, _, _, _, err = RunTransition(
		"T-1", StatusDone, "shipped", "", "", "", "", false, false,
		func() (string, error, bool, string, string, string, string, string, string, string, []Op, string, bool, string, error) {
			calls = append(calls, "prepare")
			return "main", nil, true, StatusInProgress, "", "", "", "", "", "", nil, "", false, "", nil
		},
		func() (bool, error) { calls = append(calls, "worktree"); return false, nil },
		func() (string, bool) { calls = append(calls, "branch"); return "", false },
		func() bool { calls = append(calls, "uncited"); return false },
		nil, nil, nil, nil, nil, nil, nil, nil, nil,
	)
	var absent *DeliverySnapshotAbsent
	if !errors.As(err, &absent) || absent.IssueID != "T-1" || len(calls) != 2 || calls[0] != "prepare" || calls[1] != "worktree" {
		t.Fatalf("done probe: calls=%v err=%v", calls, err)
	}

	loadErr := errors.New("load")
	_, _, _, _, err = RunTransition(
		"T-1", StatusBlocked, "", "", "", "", "", false, false,
		func() (string, error, bool, string, string, string, string, string, string, string, []Op, string, bool, string, error) {
			return "", nil, false, "", "", "", "", "", "", "", nil, "", false, "", loadErr
		},
		func() (bool, error) { t.Fatal("worktree after load error"); return false, nil },
		func() (string, bool) { t.Fatal("branch after load error"); return "", false },
		func() bool { t.Fatal("uncited after load error"); return false },
		nil, nil, nil, nil, nil, nil, nil, nil, nil,
	)
	if !errors.Is(err, loadErr) {
		t.Fatalf("prepare error: %v", err)
	}

	calls = nil
	_, _, _, _, err = RunTransition(
		"T-1", StatusDone, "shipped", "", "", "base", "tip", false, false,
		func() (string, error, bool, string, string, string, string, string, string, string, []Op, string, bool, string, error) {
			calls = append(calls, "prepare")
			return "main", nil, true, StatusInProgress, "", "", "", "", "", "", nil, "", false, "", nil
		},
		func() (bool, error) { t.Fatal("worktree with snapshot"); return false, nil },
		func() (string, bool) {
			calls = append(calls, "branch")
			return "main", true
		},
		func() bool { calls = append(calls, "uncited"); return true },
		nil, nil, nil, nil, nil, nil, nil, nil, nil,
	)
	if err == nil || err.Error() != protectedBranchError("main").Error() || len(calls) != 2 || calls[1] != "branch" {
		t.Fatalf("protected branch skips uncited: calls=%v err=%v", calls, err)
	}

	calls = nil
	fx = &transitionFX{wrote: true}
	_, _, _, _, err = RunTransition(
		"T-1", StatusDone, "shipped", "", "", "base", "tip", false, false,
		func() (string, error, bool, string, string, string, string, string, string, string, []Op, string, bool, string, error) {
			return "main", nil, true, StatusInProgress, "", "", "", "", "", "", nil, "", false, "", nil
		},
		func() (bool, error) { t.Fatal("worktree with snapshot"); return false, nil },
		func() (string, bool) { return "feature", true },
		func() bool { calls = append(calls, "uncited"); return true },
		func(string) (string, string, []string, bool) { return "", "", nil, false },
		fx.note, fx.require, fx.publish, fx.pre, fx.gate, fx.snapshot, fx.after, fx.append,
	)
	if err != nil || len(calls) != 1 || calls[0] != "uncited" || len(fx.notes) != 1 {
		t.Fatalf("uncited warning: calls=%v notes=%v err=%v", calls, fx.notes, err)
	}
}

func runPrepared(t *testing.T, fx *transitionFX, facts transitionFacts, probe bool) (string, string, bool, bool, error) {
	t.Helper()
	return RunTransition(
		facts.IssueID, facts.To, facts.Outcome, facts.Branch, facts.PR, facts.Base, facts.Tip,
		facts.Force, facts.SkipDeliveryGate,
		func() (string, error, bool, string, string, string, string, string, string, string, []Op, string, bool, string, error) {
			if facts.Live == nil {
				return facts.IntegrationDefault, facts.ReplayErr, false, "", "", "", "", "", "", "", facts.Ops, facts.IndexStatus, facts.IndexHit, facts.IndexParent, nil
			}
			live := facts.Live
			return facts.IntegrationDefault, facts.ReplayErr, true,
				live.Status, live.Outcome, live.Branch, live.PR, live.Base, live.Tip, live.IntegrationBranch,
				facts.Ops, facts.IndexStatus, facts.IndexHit, facts.IndexParent, nil
		},
		func() (bool, error) {
			if !probe {
				t.Fatal("unexpected worktree")
			}
			return facts.WorktreeFound, facts.WorktreeErr
		},
		func() (string, bool) { return facts.CurrentBranch, facts.BranchKnown },
		func() bool { return facts.Uncited },
		func(id string) (string, string, []string, bool) { return "", "", nil, false },
		fx.note, fx.require, fx.publish, fx.pre, fx.gate, fx.snapshot, fx.after, fx.append,
	)
}

func (fx *transitionFX) append(payload Payload, recheck func() error) (bool, error) {
	fx.events = append(fx.events, "append")
	fx.gotPayload = payload
	fx.recheck = recheck
	return fx.wrote, fx.appendErr
}
