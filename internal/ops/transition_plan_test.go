package ops

import (
	"errors"
	"reflect"
	"testing"
)

func TestRejectTransitionTarget_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	err := rejectTransitionTarget(StatusMerged, false)
	var merged MergedTransitionError
	if !errors.As(err, &merged) {
		t.Fatalf("merged: got %v", err)
	}
	if merged.Error() != "arm transition --to merged is refused" {
		t.Fatalf("wrapped: %q", merged.Error())
	}
	if merged.Cause() != "arm transition --to merged is refused; use arm merged --issue to promote a done leaf" {
		t.Fatalf("cause: %q", merged.Cause())
	}
	if merged.NextAction("THIN-TR") != "arm merged --issue THIN-TR" {
		t.Fatalf("next: %q", merged.NextAction("THIN-TR"))
	}
	if merged.NextAction("") != "arm merged --issue " {
		t.Fatalf("next empty id: %q", merged.NextAction(""))
	}

	withSkip := rejectTransitionTarget(StatusMerged, true)
	if !errors.As(withSkip, &merged) {
		t.Fatalf("merged wins over skip gate: %v", withSkip)
	}

	if got := rejectTransitionTarget("", true); got == nil || got.Error() != `required flag(s) "to" not set` {
		t.Fatalf("empty --to: %v", got)
	}
	got := rejectTransitionTarget("banana", true)
	const wantInvalid = `invalid status "banana": valid values are [blocked cancelled done in-progress merged open]`
	if got == nil || got.Error() != wantInvalid {
		t.Fatalf("invalid status: %v", got)
	}
	if got := rejectTransitionTarget(StatusInProgress, true); got == nil || got.Error() != "--skip-delivery-gate is only valid with --to done" {
		t.Fatalf("skip gate: %v", got)
	}
	if got := rejectTransitionTarget(StatusDone, true); got != nil {
		t.Fatalf("skip with done: %v", got)
	}
	for _, to := range []string{StatusOpen, StatusInProgress, StatusDone, StatusBlocked, StatusCancelled} {
		if got := rejectTransitionTarget(to, false); got != nil {
			t.Fatalf("%s: %v", to, got)
		}
	}
	if _, err := planTransition(transitionFacts{To: StatusMerged, IssueID: "THIN-TR"}); !errors.As(err, &merged) {
		t.Fatalf("plan repeats the merged refusal: %v", err)
	}
	if _, err := planTransition(transitionFacts{SkipDeliveryGate: true}); err == nil || err.Error() != `required flag(s) "to" not set` {
		t.Fatalf("plan repeats empty --to: %v", err)
	}
	_, err = planTransition(transitionFacts{To: StatusBlocked, SkipDeliveryGate: true})
	if err == nil || err.Error() != "--skip-delivery-gate is only valid with --to done" {
		t.Fatalf("plan repeats the skip-gate refusal: %v", err)
	}

	names := transitionTargetNames()
	targets := validTransitionTargets()
	if len(names) != len(targets) {
		t.Fatalf("target names %v do not match %v", names, targets)
	}
	for _, name := range names {
		if !targets[name] {
			t.Fatalf("target %q missing from validTransitionTargets", name)
		}
	}
}

func TestPlanTransition_RefusesUnknownFrom_REQ_STATUSMACHINE(t *testing.T) {
	t.Parallel()
	_, err := planTransition(transitionFacts{
		IssueID: "T-1", To: StatusDone,
		Live: &transitionLive{Status: "bogus"},
	})
	if err == nil || err.Error() != `cannot transition T-1 from "bogus" to "done"` {
		t.Fatalf("unknown from: %v", err)
	}
	plan, err := planTransition(transitionFacts{
		IssueID: "T-1", To: StatusBlocked,
		Live: &transitionLive{Status: StatusOpen},
	})
	if err != nil || plan.payload.To != StatusBlocked {
		t.Fatalf("open to blocked: %v %#v", err, plan.payload)
	}
}

