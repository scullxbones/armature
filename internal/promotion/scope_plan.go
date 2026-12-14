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

// ScopeFacts is the promotion-ready scope decision. Ancestor checks are
// applied by the function passed to DeriveScope; this value stays plain data.
type ScopeFacts struct {
	Head           string
	Boundary       string
	BoundaryRef    string
	IntegrationRef string
	Issues         []IssueFacts
}

// ScopeDelivery is one promotion-ready invocation: done leaves that share a
// recorded delivery base. Assessed is true when any of those leaves has an
// attestation keyed by (Base, Head) — the pull-request head, not an older tip.
type ScopeDelivery struct {
	Base     string
	IssueIDs []string
	Assessed bool
}

// ScopePlan is the finished grouping of done leaves in Head..Boundary.
type ScopePlan struct {
	Kind       string
	Stacked    bool
	Deliveries []ScopeDelivery
}

// DeriveScope groups done leaves whose tip is in Head and not on Boundary.
// ancestor reports whether the first SHA is an ancestor of the second, including
// equality. The walk asks for each candidate once: a tip outside Head is not
// placed on Boundary, and a missing delivery base is returned before the next leaf.
// It does not read git, the clock, or the filesystem.
func DeriveScope(f ScopeFacts, ancestor func(ancestor, descendant string) (bool, error)) (ScopePlan, error) {
	if err := scopeRequired(f); err != nil {
		return ScopePlan{}, err
	}
	if ancestor == nil {
		return ScopePlan{}, fmt.Errorf("promotion-ready: ancestor check is required")
	}
	groups := map[string][]string{}
	assessed := map[string]bool{}
	seen := map[string]bool{}
	for _, iss := range f.Issues {
		if !scopeCandidate(iss, seen) {
			continue
		}
		if err := scopeLeaf(f, iss, ancestor, groups, assessed); err != nil {
			return ScopePlan{}, err
		}
	}
	deliveries := scopeDeliveries(groups, assessed)
	kind := scopeKindNone
	if len(deliveries) > 0 {
		kind = scopeKindScoped
	}
	return ScopePlan{Kind: kind, Stacked: scopeStacked(f), Deliveries: deliveries}, nil
}

func scopeRequired(f ScopeFacts) error {
	if strings.TrimSpace(f.Head) == "" {
		return fmt.Errorf("promotion-ready: head SHA is required")
	}
	if strings.TrimSpace(f.Boundary) == "" {
		return fmt.Errorf("promotion-ready: boundary SHA is required")
	}
	return nil
}

func scopeCandidate(iss IssueFacts, seen map[string]bool) bool {
	if iss.ID == "" || seen[iss.ID] {
		return false
	}
	seen[iss.ID] = true
	if iss.Status != ops.StatusDone || len(iss.Children) > 0 {
		return false
	}
	return strings.TrimSpace(iss.Tip) != ""
}

func scopeLeaf(f ScopeFacts, iss IssueFacts, ancestor func(string, string) (bool, error), groups map[string][]string, assessed map[string]bool) error {
	tip := strings.TrimSpace(iss.Tip)
	inHead, err := ancestor(tip, f.Head)
	if err != nil {
		return placeErr(iss.ID, err)
	}
	if !inHead {
		return nil
	}
	onBoundary, err := ancestor(tip, f.Boundary)
	if err != nil {
		return placeErr(iss.ID, err)
	}
	if onBoundary {
		return nil
	}
	base := strings.TrimSpace(iss.Base)
	if base == "" {
		return fmt.Errorf(
			"promotion-ready: %s has tip %s in %s..%s but no recorded delivery base",
			iss.ID, tip, f.Boundary, f.Head,
		)
	}
	groups[base] = append(groups[base], iss.ID)
	if hasScopeAssessment(iss.AssessmentAttestations, base, f.Head) {
		assessed[base] = true
	}
	return nil
}

func placeErr(id string, err error) error {
	return fmt.Errorf("promotion-ready: place tip of %s: %w", id, err)
}

func hasScopeAssessment(atts []AssessmentFact, base, head string) bool {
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

func scopeStacked(f ScopeFacts) bool {
	if f.BoundaryRef == "" {
		return false
	}
	return f.BoundaryRef != scopeIntegration(f.IntegrationRef)
}

func scopeIntegration(ref string) string {
	integration := strings.TrimSpace(ref)
	if integration == "" {
		return scopeIntegrationMain
	}
	return integration
}
