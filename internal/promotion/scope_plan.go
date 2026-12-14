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
	scopeAgainstHead     = "head"
	scopeAgainstBoundary = "boundary"
	scopeIntegrationMain = "main"
)

// ScopeFacts is the promotion-ready scope decision. Checks are the ancestor
// results the shell has already applied. Against is an opaque token: the
// shell copies it from ScopePlace onto ScopeCheck and does not interpret it.
type ScopeFacts struct {
	Head           string
	Boundary       string
	BoundaryRef    string
	IntegrationRef string
	Issues         []IssueFacts
	Checks         []ScopeCheck
}

// ScopeCheck is one ancestor result for a candidate tip.
type ScopeCheck struct {
	IssueID string
	Against string
	InRange bool
	Err     error
}

// ScopePlace is the next ancestor check the shell applies.
type ScopePlace struct {
	IssueID    string
	Ancestor   string
	Descendant string
	Against    string
}

// ScopeDelivery is one promotion-ready invocation: done leaves that share a
// recorded delivery base. Assessed is true when any of those leaves has an
// attestation keyed by (Base, Head) — the pull-request head, not an older tip.
type ScopeDelivery struct {
	Base     string
	IssueIDs []string
	Assessed bool
}

// ScopePlan is the next scope effect, or the finished grouping when Place is nil.
type ScopePlan struct {
	Place      *ScopePlace
	Err        error
	Kind       string
	Stacked    bool
	Deliveries []ScopeDelivery
}

// PlanScope decides the next ancestor check, or the deliveries in Head..Boundary.
// It does not read git, the clock, or the filesystem.
func PlanScope(f ScopeFacts) ScopePlan {
	if err := scopeRequired(f); err != nil {
		return ScopePlan{Err: err}
	}
	if plan, wait := nextPlacement(f); wait {
		return plan
	}
	return finishScope(f)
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

func nextPlacement(f ScopeFacts) (ScopePlan, bool) {
	seen := map[string]bool{}
	for _, iss := range f.Issues {
		if !scopeCandidate(iss, seen) {
			continue
		}
		if plan, wait := placeCandidate(f, iss); wait {
			return plan, true
		}
	}
	return ScopePlan{}, false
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

func placeCandidate(f ScopeFacts, iss IssueFacts) (ScopePlan, bool) {
	tip := strings.TrimSpace(iss.Tip)
	if plan, wait := placeAgainst(f, iss.ID, tip, f.Head, scopeAgainstHead); wait {
		return plan, true
	}
	head, _ := placed(f, iss.ID, scopeAgainstHead)
	if head.Err != nil {
		return ScopePlan{Err: placeErr(iss.ID, head.Err)}, true
	}
	if !head.InRange {
		return ScopePlan{}, false
	}
	if plan, wait := placeAgainst(f, iss.ID, tip, f.Boundary, scopeAgainstBoundary); wait {
		return plan, true
	}
	boundary, _ := placed(f, iss.ID, scopeAgainstBoundary)
	if boundary.Err != nil {
		return ScopePlan{Err: placeErr(iss.ID, boundary.Err)}, true
	}
	return ScopePlan{}, false
}

func placeAgainst(f ScopeFacts, id, tip, descendant, against string) (ScopePlan, bool) {
	if _, ok := placed(f, id, against); ok {
		return ScopePlan{}, false
	}
	return ScopePlan{Place: &ScopePlace{
		IssueID:    id,
		Ancestor:   tip,
		Descendant: descendant,
		Against:    against,
	}}, true
}

func placed(f ScopeFacts, id, against string) (ScopeCheck, bool) {
	for _, check := range f.Checks {
		if check.IssueID == id && check.Against == against {
			return check, true
		}
	}
	return ScopeCheck{}, false
}

func placeErr(id string, err error) error {
	return fmt.Errorf("promotion-ready: place tip of %s: %w", id, err)
}

func finishScope(f ScopeFacts) ScopePlan {
	groups := map[string][]string{}
	assessed := map[string]bool{}
	seen := map[string]bool{}
	for _, iss := range f.Issues {
		if !scopeCandidate(iss, seen) {
			continue
		}
		if err := addDelivery(f, iss, groups, assessed); err != nil {
			return ScopePlan{Err: err}
		}
	}
	deliveries := scopeDeliveries(groups, assessed)
	kind := scopeKindNone
	if len(deliveries) > 0 {
		kind = scopeKindScoped
	}
	return ScopePlan{Kind: kind, Stacked: scopeStacked(f), Deliveries: deliveries}
}

func addDelivery(f ScopeFacts, iss IssueFacts, groups map[string][]string, assessed map[string]bool) error {
	head, _ := placed(f, iss.ID, scopeAgainstHead)
	if !head.InRange {
		return nil
	}
	boundary, _ := placed(f, iss.ID, scopeAgainstBoundary)
	if boundary.InRange {
		return nil
	}
	base := strings.TrimSpace(iss.Base)
	if base == "" {
		return fmt.Errorf(
			"promotion-ready: %s has tip %s in %s..%s but no recorded delivery base",
			iss.ID, strings.TrimSpace(iss.Tip), f.Boundary, f.Head,
		)
	}
	groups[base] = append(groups[base], iss.ID)
	if hasScopeAssessment(iss.AssessmentAttestations, base, f.Head) {
		assessed[base] = true
	}
	return nil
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
