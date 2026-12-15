package main

import (
	"testing"

	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/promotion"
	"github.com/stretchr/testify/require"
)

// A TTL of 60 minutes expires at unix 3600 when the lease clocks are zero.
// now=0 would still treat that lease as live. The shell must sample the clock
// before the core sees it, so the foreign claim is allowed.
func TestRemediationDecideZeroNowSamplesClock_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	g := promotion.Graph{
		"C": {
			Status: ops.StatusClaimed, ClaimedBy: "other", ClaimToken: "tok",
			TTLMinutes: 60,
		},
	}
	err := remediationDecide(nil, "me", 0)("arm claim --issue C --worktree", g)
	require.NoError(t, err)
}
