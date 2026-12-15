package promotion

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/scullxbones/armature/internal/claim"
	"github.com/scullxbones/armature/internal/delivery"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testCLIDecide uses real claim.ForeignLiveLeaseBlocks (AcceptAt's predicate).
func testCLIDecide(viewer string, now int64) func(string, Graph) error {
	if now == 0 {
		now = time.Now().Unix()
	}
	return func(argv string, g Graph) error {
		argv = strings.TrimSpace(argv)
		if !strings.HasPrefix(argv, "arm ") {
			return nil
		}
		issue := issueFlag(argv)
		if issue == "" {
			return nil
		}
		node := g[issue]
		switch {
		case strings.Contains(argv, "arm claim "):
			if wouldViolateTreeConsistency(issue, g) {
				return fmt.Errorf("tree consistency")
			}
			held := node.lease()
			if claim.ForeignLiveLeaseBlocks(held, viewer, now) {
				return fmt.Errorf("foreign live lease")
			}
		case strings.Contains(argv, "--to cancelled"):
			switch node.Status {
			case ops.StatusClaimed, ops.StatusInProgress:
				held := node.lease()
				if claim.ForeignLiveLeaseBlocks(held, viewer, now) {
					return claim.ErrNotClaimOwner
				}
				if held.Holder != "" && viewer != "" && held.Holder != viewer {
					return claim.ErrNotClaimOwner
				}
			}
		}
		return nil
	}
}

func TestRemediationsPlan_MixedTreeOptions_REQ_TOPTIER_S18_T4(t *testing.T) {
	t.Parallel()
	g := Graph{
		"E":   {Status: ops.StatusMerged, Children: []string{"LF", "R", "AM", "AC"}},
		"LF":  {Status: ops.StatusDone, Parent: "E"},
		"R":   {Status: ops.StatusDone, Parent: "E", Children: []string{"RC1", "RC2", "RC3", "RS"}},
		"RC1": {Status: ops.StatusDone, Parent: "R"},
		"RC2": {Status: ops.StatusOpen, Parent: "R"},
		"RC3": {Status: ops.StatusMerged, Parent: "R"},
		"RS":  {Status: ops.StatusDone, Parent: "R", Children: []string{"RSC"}},
		"RSC": {Status: ops.StatusDone, Parent: "RS"},
		"AM":  {Status: ops.StatusMerged, Parent: "E", Children: []string{"AMC"}},
		"AMC": {Status: ops.StatusMerged, Parent: "AM"},
		"AC":  {Status: ops.StatusDone, Parent: "E", Children: []string{"ACC"}},
		"ACC": {Status: ops.StatusCancelled, Parent: "AC"},
	}

	lfPlan := remediationsPlan("LF", g, PlanOpts{})
	require.Len(t, lfPlan.Alternatives, 1, "done leaf: Option A reopen only — never cancel done")
	assert.Equal(t, []string{"arm reopen --issue E"}, lfPlan.Alternatives[0].RunnableCommands())
	lf := lfPlan.RenderNextActions()
	assert.Contains(t, lf, "arm reopen --issue E")
	assert.NotContains(t, lf, "Option A:") // single alternative renders without labels
	assert.NotContains(t, lf, "Option B:")
	assert.NotContains(t, lf, "arm transition --issue LF --to cancelled")
	assert.Contains(t, lf, legacyTemplateGuidance)
	assert.Contains(t, lf, delivery.RecordArgv("LF"))
	assert.Equal(t, "arm reopen --issue E", firstRemediation(lf))

	rPlan := remediationsPlan("R", g, PlanOpts{})
	require.Len(t, rPlan.Alternatives, 1, "done subject: reopen only — open RC2 has its own D14 Option B")
	assert.Equal(t, []string{"arm reopen --issue E"}, rPlan.Alternatives[0].RunnableCommands())
	r := rPlan.RenderNextActions()
	assert.Contains(t, r, "arm reopen --issue E")
	assert.NotContains(t, r, "Option B:")
	assert.NotContains(t, r, "arm transition --issue R --to cancelled")
	assert.NotContains(t, r, "arm transition --issue RC2 --to cancelled",
		"cancel open kids is RC2's finding, not done R's Option B")
	assert.Contains(t, r, "arm claim --issue RC2 --worktree",
		"more-steps after reopen treat RC2 as healthy open leaf")
	assert.NotContains(t, r, "arm claim --issue R")
	assert.Equal(t, "arm reopen --issue E", firstRemediation(r))

	// Open RC2 under merged: Option A reopen + Option B cancel self.
	rc2Plan := remediationsPlan("RC2", g, PlanOpts{})
	require.Len(t, rc2Plan.Alternatives, 2)
	assert.Equal(t, []string{"arm reopen --issue E"}, rc2Plan.Alternatives[0].RunnableCommands())
	assert.Equal(t, []string{"arm transition --issue RC2 --to cancelled --force"},
		rc2Plan.Alternatives[1].RunnableCommands())

	assert.Empty(t, remediationsPlan("RC3", g, PlanOpts{}).RenderNextActions())
	assert.Empty(t, remediationsPlan("AM", g, PlanOpts{}).RenderNextActions())

	acPlan := remediationsPlan("AC", g, PlanOpts{})
	require.Len(t, acPlan.Alternatives, 1, "done with only-cancelled kids: reopen only — never cancel done")
	ac := acPlan.RenderNextActions()
	assert.Contains(t, ac, "arm reopen --issue E")
	assert.NotContains(t, ac, "Option B:")
	assert.NotContains(t, ac, "arm transition --issue AC --to cancelled")
	assert.NotContains(t, ac, "arm doctor")

	healthy := Graph{"T": {Status: ops.StatusOpen}}
	assert.Equal(t, []string{"arm claim --issue T --worktree"}, remediationsPlan("T", healthy, PlanOpts{}).RenderNextActions())
}

func TestRemediationsPlan_NestedMergedAncestorChain_REQ_TOPTIER_S18_T4(t *testing.T) {
	t.Parallel()
	// M1 → M2 → D: nearest-only reopen of M2 leaves M2 open under merged M1.
	g := Graph{
		"M1": {Status: ops.StatusMerged, Children: []string{"M2"}},
		"M2": {Status: ops.StatusMerged, Parent: "M1", Children: []string{"D"}},
		"D":  {Status: ops.StatusDone, Parent: "M2"},
	}
	assert.Equal(t, []string{"M1", "M2"}, mergedAncestorChain("D", g))

	plan := remediationsPlan("D", g, PlanOpts{})
	require.Len(t, plan.Alternatives, 1, "done under nested merged: reopen only — never cancel done")
	assert.Equal(t, []string{
		"arm reopen --issue M1",
		"arm reopen --issue M2",
	}, plan.Alternatives[0].RunnableCommands(),
		"Option A must reopen FULL merged-ancestor chain rootward-first")
	assert.NotContains(t, plan.RenderNextActions(), "arm transition --issue D --to cancelled")

	// CmdGate + construction: full chain is offered; nearest-only is not a product Option.
	assert.Equal(t, []string{"M1", "M2"}, mergedAncestorChain("D", g))
	nearestOnly := alternative{Steps: []step{{Argv: "arm reopen --issue M2", Kind: stepCommand}}}
	afterNearest := applyReopenCancelEffects(g, nearestOnly)
	viol := TreeConsistencyViolations(afterNearest)
	require.NotEmpty(t, viol, "nearest-only reopen must leave M2 open under M1")
	assert.Contains(t, strings.Join(viol, ";"), "M2 under merged M1")

	rendered := plan.RenderNextActions()
	assert.Equal(t, "arm reopen --issue M1", rendered[0])
	assert.Equal(t, "arm reopen --issue M2", rendered[1])
	assert.NotContains(t, rendered, "Option A:")
}

func TestRemediationsPlan_ForeignLeaseNoInventedTakeover_REQ_TOPTIER_S18_T4(t *testing.T) {
	t.Parallel()
	now := time.Now().Unix()
	opts := PlanOpts{Viewer: "me", Now: now, Decide: testCLIDecide("me", now)}

	g := Graph{
		"E": {Status: ops.StatusMerged, Children: []string{"R"}},
		"R": {Status: ops.StatusDone, Parent: "E", Children: []string{"C"}},
		"C": {
			Status: ops.StatusClaimed, Parent: "R", ClaimedBy: "worker-other",
			ClaimToken: "tok", ClaimedAt: now - 30, LastActivity: now - 30, TTLMinutes: 60,
		},
	}
	plan := remediationsPlan("R", g, opts)
	require.Len(t, plan.Alternatives, 1, "done R: reopen only")
	assert.Equal(t, []string{"arm reopen --issue E"}, plan.Alternatives[0].RunnableCommands())
	rendered := plan.RenderNextActions()
	assert.NotContains(t, rendered, "Option B:")
	for _, line := range rendered {
		if cmd := RunnableArgv(line); cmd != "" {
			assert.NotEqual(t, "arm transition --issue C --to cancelled --force", cmd)
			assert.NotEqual(t, "arm claim --issue C --worktree", cmd,
				"MoreSteps must not emit gate-refused claim on foreign live lease")
		}
	}

	// Foreign live guidance lives on the open child's plan (C), not done R.
	childPlan := remediationsPlan("C", g, opts)
	require.Len(t, childPlan.Alternatives, 1, "foreign live must drop cancel-other Option B")
	joined := strings.Join(childPlan.Guidance, "\n")
	assert.Contains(t, joined, "live claimed lease on C held by worker-other")
	assert.Contains(t, joined, "arm claim --force only overrides scope overlap")
	assert.Contains(t, joined, ".worktrees/C")
	assert.Contains(t, joined, fmt.Sprintf("unix %d", now-30+60*60), "real TTL expiry in guidance")

	leaf := Graph{
		"E": {Status: ops.StatusMerged, Children: []string{"C"}},
		"C": {
			Status: ops.StatusClaimed, Parent: "E", ClaimedBy: "worker-other",
			ClaimToken: "tok", ClaimedAt: now - 30, LastActivity: now - 30, TTLMinutes: 60,
		},
	}
	leafPlan := remediationsPlan("C", leaf, opts)
	require.Len(t, leafPlan.Alternatives, 1)
	assert.Empty(t, leafPlan.MoreSteps, "foreign leaf must not print arm claim in MoreSteps")

	// Expired foreign: Option B is a full sequence — doctor --fix releases the
	// expired lease, then cancel covers EVERY open descendant including C.
	expired := Graph{
		"E": {Status: ops.StatusMerged, Children: []string{"R"}},
		"R": {Status: ops.StatusDone, Parent: "E", Children: []string{"C"}},
		"C": {
			Status: ops.StatusClaimed, Parent: "R", ClaimedBy: "worker-other",
			ClaimToken: "tok", ClaimedAt: now - 4000, LastActivity: now - 4000, TTLMinutes: 1,
		},
	}
	// Done R: reopen only. Expired foreign child C gets Option B on C's own plan.
	expPlan := remediationsPlan("R", expired, opts)
	require.Len(t, expPlan.Alternatives, 1, "done subject never gets cancel Option B")
	assert.NotContains(t, expPlan.RenderNextActions(), "--to cancelled")

	expChild := remediationsPlan("C", expired, opts)
	require.GreaterOrEqual(t, len(expChild.Alternatives), 2, "expired foreign open child re-enables Option B")
	assert.Equal(t, []string{
		"arm doctor --fix",
		"arm transition --issue C --to cancelled --force",
	}, expChild.Alternatives[1].RunnableCommands())

	// Owned claim on open child: viewer matches holder → Option B cancel on C.
	owned := Graph{
		"E": {Status: ops.StatusMerged, Children: []string{"R"}},
		"R": {Status: ops.StatusDone, Parent: "E", Children: []string{"C"}},
		"C": {
			Status: ops.StatusClaimed, Parent: "R", ClaimedBy: "me",
			ClaimToken: "tok", ClaimedAt: now - 30, LastActivity: now - 30, TTLMinutes: 60,
		},
	}
	ownedPlan := remediationsPlan("C", owned, opts)
	require.Len(t, ownedPlan.Alternatives, 2)
	assert.Equal(t, []string{
		"arm transition --issue C --to cancelled --force",
	}, ownedPlan.Alternatives[1].RunnableCommands())

	open := Graph{
		"E": {Status: ops.StatusMerged, Children: []string{"O"}},
		"O": {Status: ops.StatusOpen, Parent: "E"},
	}
	openPlan := remediationsPlan("O", open, opts)
	assert.Equal(t, []string{"arm transition --issue O --to cancelled --force"},
		openPlan.Alternatives[1].RunnableCommands())
}

func TestDecide_MatchesClaimForeignLiveLeaseBlocks_REQ_TOPTIER_S18_T4(t *testing.T) {
	t.Parallel()
	now := int64(1_700_000_000)
	d := testCLIDecide("me", now)
	g := Graph{
		"E": {Status: ops.StatusMerged, Children: []string{"C", "O"}},
		"C": {
			Status: ops.StatusClaimed, Parent: "E", ClaimedBy: "other",
			ClaimToken: "tok", ClaimedAt: now - 10, LastActivity: now - 10, TTLMinutes: 60,
		},
		"O": {Status: ops.StatusOpen, Parent: "E"},
	}
	assert.Error(t, d("arm claim --issue O --worktree", g))
	assert.Error(t, d("arm claim --issue C --force --worktree", g))
	assert.Error(t, d("arm transition --issue C --to cancelled --force", g))
	assert.NoError(t, testCLIDecide("other", now)("arm transition --issue C --to cancelled --force", g))
	assert.NoError(t, d("arm reopen --issue E", g))
}

func TestRemediationsPlan_FilledDeliveryRequiredInput_REQ_TOPTIER_S18_T4(t *testing.T) {
	t.Parallel()
	g := Graph{
		"L": {Status: ops.StatusDone, Base: "aaa111", Tip: "bbb222"},
	}
	plan := remediationsPlan("L", g, PlanOpts{})
	require.Len(t, plan.MoreSteps, 2)
	assert.Equal(t, stepCommand, plan.MoreSteps[0].Kind)
	assert.Equal(t, delivery.RecordArgvFilled("L", "aaa111", "bbb222"), plan.MoreSteps[0].Argv)
	assert.Equal(t, stepRequiredInput, plan.MoreSteps[1].Kind)
	assert.Equal(t, "arm review record --issue L --assessment <assessment.json> --bundle <bundle.json>", plan.MoreSteps[1].Argv)
	assert.Contains(t, plan.MoreSteps[1].Help, "produce assessment.json:")
	assert.Contains(t, plan.MoreSteps[1].Help, "arm review prepare --issue L --base aaa111 --head bbb222")
	assert.Contains(t, plan.MoreSteps[1].Help, "arm review schema --output conformance-assessment.schema.json")
	assert.Contains(t, plan.MoreSteps[1].Help, "--bundle bundle.json")
	assert.NotContains(t, plan.MoreSteps[1].Help, "docs/schemas/conformance-assessment.schema.json")
	assert.NotContains(t, plan.MoreSteps[1].Help, "legacy")

	got := plan.RenderNextActions()
	require.GreaterOrEqual(t, len(got), 2)
	assert.Equal(t, delivery.RecordArgvFilled("L", "aaa111", "bbb222"), got[0])
	assert.True(t, strings.HasPrefix(got[1], "produce assessment.json:"))
	assert.Equal(t, "arm review record --issue L --assessment <assessment.json> --bundle <bundle.json>", got[2])
	assert.False(t, isLegacyTemplateRemediation(got[2]))
	assert.True(t, isRequiredInputRemediation(got[2]))
}

func TestMissingAssessmentActions_AssessmentHowToOnce_REQ_TOPTIER_S18_T4(t *testing.T) {
	t.Parallel()
	acts := missingAssessmentActions("FL", "base1", "tip1")
	joined := strings.Join(acts, "\n")
	assert.Equal(t, 1, strings.Count(joined, "arm review prepare --issue FL"),
		"prepare/schema/validate how-to must appear once, not doubled")
	assert.Equal(t, 1, strings.Count(joined, "arm review schema --output"))
	assert.Equal(t, 1, strings.Count(joined, "arm review validate --assessment"))
	assert.Contains(t, acts, "arm review record --issue FL --assessment <assessment.json> --bundle <bundle.json>")
}

func TestRemediationsPlan_AllMergedChildrenEmpty_REQ_TOPTIER_S18_T4(t *testing.T) {
	t.Parallel()
	allMerged := Graph{
		"P": {Status: ops.StatusDone, Children: []string{"C"}},
		"C": {Status: ops.StatusMerged, Parent: "P"},
	}
	assert.Empty(t, remediationsPlan("P", allMerged, PlanOpts{}).RenderNextActions())
	assert.Equal(t, "arm doctor", firstRemediation(remediationsPlan("P", allMerged, PlanOpts{}).RenderNextActions()))

	mixed := Graph{
		"P": {Status: ops.StatusDone, Children: []string{"M", "X"}},
		"M": {Status: ops.StatusMerged, Parent: "P"},
		"X": {Status: ops.StatusCancelled, Parent: "P"},
	}
	assert.Empty(t, remediationsPlan("P", mixed, PlanOpts{}).RenderNextActions())
}

func TestRemediationsPlan_AllCancelledDescendants_REQ_TOPTIER_S18_T4(t *testing.T) {
	t.Parallel()
	g := Graph{
		"G2": {Status: ops.StatusMerged, Children: []string{"P2"}},
		"P2": {Status: ops.StatusDone, Parent: "G2", Children: []string{"OS"}},
		"OS": {Status: ops.StatusCancelled, Parent: "P2"},
	}
	plan := remediationsPlan("P2", g, PlanOpts{})
	require.Len(t, plan.Alternatives, 1, "done under merged with only-cancelled kids: reopen only")
	got := plan.RenderNextActions()
	assert.Contains(t, got, "arm reopen --issue G2")
	assert.NotContains(t, got, "Option B:")
	assert.NotContains(t, got, "arm transition --issue P2 --to cancelled")
	assert.Equal(t, "arm reopen --issue G2", firstRemediation(got))

	// Healthy (no merged ancestor) all-cancelled: strandedPlan still offers cancel OR reopen.
	plain := Graph{
		"P":  {Status: ops.StatusDone, Children: []string{"C1", "C2"}},
		"C1": {Status: ops.StatusCancelled, Parent: "P"},
		"C2": {Status: ops.StatusCancelled, Parent: "P"},
	}
	plainPlan := remediationsPlan("P", plain, PlanOpts{})
	require.Len(t, plainPlan.Alternatives, 2)
	plainGot := plainPlan.RenderNextActions()
	assertOptionOwnLines(t, plainGot, 'A', "arm transition --issue P --to cancelled --force")
	assertOptionOwnLines(t, plainGot, 'B', "arm reopen --issue P")
}

func TestTreeConsistencyInvariant_REQ_TOPTIER_S18_T4(t *testing.T) {
	t.Parallel()
	bad := Graph{
		"E": {Status: ops.StatusMerged, Children: []string{"R"}},
		"R": {Status: ops.StatusClaimed, Parent: "E"},
	}
	viol := TreeConsistencyViolations(bad)
	require.NotEmpty(t, viol)
	assert.Contains(t, viol[0], "R under merged E")
	assert.True(t, wouldViolateTreeConsistency("R", bad))

	good := Graph{
		"E": {Status: ops.StatusDone, Children: []string{"R"}},
		"R": {Status: ops.StatusOpen, Parent: "E"},
	}
	assert.Empty(t, TreeConsistencyViolations(good))
	assert.False(t, wouldViolateTreeConsistency("R", good))

	before := Graph{
		"E":   {Status: ops.StatusMerged},
		"R":   {Status: ops.StatusDone},
		"RC1": {Status: ops.StatusDone},
		"RC3": {Status: ops.StatusMerged},
	}
	afterFlat := Graph{
		"E":   {Status: ops.StatusOpen},
		"R":   {Status: ops.StatusCancelled},
		"RC1": {Status: ops.StatusCancelled},
		"RC3": {Status: ops.StatusOpen},
	}
	destroyed := FinishedWorkDestroyed(before, afterFlat, map[string]bool{"E": true})
	assert.Contains(t, strings.Join(destroyed, ";"), "R finished work destroyed")
	assert.Contains(t, strings.Join(destroyed, ";"), "RC1 finished work destroyed")
	assert.Contains(t, strings.Join(destroyed, ";"), "RC3 un-merged")

	afterReopen := Graph{
		"E":   {Status: ops.StatusOpen},
		"R":   {Status: ops.StatusDone},
		"RC1": {Status: ops.StatusDone},
		"RC3": {Status: ops.StatusMerged},
	}
	assert.Empty(t, FinishedWorkDestroyed(before, afterReopen, map[string]bool{"E": true}))
}

func TestRenderOrderNotAlphaSorted_REQ_TOPTIER_S18_T4(t *testing.T) {
	t.Parallel()
	g := Graph{
		"E": {Status: ops.StatusMerged, Children: []string{"Z", "A"}},
		"Z": {Status: ops.StatusDone, Parent: "E"},
		"A": {Status: ops.StatusOpen, Parent: "E"},
	}
	plan := remediationsPlan("Z", g, PlanOpts{})
	got := plan.RenderNextActions()
	require.GreaterOrEqual(t, len(got), 1)
	assert.Equal(t, "arm reopen --issue E", got[0], "single alternative renders without Option label")
	assert.NotContains(t, got, "Option A:")
	assert.NotContains(t, got, "Option B:", "done Z has no open cancel targets")
	assert.NotContains(t, got, "arm transition --issue Z --to cancelled")
	eKids := healthyDescendantOrLeafSteps("E", g["E"], g)
	require.GreaterOrEqual(t, len(eKids), 2)
	joined := ""
	for _, s := range eKids {
		joined += s.Argv + "\n"
	}
	zi := strings.Index(joined, "Z")
	ai := strings.Index(joined, "A")
	require.GreaterOrEqual(t, zi, 0)
	require.GreaterOrEqual(t, ai, 0)
	assert.Less(t, zi, ai, "model order follows children slice, not alpha")
}

// TestTreeRepairPlan_NeverCancelsDone_REQ_TOPTIER_S18_T4 is the PJ fail-on-old
// repro: E merged, child R done with base+tip → Option B must not cancel R.
func TestTreeRepairPlan_NeverCancelsDone_REQ_TOPTIER_S18_T4(t *testing.T) {
	t.Parallel()
	g := Graph{
		"E": {Status: ops.StatusMerged, Children: []string{"R"}},
		"R": {Status: ops.StatusDone, Parent: "E", Base: "aaa111", Tip: "bbb222"},
	}
	plan := remediationsPlan("R", g, PlanOpts{})
	require.Len(t, plan.Alternatives, 1)
	assert.Equal(t, []string{"arm reopen --issue E"}, plan.Alternatives[0].RunnableCommands())
	for _, alt := range plan.Alternatives {
		for _, cmd := range alt.RunnableCommands() {
			assert.NotContains(t, cmd, "--to cancelled",
				"treeRepairPlan must never cancelTargets a done node; got %q", cmd)
			assert.NotEqual(t, "arm transition --issue R --to cancelled --force", cmd)
		}
	}
	assert.Empty(t, cancelTargetsFor("R", g), "done subject yields empty cancelTargets")
}

func assertOptionOwnLines(t *testing.T, got []string, option rune, cmds ...string) {
	t.Helper()
	label := optionLabel(int(option - 'A'))
	idx := -1
	for i, s := range got {
		if s == label {
			idx = i
			break
		}
	}
	require.GreaterOrEqual(t, idx, 0, "missing %s in %v", label, got)
	require.True(t, isOptionLabel(got[idx]), "%q must be a standalone Option label", got[idx])
	for i, cmd := range cmds {
		require.Less(t, idx+1+i, len(got), "missing step after %s", label)
		assert.Equal(t, cmd, got[idx+1+i], "step %d after %s", i, label)
		assert.False(t, strings.HasPrefix(got[idx+1+i], "Option "),
			"argv must not carry Option prefix: %q", got[idx+1+i])
	}
}

func TestFilterDecideKeepsGuidanceAndDropsRefusedCommands_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	g := Graph{"T": {Status: ops.StatusDone}}
	p := plan{MoreSteps: []step{
		{Kind: stepGuidance, Argv: "guidance line"},
		{Kind: stepCommand, Argv: "arm doctor"},
		{Kind: stepRequiredInput, Argv: "arm review record --issue T"},
	}}
	opts := PlanOpts{Decide: func(string, Graph) error { return fmt.Errorf("refuse") }}
	out := filterDecideRefused(g, p, opts)
	require.Len(t, out.MoreSteps, 1)
	assert.Equal(t, "guidance line", out.MoreSteps[0].Argv)

	alt := alternative{Steps: []step{
		{Kind: stepGuidance, Argv: "prose"},
		{Kind: stepCommand, Argv: "arm doctor"},
		{Kind: stepRequiredInput, Argv: "arm review record --issue T"},
	}}
	ok := alternativeSequenceOK(g, alt, func(argv string, _ Graph) error {
		if argv != "arm doctor" && argv != "arm review record --issue T" {
			return fmt.Errorf("decided %s", argv)
		}
		return nil
	}, PlanOpts{})
	assert.True(t, ok)
}