func TestSnapshotRangeMissing_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	if !snapshotRangeMissing("", "") || !snapshotRangeMissing("base", "") || !snapshotRangeMissing("", "tip") {
		t.Fatal("a missing base or tip needs a bound worktree")
	}
	if snapshotRangeMissing("base", "tip") {
		t.Fatal("a complete range does not need a worktree lookup")
	}
}

func TestPlanTransitionRefusalsAndMessages_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	replayMissing := errors.New("issue not found in current ops")
	worktreeMissing := errors.New("list worktrees: boom")

	liveBlocked := &transitionLive{Status: StatusOpen, Outcome: "waiting", Branch: "task/t", PR: "9"}
	facts := transitionFacts{
		IssueID: "T-1", To: StatusBlocked, Outcome: "waiting", Branch: "task/t", PR: "9",
		Live: liveBlocked, IndexStatus: StatusOpen, IndexHit: true,
		IntegrationDefault: "develop",
		BranchKnown:        true, CurrentBranch: "main", Uncited: true,
		WorktreeErr: worktreeMissing,
	}
	plan, err := planTransition(facts)
	if err != nil {
		t.Fatalf("blocked: %v", err)
	}
	if !reflect.DeepEqual(plan.payload, Payload{To: StatusBlocked, Outcome: "waiting", Branch: "task/t", PR: "9"}) {
		t.Fatalf("payload: %#v", plan.payload)
	}
	if plan.fromStatus != StatusOpen || plan.gateOwner || plan.noOp || plan.amendment ||
		plan.runDeliveryGate || plan.recordSnapshot || plan.warnParent || plan.uncitedWarning != "" {
		t.Fatalf("plan: %#v", plan)
	}
	if plan.human != "T-1 → blocked\n" {
		t.Fatalf("human: %q", plan.human)
	}

	facts.Live = nil
	facts.ReplayErr = replayMissing
	facts.IndexStatus = StatusClaimed
	plan, err = planTransition(facts)
	if err != nil {
		t.Fatalf("replay error on blocked: %v", err)
	}
	if plan.fromStatus != StatusClaimed || !plan.gateOwner {
		t.Fatalf("index status should drive the owner gate: %#v", plan)
	}

	facts.ReplayErr = nil
	facts.IndexStatus = StatusClaimed
	plan, err = planTransition(facts)
	if err != nil {
		t.Fatalf("missing live on blocked: %v", err)
	}
	if plan.fromStatus != StatusClaimed || plan.amendment {
		t.Fatalf("nil live is not an amendment: %#v", plan)
	}

	facts.Live = &transitionLive{Status: StatusOpen}
	facts.ReplayErr = replayMissing
	facts.IndexStatus = StatusInProgress
	plan, err = planTransition(facts)
	if err != nil {
		t.Fatalf("replay error with a stale live value: %v", err)
	}
	if plan.fromStatus != StatusInProgress || !plan.gateOwner || plan.amendment {
		t.Fatalf("replay error keeps the index status: %#v", plan)
	}

	done := transitionFacts{
		IssueID: "T-1", To: StatusDone, Outcome: "shipped",
		IntegrationDefault: "develop", WorktreeFound: true,
		Live: &transitionLive{Status: StatusInProgress, IntegrationBranch: "release"},
	}
	plan, err = planTransition(done)
	if err != nil {
		t.Fatalf("done via worktree: %v", err)
	}
	if plan.payload.IntegrationBranch != "develop" || plan.payload.Base != "" || plan.payload.Tip != "" || plan.payload.SkippedDeliveryGate {
		t.Fatalf("fresh done payload: %#v", plan.payload)
	}
	if !plan.runDeliveryGate || !plan.recordSnapshot || plan.noOp || plan.amendment || plan.warnParent {
		t.Fatalf("fresh done plan: %#v", plan)
	}
	if plan.fromStatus != StatusInProgress || !plan.gateOwner {
		t.Fatalf("from status: %#v", plan)
	}
	if plan.human != "T-1 → done\n" {
		t.Fatalf("human: %q", plan.human)
	}

	done.Base = "abc"
	if _, err = planTransition(done); err == nil || err.Error() != `required flag(s) "base" and "tip" must be set together` {
		t.Fatalf("base only: %v", err)
	}
	done.Base = ""
	done.Tip = "def"
	if _, err = planTransition(done); err == nil || err.Error() != `required flag(s) "base" and "tip" must be set together` {
		t.Fatalf("tip only: %v", err)
	}
	done.Tip = ""

	done.Live = nil
	done.ReplayErr = replayMissing
	if err = mustErr(planTransition(done)); !errors.Is(err, replayMissing) {
		t.Fatalf("done replay: %v", err)
	}
	done.ReplayErr = nil
	if err = mustErr(planTransition(done)); err == nil || err.Error() != "issue T-1 not found" {
		t.Fatalf("done missing issue: %v", err)
	}
	done.Live = &transitionLive{Status: StatusInProgress}

	done.WorktreeFound = false
	done.WorktreeErr = worktreeMissing
	if err = mustErr(planTransition(done)); !errors.Is(err, worktreeMissing) {
		t.Fatalf("worktree error: %v", err)
	}
	done.WorktreeErr = nil
	err = mustErr(planTransition(done))
	var absent *DeliverySnapshotAbsent
	if !errors.As(err, &absent) || absent.IssueID != "T-1" || absent.Error() != "done requires a delivery snapshot for T-1" {
		t.Fatalf("missing snapshot: %v", err)
	}

	done.Base, done.Tip = "base", "tip"
	done.BranchKnown = true
	done.CurrentBranch = "main"
	err = mustErr(planTransition(done))
	if err == nil || err.Error() != "cannot transition to done while on main branch: create a feature branch and open a PR\nUse --force to override" {
		t.Fatalf("main: %v", err)
	}
	done.CurrentBranch = "master"
	err = mustErr(planTransition(done))
	if err == nil || err.Error() != "cannot transition to done while on master branch: create a feature branch and open a PR\nUse --force to override" {
		t.Fatalf("master: %v", err)
	}
	done.CurrentBranch = "mainline"
	plan, err = planTransition(done)
	if err != nil {
		t.Fatalf("mainline: %v", err)
	}
	if plan.uncitedWarning != "" || !plan.runDeliveryGate {
		t.Fatalf("mainline plan: %#v", plan)
	}

	done.CurrentBranch = "feature"
	done.Uncited = true
	plan, err = planTransition(done)
	if err != nil {
		t.Fatalf("uncited: %v", err)
	}
	wantWarn := "WARNING: issue T-1 has no source citation.\n" +
		"Run 'arm sources link --issue T-1 --source-id <UUID>' to link to a source document,\n" +
		"or 'arm sources accept-citation --issue T-1 --rationale \"...\"' to accept a citation.\n" +
		"Use --force to suppress this warning.\n"
	if plan.uncitedWarning != wantWarn {
		t.Fatalf("uncited warning:\n%s", plan.uncitedWarning)
	}
	done.Force = true
	plan, err = planTransition(done)
	if err != nil || plan.uncitedWarning != "" || plan.runDeliveryGate != true {
		t.Fatalf("force suppresses the branch refusal and the citation warning: %#v %v", plan, err)
	}
	done.Force = false
	done.Uncited = false
	done.BranchKnown = false
	done.CurrentBranch = "main"
	plan, err = planTransition(done)
	if err != nil || plan.uncitedWarning != "" {
		t.Fatalf("unknown branch is not a protected-branch refusal: %#v %v", plan, err)
	}

	done.BranchKnown = true
	done.CurrentBranch = "feature"
	done.SkipDeliveryGate = true
	done.IndexHit = true
	done.IndexParent = "story-1"
	plan, err = planTransition(done)
	if err != nil {
		t.Fatalf("skip gate: %v", err)
	}
	if plan.runDeliveryGate || !plan.recordSnapshot || !plan.warnParent || !plan.payload.SkippedDeliveryGate {
		t.Fatalf("skip gate plan: %#v payload %#v", plan, plan.payload)
	}
	done.IndexHit = false
	plan, err = planTransition(done)
	if err != nil || plan.warnParent {
		t.Fatalf("missing index row does not warn: %#v %v", plan, err)
	}
	done.IndexHit = true
	done.IndexParent = ""
	plan, err = planTransition(done)
	if err != nil || plan.warnParent {
		t.Fatalf("no parent does not warn: %#v %v", plan, err)
	}

	if !transitionNeedsWorktree(transitionFacts{To: StatusDone, Live: &transitionLive{Status: StatusInProgress}}) {
		t.Fatal("done without a range needs a worktree lookup")
	}
	if transitionNeedsWorktree(transitionFacts{To: StatusDone, Base: "b", Tip: "t", Live: &transitionLive{Status: StatusInProgress}}) {
		t.Fatal("an explicit range does not need a worktree lookup")
	}
	if transitionNeedsWorktree(transitionFacts{To: StatusBlocked}) {
		t.Fatal("non-done does not need a worktree lookup")
	}
	if transitionNeedsWorktree(transitionFacts{To: StatusDone, Live: nil, ReplayErr: replayMissing}) {
		t.Fatal("a replay failure does not need a worktree lookup")
	}

	guard := transitionFacts{To: StatusDone, Base: "b", Tip: "t", Live: &transitionLive{Status: StatusInProgress, Outcome: "other"}}
	if !transitionNeedsBranchGuard(guard) {
		t.Fatal("a new done transition reads the branch")
	}
	guard.Force = true
	if transitionNeedsBranchGuard(guard) {
		t.Fatal("--force skips the branch read")
	}
	guard.Force = false
	guard.To = StatusBlocked
	if transitionNeedsBranchGuard(guard) {
		t.Fatal("non-done skips the branch read")
	}
	guard.To = StatusDone
	guard.WorktreeFound = false
	guard.Base, guard.Tip = "", ""
	if transitionNeedsBranchGuard(guard) {
		t.Fatal("a missing snapshot fails before the branch read")
	}
	identical := guard
	identical.Base, identical.Tip = "b", "t"
	identical.Live = &transitionLive{Status: StatusDone, Outcome: "shipped"}
	identical.Outcome = "shipped"
	identical.IssueID = "T-1"
	identical.Ops = []Op{{Type: OpTransition, TargetID: "T-1", Payload: Payload{To: StatusDone, Outcome: "shipped", Base: "b", Tip: "t"}}}
	if transitionNeedsBranchGuard(identical) {
		t.Fatal("an identical retry skips the branch read")
	}
	if !transitionNeedsUncitedWarning(guardDoneFeature()) {
		t.Fatal("a feature branch considers the citation warning")
	}
	protected := guardDoneFeature()
	protected.CurrentBranch = "main"
	if transitionNeedsUncitedWarning(protected) {
		t.Fatal("a protected branch fails before the citation warning")
	}
	if transitionNeedsUncitedWarning(transitionFacts{To: StatusBlocked}) {
		t.Fatal("non-done skips the citation read")
	}
}

