package promotion

import (
	"fmt"
	"strings"

	"github.com/scullxbones/armature/internal/claim"
	"github.com/scullxbones/armature/internal/ops"
)

// RemediationDecide is the predicate PlanOpts.Decide uses for one suggested
// arm argv. now is unix seconds. owner, when non-nil, is the published-owner
// check for cancelling a claimed or in-progress issue. A nil owner uses the
// lease on the graph: a live foreign holder and an expired foreign holder
// both refuse. The caller samples now; this function does not read the clock.
func RemediationDecide(viewer string, now int64, owner func(issue string) error) func(argv string, g Graph) error {
	return func(argv string, g Graph) error {
		return remediationArgv(viewer, now, owner, argv, g)
	}
}

func remediationArgv(viewer string, now int64, owner func(issue string) error, argv string, g Graph) error {
	argv = strings.TrimSpace(argv)
	if !strings.HasPrefix(argv, "arm ") {
		return nil
	}
	issue := issueFlag(argv)
	if issue == "" {
		return nil
	}
	switch {
	case strings.Contains(argv, "arm claim "):
		return remediationClaim(issue, g, viewer, now)
	case strings.Contains(argv, "--to cancelled"):
		return remediationCancel(issue, g[issue], viewer, now, owner)
	default:
		return nil
	}
}

func remediationClaim(issue string, g Graph, viewer string, now int64) error {
	if wouldViolateTreeConsistency(issue, g) {
		return fmt.Errorf("cannot claim %s: under a merged ancestor (tree consistency)", issue)
	}
	held := g[issue].lease()
	if claim.ForeignLiveLeaseBlocks(held, viewer, now) {
		return fmt.Errorf("cannot claim %s: foreign live lease held by %s (claim --force only overrides scope overlap)", issue, held.Holder)
	}
	return nil
}

func remediationCancel(issue string, node Node, viewer string, now int64, owner func(issue string) error) error {
	switch node.Status {
	case ops.StatusClaimed, ops.StatusInProgress:
		if owner != nil {
			return owner(issue)
		}
		return remediationCancelLease(node.lease(), viewer, now)
	default:
		return nil
	}
}

func remediationCancelLease(held claim.Lease, viewer string, now int64) error {
	if claim.ForeignLiveLeaseBlocks(held, viewer, now) {
		return claim.ErrNotClaimOwner
	}
	if held.Holder != "" && viewer != "" && held.Holder != viewer {
		return claim.ErrNotClaimOwner
	}
	return nil
}