func TestClaimMoreStepDroppedWhenDecideAllowsIt_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	g := Graph{
		"E": {Status: ops.StatusMerged, Children: []string{"C"}},
		"C": {Status: ops.StatusClaimed, Parent: "E"},
	}
	p := plan{MoreSteps: []step{{Kind: stepCommand, Argv: "arm claim --issue C --worktree"}}}
	opts := PlanOpts{Decide: func(string, Graph) error { return nil }}
	out := filterDecideRefused(g, p, opts)
	for _, step := range out.MoreSteps {
		assert.NotContains(t, step.Argv, "arm claim")
	}
}

func TestClaimRefusalAndCoveringStopEdges_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	open := Graph{"T": {Status: ops.StatusOpen}}
	assert.Nil(t, ClaimRefusal("T", open, PlanOpts{}))

	under := Graph{
		"E": {Status: ops.StatusMerged, Children: []string{"M"}},
		"M": {Status: ops.StatusMerged, Parent: "E"},
	}
	acts := ClaimRefusal("M", under, PlanOpts{})
	require.NotEmpty(t, acts)
	assert.Contains(t, acts, treeRepairGuidance)

	_, _, _, _, _, ok := CoveringStop(nil, nil, []string{"missing"})
	assert.False(t, ok)
	root, issueID, pr, step, kind, ok := CoveringStop([]ops.PromotionStop{{
		Action: ops.PromotionStopTrip, TreeRoot: "epic", IssueID: "task", PR: "9", Step: "land", Kind: "missing-assessment",
	}}, nil, []string{"task"})
	require.True(t, ok)
	assert.Equal(t, "epic", root)
	assert.Equal(t, "task", issueID)
	assert.Equal(t, "9", pr)
	assert.Equal(t, "land", step)
	assert.Equal(t, "missing-assessment", kind)
}