func guardDoneFeature() transitionFacts {
	return transitionFacts{
		IssueID: "T-1", To: StatusDone, Base: "b", Tip: "t",
		Live:          &transitionLive{Status: StatusInProgress},
		BranchKnown:   true,
		CurrentBranch: "feature",
	}
}

func TestPlanTransitionIdenticalNoOp_REQ_AOC_S4_T1(t *testing.T) {
	t.Parallel()
	payload := Payload{To: StatusInProgress, Outcome: "Waiting on the upstream review to finish"}
	facts := transitionFacts{
		IssueID: "T-1", To: StatusInProgress, Outcome: payload.Outcome,
		Live:        &transitionLive{Status: StatusInProgress, Outcome: payload.Outcome},
		Ops:         []Op{{Type: OpTransition, TargetID: "T-1", Payload: payload}},
		IndexStatus: StatusClaimed,
	}
	plan, err := planTransition(facts)
	if err != nil {
		t.Fatalf("noop: %v", err)
	}
	if !plan.noOp || plan.amendment || plan.recordSnapshot || plan.runDeliveryGate || plan.human != "no-op: identical payload, nothing appended\n" {
		t.Fatalf("noop plan: %#v", plan)
	}
	if plan.fromStatus != StatusInProgress || !plan.gateOwner {
		t.Fatalf("noop still carries the owner gate: %#v", plan)
	}

	facts.Outcome = "Waiting on the upstream review, now with more detail"
	plan, err = planTransition(facts)
	if err != nil {
		t.Fatalf("amendment: %v", err)
	}
	if plan.noOp || !plan.amendment || plan.human != "T-1 → in-progress (amendment)\n" {
		t.Fatalf("amendment plan: %#v", plan)
	}

	onMain := transitionFacts{
		IssueID: "T-1", To: StatusDone, Outcome: payload.Outcome,
		Base: "b", Tip: "t", SkipDeliveryGate: true,
		BranchKnown: true, CurrentBranch: "main",
		Live: &transitionLive{Status: StatusDone, Outcome: payload.Outcome, Base: "b", Tip: "t"},
		Ops: []Op{{Type: OpTransition, TargetID: "T-1", Payload: Payload{
			To: StatusDone, Outcome: payload.Outcome, Base: "b", Tip: "t", SkippedDeliveryGate: true,
		}}},
	}
	plan, err = planTransition(onMain)
	if err != nil || !plan.noOp {
		t.Fatalf("identical done on main is a no-op: %#v %v", plan, err)
	}
}

