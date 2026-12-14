package main

import (
	"fmt"
	"strings"

	"github.com/scullxbones/armature/internal/promotion"
)

const scopeKindNone = "no-scope"

// scopeAncestorFunc reports whether ancestor is an ancestor of descendant
// (a commit is an ancestor of itself). A missing object is the caller's
// choice; deriveScope forwards errors.
type scopeAncestorFunc func(ancestor, descendant string) (bool, error)

type scopeIssue struct {
	ID          string
	Status      string
	Base        string
	Tip         string
	Children    []string
	Assessments []promotion.AssessmentFact
}

type scopeInput struct {
	Head           string
	Boundary       string
	BoundaryRef    string
	IntegrationRef string
	Issues         []scopeIssue
	Ancestor       scopeAncestorFunc
}

// scopeDelivery is one promotion-ready invocation: leaves that share a
// recorded delivery base. Assessed is true when any leaf has an attestation
// keyed by (Base, Head) — the PR head, not an older recorded tip.
type scopeDelivery struct {
	Base     string
	IssueIDs []string
	Assessed bool
}

type scopeResult struct {
	Kind       string
	Stacked    bool
	Deliveries []scopeDelivery
}

// deriveScope applies the ancestor checks PlanScope names and returns the grouping.
func deriveScope(in scopeInput) (scopeResult, error) {
	facts := scopeFacts(in)
	plan := promotion.PlanScope(facts)
	if plan.Err != nil {
		return scopeResult{}, plan.Err
	}
	if in.Ancestor == nil {
		return scopeResult{}, fmt.Errorf("promotion-ready: ancestor check is required")
	}
	for {
		if plan.Place == nil {
			return scopeResultFrom(plan), nil
		}
		inRange, err := in.Ancestor(plan.Place.Ancestor, plan.Place.Descendant)
		facts.Checks = append(facts.Checks, promotion.ScopeCheck{
			IssueID: plan.Place.IssueID,
			Against: plan.Place.Against,
			InRange: inRange,
			Err:     err,
		})
		plan = promotion.PlanScope(facts)
		if plan.Err != nil {
			return scopeResult{}, plan.Err
		}
	}
}

func scopeFacts(in scopeInput) promotion.ScopeFacts {
	issues := make([]promotion.IssueFacts, len(in.Issues))
	for i, iss := range in.Issues {
		issues[i] = promotion.IssueFacts{
			ID:                     iss.ID,
			Status:                 iss.Status,
			Children:               iss.Children,
			Base:                   iss.Base,
			Tip:                    iss.Tip,
			AssessmentAttestations: iss.Assessments,
		}
	}
	return promotion.ScopeFacts{
		Head:           in.Head,
		Boundary:       in.Boundary,
		BoundaryRef:    in.BoundaryRef,
		IntegrationRef: in.IntegrationRef,
		Issues:         issues,
	}
}

func scopeResultFrom(plan promotion.ScopePlan) scopeResult {
	res := scopeResult{Kind: plan.Kind, Stacked: plan.Stacked}
	for _, delivery := range plan.Deliveries {
		res.Deliveries = append(res.Deliveries, scopeDelivery{
			Base:     delivery.Base,
			IssueIDs: append([]string(nil), delivery.IssueIDs...),
			Assessed: delivery.Assessed,
		})
	}
	return res
}

func formatScope(in scopeInput, res scopeResult) string {
	integration := strings.TrimSpace(in.IntegrationRef)
	if integration == "" {
		integration = "main"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "promotion-scope: kind=%s head=%s boundary=%s boundary_ref=%s stacked=%t integration=%s\n",
		res.Kind, in.Head, in.Boundary, in.BoundaryRef, res.Stacked, integration)
	if res.Kind == scopeKindNone {
		b.WriteString("promotion-scope: no ID-scoped delivery; pass is not a bypass of R2/R3/R4 " +
			"because arm land promotes only done leaves whose tip is in this range and there are none\n")
		return b.String()
	}
	if res.Stacked {
		fmt.Fprintf(&b, "promotion-scope: stacked base ref %s is not integration %s; pass/fail is still R2/R3/R4 on each recorded delivery base at this head\n",
			in.BoundaryRef, integration)
	}
	for _, d := range res.Deliveries {
		fmt.Fprintf(&b, "promotion-scope: delivery base=%s issues=%s assessed=%t\n",
			d.Base, strings.Join(d.IssueIDs, ","), d.Assessed)
	}
	return b.String()
}
