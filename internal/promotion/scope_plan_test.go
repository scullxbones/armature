package promotion

import (
	"errors"
	"testing"

	"github.com/scullxbones/armature/internal/ops"
	"github.com/stretchr/testify/require"
)

func TestPlanScopeRejectsBlankHeadAndBoundary_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	head := PlanScope(ScopeFacts{Head: " ", Boundary: "boundary"})
	require.EqualError(t, head.Err, "promotion-ready: head SHA is required")
	require.Nil(t, head.Place)

	both := PlanScope(ScopeFacts{Head: "", Boundary: ""})
	require.EqualError(t, both.Err, "promotion-ready: head SHA is required")

	boundary := PlanScope(ScopeFacts{Head: "head", Boundary: "\t"})
	require.EqualError(t, boundary.Err, "promotion-ready: boundary SHA is required")
}

func TestPlanScopeNoScopeFilters_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	head, boundary := "head", "boundary"
	oracle := &scopeOracle{ok: map[string]bool{
		boundary + " " + boundary: true,
		boundary + " " + head:     true,
		head + " " + head:         true,
	}, failDescendant: boundary}
	got := applyPlanScope(t, ScopeFacts{
		Head: head, Boundary: boundary, BoundaryRef: "feat/parent", IntegrationRef: "main",
		Issues: []IssueFacts{
			{ID: "on-base", Status: ops.StatusDone, Base: "older", Tip: boundary},
			{ID: "open", Status: ops.StatusOpen, Base: "older", Tip: head},
			{ID: "progress", Status: ops.StatusInProgress, Base: "older", Tip: head},
			{ID: "parent", Status: ops.StatusDone, Base: "older", Tip: head, Children: []string{"child"}},
			{ID: "no-tip", Status: ops.StatusDone, Base: "older"},
			{ID: "blank-tip", Status: ops.StatusDone, Base: "older", Tip: "  "},
			{ID: "", Status: ops.StatusDone, Base: "older", Tip: head},
			{ID: "outside", Status: ops.StatusDone, Base: "older", Tip: "  tip  "},
		},
	}, oracle.ancestor)
	require.NoError(t, got.Err)
	require.Equal(t, scopeKindNone, got.Kind)
	require.True(t, got.Stacked)
	require.Empty(t, got.Deliveries)
	require.NotContains(t, oracle.calls, "tip "+boundary)
	require.Contains(t, oracle.calls, "tip "+head)
}

func TestPlanScopeAncestorErrors_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")

	t.Run("head", func(t *testing.T) {
		t.Parallel()
		got := applyPlanScope(t, ScopeFacts{
			Head: "head", Boundary: "boundary",
			Issues: []IssueFacts{{ID: "task-01", Status: ops.StatusDone, Base: "b", Tip: "t"}},
		}, func(string, string) (bool, error) { return false, boom })
		require.EqualError(t, got.Err, "promotion-ready: place tip of task-01: boom")
	})

	t.Run("boundary", func(t *testing.T) {
		t.Parallel()
		got := applyPlanScope(t, ScopeFacts{
			Head: "head", Boundary: "boundary",
			Issues: []IssueFacts{{ID: "task-01", Status: ops.StatusDone, Base: "b", Tip: "t"}},
		}, func(_, descendant string) (bool, error) {
			if descendant == "head" {
				return true, nil
			}
			return false, boom
		})
		require.EqualError(t, got.Err, "promotion-ready: place tip of task-01: boom")
	})

	t.Run("same sha still checks twice", func(t *testing.T) {
		t.Parallel()
		n := 0
		got := applyPlanScope(t, ScopeFacts{
			Head: "sha", Boundary: "sha",
			Issues: []IssueFacts{{ID: "task-01", Status: ops.StatusDone, Base: "b", Tip: "t"}},
		}, func(string, string) (bool, error) {
			n++
			if n == 2 {
				return false, boom
			}
			return true, nil
		})
		require.Equal(t, 2, n)
		require.EqualError(t, got.Err, "promotion-ready: place tip of task-01: boom")
	})
}

func TestPlanScopeMissingBase_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	ancestor := func(ancestor, descendant string) (bool, error) {
		return ancestor == "head" && descendant != "boundary", nil
	}
	got := applyPlanScope(t, ScopeFacts{
		Head: " head ", Boundary: "boundary",
		Issues: []IssueFacts{{ID: "task-01", Status: ops.StatusDone, Tip: " head "}},
	}, ancestor)
	require.EqualError(t, got.Err, "promotion-ready: task-01 has tip head in boundary.. head  but no recorded delivery base")

	blankBase := applyPlanScope(t, ScopeFacts{
		Head: "head", Boundary: "boundary",
		Issues: []IssueFacts{{ID: "task-01", Status: ops.StatusDone, Base: "  ", Tip: "head"}},
	}, ancestor)
	require.EqualError(t, blankBase.Err, "promotion-ready: task-01 has tip head in boundary..head but no recorded delivery base")
}