func TestPlanTransitionDoneSnapshotSeed_REQ_LNGHZN_S11_T1(t *testing.T) {
	t.Parallel()
	same := transitionFacts{
		IssueID: "T-1", To: StatusDone, Outcome: "amended outcome",
		IntegrationDefault: "develop", SkipDeliveryGate: true,
		Live: &transitionLive{
			Status: StatusDone, Branch: "task/T-1", Base: "base", Tip: "tip", IntegrationBranch: "main",
		},
	}
	plan, err := planTransition(same)
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	if plan.payload.Base != "base" || plan.payload.Tip != "tip" || plan.payload.Branch != "task/T-1" || plan.payload.IntegrationBranch != "main" {
		t.Fatalf("same-status seed: %#v", plan.payload)
	}
	if transitionNeedsWorktree(same) {
		t.Fatal("a seeded range does not need a worktree lookup")
	}
	if !plan.amendment || plan.human != "T-1 → done (amendment)\n" {
		t.Fatalf("same-status wording: %#v", plan)
	}

	same.Branch = "explicit"
	same.Base, same.Tip = "B", "T"
	plan, err = planTransition(same)
	if err != nil {
		t.Fatalf("explicit range: %v", err)
	}
	if plan.payload.Branch != "explicit" || plan.payload.Base != "B" || plan.payload.Tip != "T" || plan.payload.IntegrationBranch != "main" {
		t.Fatalf("explicit flags win: %#v", plan.payload)
	}

	partialBase := same
	partialBase.Base, partialBase.Tip = "", ""
	partialBase.Live.Base, partialBase.Live.Tip = "only-base", ""
	partialBase.WorktreeFound = true
	plan, err = planTransition(partialBase)
	if err != nil {
		t.Fatalf("partial live base: %v", err)
	}
	if plan.payload.Base != "" || plan.payload.Tip != "" {
		t.Fatalf("a half range must not be seeded: %#v", plan.payload)
	}
	partialTip := partialBase
	partialTip.Live = &transitionLive{Status: StatusDone, Base: "", Tip: "only-tip", IntegrationBranch: "main"}
	plan, err = planTransition(partialTip)
	if err != nil {
		t.Fatalf("partial live tip: %v", err)
	}
	if plan.payload.Base != "" || plan.payload.Tip != "" {
		t.Fatalf("a half range must not be seeded: %#v", plan.payload)
	}

	fresh := transitionFacts{
		IssueID: "T-1", To: StatusDone, IntegrationDefault: "develop", WorktreeFound: true,
		Live: &transitionLive{Status: StatusInProgress, Branch: "task/old", Base: "old-base", Tip: "old-tip", IntegrationBranch: "main"},
	}
	plan, err = planTransition(fresh)
	if err != nil {
		t.Fatalf("fresh done: %v", err)
	}
	if plan.payload.Base != "" || plan.payload.Tip != "" || plan.payload.Branch != "" || plan.payload.IntegrationBranch != "develop" || plan.amendment {
		t.Fatalf("a new done transition does not copy the previous snapshot: %#v", plan.payload)
	}

	emptyIntegration := same
	emptyIntegration.Base, emptyIntegration.Tip = "", ""
	emptyIntegration.Live = &transitionLive{Status: StatusDone, Base: "b", Tip: "t"}
	plan, err = planTransition(emptyIntegration)
	if err != nil {
		t.Fatalf("default integration: %v", err)
	}
	if plan.payload.IntegrationBranch != "develop" {
		t.Fatalf("empty recorded integration uses the default: %#v", plan.payload)
	}
}

