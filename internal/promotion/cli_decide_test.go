package promotion_test

import (
	"errors"
	"testing"

	"github.com/scullxbones/armature/internal/claim"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/promotion"
	"github.com/stretchr/testify/require"
)

const decideAt int64 = 1_700_000_000

func TestRemediationDecideIgnoresNonArmAndMissingIssue_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	d := promotion.RemediationDecide("me", decideAt, ownerBoom(t))
	g := promotion.Graph{
		"E": {Status: ops.StatusMerged, Children: []string{"C"}},
		"C": {Status: ops.StatusOpen, Parent: "E"},
	}
	ignored := []string{
		"",
		"   ",
		"git status",
		"arm claim --worktree",
		"  not-arm claim --issue C --worktree",
	}
	for _, argv := range ignored {
		require.NoError(t, d(argv, g), argv)
	}
}

func TestRemediationDecideClaim_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	d := promotion.RemediationDecide("me", decideAt, ownerBoom(t))

	open := promotion.Graph{"C": {Status: ops.StatusOpen}}
	require.NoError(t, d("  arm claim --issue C --worktree", open))
	require.NoError(t, d("arm reopen --issue C", open))

	underMerged := promotion.Graph{
		"E": {Status: ops.StatusMerged, Children: []string{"C"}},
		"C": withParent(liveClaim("other"), "E"),
	}
	const tree = "cannot claim C: under a merged ancestor (tree consistency)"
	require.EqualError(t, d("arm claim --issue C --worktree", underMerged), tree)
	require.EqualError(t, d("  arm claim --issue C --worktree", underMerged), tree)

	foreign := promotion.Graph{"C": liveClaim("other")}
	const lease = "cannot claim C: foreign live lease held by other (claim --force only overrides scope overlap)"
	require.EqualError(t, d("arm claim --issue C --worktree", foreign), lease)

	require.NoError(t, d("arm claim --issue C --worktree", promotion.Graph{"C": liveClaim("me")}))
	require.NoError(t, d("arm claim --issue C --worktree", promotion.Graph{"C": expiredClaim("other")}))
}

func TestRemediationDecideCancel_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	published := errors.New("published owner")
	owner := func(issue string) error {
		if issue != "C" {
			t.Fatalf("owner issue %s", issue)
		}
		return published
	}
	allow := func(string) error { return nil }

	open := promotion.Node{Status: ops.StatusOpen, ClaimedBy: "other"}
	require.NoError(t, cancel("me", owner, open))

	require.ErrorIs(t, cancel("me", owner, liveClaim("me")), published)
	require.NoError(t, cancel("me", nil, liveClaim("me")))
	require.NoError(t, cancel("me", allow, liveClaim("other")))

	require.ErrorIs(t, cancel("me", owner, inProgress("other")), published)

	require.ErrorIs(t, cancel("me", nil, liveClaim("other")), claim.ErrNotClaimOwner)
	require.ErrorIs(t, cancel("me", nil, expiredClaim("other")), claim.ErrNotClaimOwner)
	require.NoError(t, cancel("me", nil, expiredClaim("me")))
	require.NoError(t, cancel("me", nil, expiredClaim("")))
	require.NoError(t, cancel("", nil, expiredClaim("other")))
	require.ErrorIs(t, cancel("", nil, liveClaim("other")), claim.ErrNotClaimOwner)
}

func cancel(viewer string, owner func(string) error, node promotion.Node) error {
	d := promotion.RemediationDecide(viewer, decideAt, owner)
	return d("arm transition --issue C --to cancelled --force", promotion.Graph{"C": node})
}

func ownerBoom(t *testing.T) func(string) error {
	t.Helper()
	return func(issue string) error {
		t.Fatalf("owner called for %s", issue)
		return nil
	}
}

func liveClaim(holder string) promotion.Node {
	return promotion.Node{
		Status: ops.StatusClaimed, ClaimedBy: holder, ClaimToken: "tok",
		ClaimedAt: decideAt - 10, LastActivity: decideAt - 10, TTLMinutes: 60,
	}
}

func expiredClaim(holder string) promotion.Node {
	return promotion.Node{
		Status: ops.StatusClaimed, ClaimedBy: holder, ClaimToken: "tok",
		ClaimedAt: decideAt - 4000, LastActivity: decideAt - 4000, TTLMinutes: 1,
	}
}

func inProgress(holder string) promotion.Node {
	n := liveClaim(holder)
	n.Status = ops.StatusInProgress
	return n
}

func withParent(n promotion.Node, parent string) promotion.Node {
	n.Parent = parent
	return n
}