func TestPlanScopeGroupsDeliveries_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	head, boundary := "stacked-head", "parent-tip"
	parentTip := "parent-tip"
	got := applyPlanScope(t, ScopeFacts{
		Head: head, Boundary: boundary, BoundaryRef: "feat/parent", IntegrationRef: "main",
		Issues: []IssueFacts{
			{ID: "parent-leaf", Status: ops.StatusDone, Base: "main-base", Tip: parentTip},
			{ID: "dup", Status: ops.StatusDone, Base: "first-base", Tip: head},
			{ID: "dup", Status: ops.StatusDone, Base: "second-base", Tip: head},
			{
				ID: "stacked-leaf", Status: ops.StatusDone, Base: " parent-base ", Tip: head,
				AssessmentAttestations: []AssessmentFact{{BaseSHA: "parent-base", HeadSHA: head}},
			},
			{ID: "stacked-sibling", Status: ops.StatusDone, Base: "parent-base", Tip: head},
			{
				ID: "zeta", Status: ops.StatusDone, Base: "aaa-base", Tip: head,
				AssessmentAttestations: []AssessmentFact{{BaseSHA: "aaa-base", HeadSHA: "other-head"}},
			},
			{ID: "alpha", Status: ops.StatusDone, Base: "aaa-base", Tip: head},
		},
	}, func(ancestor, descendant string) (bool, error) {
		ok := map[string]bool{
			parentTip + " " + boundary: true,
			parentTip + " " + head:     true,
			head + " " + head:          true,
			head + " " + boundary:      false,
		}
		return ok[ancestor+" "+descendant], nil
	})
	require.NoError(t, got.Err)
	require.True(t, got.Stacked)
	require.Equal(t, scopeKindScoped, got.Kind)
	require.Equal(t, []ScopeDelivery{
		{Base: "aaa-base", IssueIDs: []string{"alpha", "zeta"}, Assessed: false},
		{Base: "first-base", IssueIDs: []string{"dup"}, Assessed: false},
		{Base: "parent-base", IssueIDs: []string{"stacked-leaf", "stacked-sibling"}, Assessed: true},
	}, got.Deliveries)
}

func TestPlanScopeStacked_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	leaf := []IssueFacts{{ID: "leaf", Status: ops.StatusDone, Base: "base", Tip: "head"}}
	ancestor := func(ancestor, descendant string) (bool, error) {
		return ancestor == "head" && descendant == "head", nil
	}

	cases := []struct {
		name        string
		boundaryRef string
		integration string
		stacked     bool
	}{
		{name: "empty ref", boundaryRef: "", integration: "develop", stacked: false},
		{name: "matches default", boundaryRef: "main", integration: "", stacked: false},
		{name: "trimmed integration", boundaryRef: "main", integration: " main ", stacked: false},
		{name: "other ref", boundaryRef: "feat/parent", integration: "main", stacked: true},
		{name: "untrimmed ref", boundaryRef: " main", integration: "main", stacked: true},
		{name: "custom integration", boundaryRef: "develop", integration: "develop", stacked: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := applyPlanScope(t, ScopeFacts{
				Head: "head", Boundary: "boundary", BoundaryRef: tc.boundaryRef, IntegrationRef: tc.integration,
				Issues: leaf,
			}, ancestor)
			require.NoError(t, got.Err)
			require.Equal(t, tc.stacked, got.Stacked)
			require.Equal(t, scopeKindScoped, got.Kind)
		})
	}
}

type scopeOracle struct {
	ok             map[string]bool
	failDescendant string
	calls          []string
}

func (o *scopeOracle) ancestor(ancestor, descendant string) (bool, error) {
	o.calls = append(o.calls, ancestor+" "+descendant)
	if o.failDescendant != "" && descendant == o.failDescendant && ancestor != "boundary" {
		return false, errors.New("boundary asked")
	}
	return o.ok[ancestor+" "+descendant], nil
}

func applyPlanScope(t *testing.T, facts ScopeFacts, ancestor func(string, string) (bool, error)) ScopePlan {
	t.Helper()
	plan := PlanScope(facts)
	if plan.Err != nil {
		return plan
	}
	for n := 0; n < 64; n++ {
		if plan.Place == nil {
			return plan
		}
		inRange, err := ancestor(plan.Place.Ancestor, plan.Place.Descendant)
		facts.Checks = append(facts.Checks, ScopeCheck{
			IssueID: plan.Place.IssueID,
			Against: plan.Place.Against,
			InRange: inRange,
			Err:     err,
		})
		plan = PlanScope(facts)
		if plan.Err != nil {
			return plan
		}
	}
	t.Fatal("plan did not finish")
	return ScopePlan{}
}