func TestParentStoryWarning_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	story := transitionIndexEntry{Status: StatusInProgress, Children: []string{"task-01"}}
	index := map[string]transitionIndexEntry{
		"task-01":  {Status: StatusInProgress, Parent: "story-01"},
		"story-01": story,
	}
	notice, err := parentStoryWarning("task-01", index)
	if err != nil || notice != parentDoneNotice("story-01") {
		t.Fatalf("only child: %q %v", notice, err)
	}

	index["story-01"] = transitionIndexEntry{Status: StatusInProgress, Children: []string{"missing", "task-02"}}
	index["task-02"] = transitionIndexEntry{Status: StatusOpen, Parent: "story-01"}
	notice, err = parentStoryWarning("task-01", index)
	if err != nil || notice != "" {
		t.Fatalf("missing sibling must not hide a later open sibling: %q %v", notice, err)
	}

	index["story-01"] = transitionIndexEntry{Status: StatusInProgress, Children: []string{"task-01", "task-02"}}
	notice, err = parentStoryWarning("task-01", index)
	if err != nil || notice != "" {
		t.Fatalf("open sibling: %q %v", notice, err)
	}

	index["task-02"] = transitionIndexEntry{Status: StatusDone, Parent: "story-01"}
	notice, err = parentStoryWarning("task-01", index)
	if err != nil || notice != parentDoneNotice("story-01") {
		t.Fatalf("done sibling, self skipped: %q %v", notice, err)
	}

	index["story-01"] = transitionIndexEntry{Status: StatusOpen, Children: []string{"task-01"}}
	notice, err = parentStoryWarning("task-01", index)
	if err != nil || notice != "" {
		t.Fatalf("parent not in progress: %q %v", notice, err)
	}

	index["task-01"] = transitionIndexEntry{Status: StatusInProgress}
	notice, err = parentStoryWarning("task-01", index)
	if err != nil || notice != "" {
		t.Fatalf("no parent: %q %v", notice, err)
	}

	index["story-01"] = transitionIndexEntry{Status: StatusInProgress}
	index["task-01"] = transitionIndexEntry{Status: StatusInProgress, Parent: "story-01"}
	notice, err = parentStoryWarning("task-01", index)
	if err != nil || notice != parentDoneNotice("story-01") {
		t.Fatalf("no children: %q %v", notice, err)
	}

	if _, err = parentStoryWarning("missing", index); err == nil || err.Error() != "current issue not found in index: missing" {
		t.Fatalf("missing current: %v", err)
	}
	index["task-01"] = transitionIndexEntry{Status: StatusInProgress, Parent: "gone"}
	if _, err = parentStoryWarning("task-01", index); err == nil || err.Error() != "parent issue not found: gone" {
		t.Fatalf("missing parent: %v", err)
	}
	if _, err = parentStoryWarning("task-01", nil); err == nil || err.Error() != "current issue not found in index: task-01" {
		t.Fatalf("nil index: %v", err)
	}
}

func parentDoneNotice(parentID string) string {
	return "\nWARNING: All tasks under " + parentID + " are done but the story is still in-progress.\n" +
		"Run: arm transition " + parentID + " --to done --outcome \"...\"\n\n"
}

func mustErr(plan transitionPlan, err error) error {
	if err == nil {
		return errors.New("expected error, got plan")
	}
	return err
}
