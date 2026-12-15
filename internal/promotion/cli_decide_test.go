package promotion_test

import (
	"errors"
	"testing"

	"github.com/scullxbones/armature/internal/claim"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/promotion"
	"github.com/stretchr/testify/require"
)

func TestRemediationDecideIgnoresNonArmAndMissingIssue_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	d := promotion.RemediationDecide("me", 1_700_000_000, ownerBoom(t))
	g := promotion.Graph{
		"E": {Status: ops.StatusMerged, Children: []string{"C"}},
		"C": {Status: ops.StatusOpen, Parent: "E"},
	}
	for _, argv := range []string{"", "   ", "git status", "arm claim --worktree", "  not-arm claim --issue C --worktree"} {
		require.NoError(t, d(argv, g), argv)
	}
}

func TestRemediationDecideClaim_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	const now int64 = 1_700_000_000
	d := promotion.RemediationDecide("me", now, ownerBoom(t))

	open := promotion.Graph{"C": {Status: ops.StatusOpen}}
	require.NoError(t, d("  arm claim --issue C --worktree", open))
	require.NoError(t, d("arm reopen --issue C", open))

	underMerged := promotion.Graph{
		"E": {Status: ops.StatusMerged, Children: []string{"C"}},
		"C": liveClaim("other", now),
	}
	underMerged["C"] = withParent(underMerged["C"], "E")
	err := d("arm claim --issue C --worktree", underMerged)
	require.EqualError(t, err, "cannot claim C: under a merged ancestor (tree consistency)")
	require.EqualError(t, d("  arm claim --issue C --worktree", underMerged), "cannot claim C: under a merged ancestor (tree consistency)")

	foreign := promotion.Graph{"C": liveClaim("other", now)}
	err = d("arm claim --issue C --worktree", foreign)
	require.EqualError(t, err, "cannot claim C: foreign live lease held by other (claim --force only overrides scope overlap)")

	own := promotion.Graph{"C": liveClaim("me", now)}
	require.NoError(t, d("arm claim --issue C --worktree", own))

	expired := promotion.Graph{"C": expiredClaim("other", now)}
	require.NoError(t, d("arm claim --issue C --worktree", expired))
}

func TestRemediationDecideCancel_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	const now int64 = 1_700_000_000
	published := errors.New("published owner")
	owner := func(issue string) error {
		if issue != "C" {
			t.Fatalf("owner issue %s", issue)
		}
		return published
	}

	open := promotion.Graph{"C": {Status: ops.StatusOpen, ClaimedBy: "other"}}
	require.NoError(t, promotion.RemediationDecide("me", now, owner)("arm transition --issue C --to cancelled --force", open))

	claimed := promotion.Graph{"C": liveClaim("me", now)}
	require.ErrorIs(t, promotion.RemediationDecide("me", now, owner)("arm transition --issue C --to cancelled --force", claimed), published)
	require.NoError(t, promotion.RemediationDecide("me", now, nil)("arm transition --issue C --to cancelled --force", claimed))
	allow := func(string) error { return nil }
	require.NoError(t, promotion.RemediationDecide("me", now, allow)("arm transition --issue C --to cancelled --force", promotion.Graph{"C": liveClaim("other", now)}))

	inProgress := promotion.Graph{"C": liveClaim("other", now)}
	inProgress["C"] = withStatus(inProgress["C"], ops.StatusInProgress)
	require.ErrorIs(t, promotion.RemediationDecide("me", now, owner)("arm transition --issue C --to cancelled --force", inProgress), published)

	lease := promotion.RemediationDecide("me", now, nil)
	require.ErrorIs(t, lease("arm transition --issue C --to cancelled --force", promotion.Graph{"C": liveClaim("other", now)}), claim.ErrNotClaimOwner)
	require.ErrorIs(t, lease("arm transition --issue C --to cancelled --force", promotion.Graph{"C": expiredClaim("other", now)}), claim.ErrNotClaimOwner)
	require.NoError(t, lease("arm transition --issue C --to cancelled --force", promotion.Graph{"C": expiredClaim("me", now)}))
	require.NoError(t, lease("arm transition --issue C --to cancelled --force", promotion.Graph{"C": expiredClaim("", now)}))
	require.NoError(t, promotion.RemediationDecide("", now, nil)("arm transition --issue C --to cancelled --force", promotion.Graph{"C": expiredClaim("other", now)}))
	require.ErrorIs(t, promotion.RemediationDecide("", now, nil)("arm transition --issue C --to cancelled --force", promotion.Graph{"C": liveClaim("other", now)}), claim.ErrNotClaimOwner)
}

func ownerBoom(t *testing.T) func(string) error {
	t.Helper()
	return func(issue string) error {
		t.Fatalf("owner called for %s", issue)
		return nil
	}
}

func liveClaim(holder string, now int64) promotion.Node {
	return promotion.Node{
		Status: ops.StatusClaimed, ClaimedBy: holder, ClaimToken: "tok",
		ClaimedAt: now - 10, LastActivity: now - 10, TTLMinutes: 60,
	}
}

func expiredClaim(holder string, now int64) promotion.Node {
	return promotion.Node{
		Status: ops.StatusClaimed, ClaimedBy: holder, ClaimToken: "tok",
		ClaimedAt: now - 4000, LastActivity: now - 4000, TTLMinutes: 1,
	}
}

func withParent(n promotion.Node, parent string) promotion.Node {
	n.Parent = parent
	return n
}

func withStatus(n promotion.Node, status string) promotion.Node {
	n.Status = status
	return n
}
