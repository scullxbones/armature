package promotion

import (
	"fmt"
	"sort"
	"strings"

	"github.com/scullxbones/armature/internal/ops"
)

const (
	scopeKindScoped      = "scoped"
	scopeKindNone        = "no-scope"
	scopeIntegrationMain = "main"
)

// ScopeDelivery is one promotion-ready invocation: done leaves that share a
// recorded delivery base. Assessed is true when any of those leaves has an
// attestation keyed by (Base, Head) — the pull-request head, not an older tip.
type ScopeDelivery struct {
	Base     string
	IssueIDs []string
	Assessed bool
}

type scopeRequest struct {
	head        string
	boundary    string
	boundaryRef string
	integration string
	issues      []IssueFacts
}

// DeriveScope groups done leaves whose tip is in head and not on boundary.
// ancestor reports whether the first SHA is an ancestor of the second, including
// equality. The walk asks for each candidate once: a tip outside head is not
// placed on boundary, and a missing delivery base is returned before the next leaf.
// It does not read git, the clock, or the filesystem.
// The result is the kind ("scoped" or "no-scope"), whether the base ref is stacked,
// and one ScopeDelivery per recorded base.
func DeriveScope(
	head, boundary, boundaryRef, integration string,
	issues []IssueFacts,
	ancestor func(ancestor, descendant string) (bool, error),
) (string, bool, []ScopeDelivery, error) {
	in := scopeRequest{
		head:        head,
		boundary:    boundary,
		boundaryRef: boundaryRef,
		integration: integration,
		issues:      issues,
	}
	if err := scopeRequired(in); err != nil {
		return "", false, nil, err
	}
	if ancestor == nil {
		return "", false, nil, fmt.Errorf("promotion-ready: ancestor check is required")
	}
	groups := map[string][]string{}
	assessed := map[string]bool{}
	seen := map[string]bool{}
	for _, iss := range in.issues {
		if !scopeCandidate(iss, seen) {
			continue
		}
		if err := scopeLeaf(in, iss, ancestor, groups, assessed); err != nil {
			return "", false, nil, err
		}
	}
	deliveries := scopeDeliveries(groups, assessed)
	kind := scopeKindNone
	if len(deliveries) > 0 {
		kind = scopeKindScoped
	}
	return kind, scopeStacked(in), deliveries, nil
}

func scopeRequired(in scopeRequest) error {
	if strings.TrimSpace(in.head) == "" {
		return fmt.Errorf("promotion-ready: head SHA is required")
	}
	if strings.TrimSpace(in.boundary) == "" {
		return fmt.Errorf("promotion-ready: boundary SHA is required")
	}
	return nil
}

func scopeCandidate(iss IssueFacts, seen map[string]bool) bool {
	if iss.id == "" || seen[iss.id] {
		return false
	}
	seen[iss.id] = true
	if iss.status != ops.StatusDone || len(iss.children) > 0 {
		return false
	}
	return strings.TrimSpace(iss.tip) != ""
}

func scopeLeaf(
	in scopeRequest,
	iss IssueFacts,
	ancestor func(string, string) (bool, error),
	groups map[string][]string,
	assessed map[string]bool,
) error {
	tip := strings.TrimSpace(iss.tip)
	inHead, err := ancestor(tip, in.head)
	if err != nil {
		return placeErr(iss.id, err)
	}
	if !inHead {
		return nil
	}
	onBoundary, err := ancestor(tip, in.boundary)
	if err != nil {
		return placeErr(iss.id, err)
	}
	if onBoundary {
		return nil
	}
	base := strings.TrimSpace(iss.base)
	if base == "" {
		return fmt.Errorf(
			"promotion-ready: %s has tip %s in %s..%s but no recorded delivery base",
			iss.id, tip, in.boundary, in.head,
		)
	}
	groups[base] = append(groups[base], iss.id)
	if hasScopeAssessment(iss.assessmentAttestations, base, in.head) {
		assessed[base] = true
	}
	return nil
}

func placeErr(id string, err error) error {
	return fmt.Errorf("promotion-ready: place tip of %s: %w", id, err)
}

func hasScopeAssessment(atts []assessmentFact, base, head string) bool {
	for _, att := range atts {
		if att.BaseSHA == base && att.HeadSHA == head {
			return true
		}
	}
	return false
}

func scopeDeliveries(groups map[string][]string, assessed map[string]bool) []ScopeDelivery {
	if len(groups) == 0 {
		return nil
	}
	bases := make([]string, 0, len(groups))
	for base := range groups {
		bases = append(bases, base)
	}
	sort.Strings(bases)
	out := make([]ScopeDelivery, 0, len(bases))
	for _, base := range bases {
		ids := append([]string(nil), groups[base]...)
		sort.Strings(ids)
		out = append(out, ScopeDelivery{Base: base, IssueIDs: ids, Assessed: assessed[base]})
	}
	return out
}

func scopeStacked(in scopeRequest) bool {
	if in.boundaryRef == "" {
		return false
	}
	return in.boundaryRef != scopeIntegration(in.integration)
}

func scopeIntegration(ref string) string {
	integration := strings.TrimSpace(ref)
	if integration == "" {
		return scopeIntegrationMain
	}
	return integration
}
