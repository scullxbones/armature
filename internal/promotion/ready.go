package promotion

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/scullxbones/armature/internal/ops"
)

// ReadyIssue is the borrowed contract + assessment facts CheckReady needs.
// Callers build it with NewReadyIssue.
type ReadyIssue struct {
	definitionOfDone string
	acceptance       json.RawMessage
	assessments      []assessmentFact
}

// NewReadyIssue copies one issue contract. baseHeads are attestation (base, head) pairs.
func NewReadyIssue(dod string, acceptance json.RawMessage, baseHeads [][2]string) ReadyIssue {
	issue := ReadyIssue{definitionOfDone: dod, acceptance: append(json.RawMessage(nil), acceptance...)}
	for _, pair := range baseHeads {
		issue.assessments = append(issue.assessments, assessmentFact{BaseSHA: pair[0], HeadSHA: pair[1]})
	}
	return issue
}

// readyInput is the verify-only promotion-ready check (ADR 0026 N1 poka-yoke).
// It never authors assessments or runs a model.
// ActionsRunID, when set, requires the R2 evidence to carry that GitHub
// Actions run id in addition to PromotionReadyEvidence. Empty leaves the
// predicate unchanged.
type readyInput struct {
	BaseSHA      string
	HeadSHA      string // current delivery tip; stale assessments must not pass
	IssueIDs     []string
	Issues       map[string]ReadyIssue
	GateEvidence []ops.GateEvidence
	Stops        []activeStop // armed jidoka stops (ADR 0026)
	Graph        Graph        // issue tree for stop coverage; optional
	ActionsRunID string
}

// checkReady verifies R2/R3/R4 for the requested scopes at HeadSHA.
func checkReady(in readyInput) error {
	if in.HeadSHA == "" {
		return fmt.Errorf("promotion-ready: head SHA is required")
	}
	if in.BaseSHA == "" {
		return fmt.Errorf("promotion-ready: base SHA is required")
	}
	if len(in.IssueIDs) == 0 {
		return fmt.Errorf("promotion-ready: at least one issue scope is required")
	}
	if err := checkJidokaStops(in); err != nil {
		return err
	}
	if !hasCIFullGateEvidence(in.GateEvidence, in.HeadSHA, in.ActionsRunID) {
		if in.ActionsRunID != "" {
			return fmt.Errorf("promotion-ready: missing CI gate evidence for head %s from actions run %s (profile=full)", in.HeadSHA, in.ActionsRunID)
		}
		return fmt.Errorf("promotion-ready: missing CI gate evidence for head %s (profile=full)", in.HeadSHA)
	}
	for _, id := range in.IssueIDs {
		issue, ok := in.Issues[id]
		if !ok {
			return fmt.Errorf("promotion-ready: unknown scope %q", id)
		}
		if emptyContract(issue.definitionOfDone, issue.acceptance) {
			return fmt.Errorf("promotion-ready: empty contract on %s", id)
		}
	}
	if !hasDeliveryAssessment(in.Issues, in.IssueIDs, in.BaseSHA, in.HeadSHA) {
		return fmt.Errorf("promotion-ready: no valid assessment for delivery (%s, %s)", in.BaseSHA, in.HeadSHA)
	}
	return nil
}

func hasCIFullGateEvidence(evs []ops.GateEvidence, headSHA, actionsRunID string) bool {
	for _, ev := range evs {
		if !ev.PromotionReadyEvidence(headSHA) {
			continue
		}
		if actionsRunID != "" && ev.ActionsRunID != actionsRunID {
			continue
		}
		return true
	}
	return false
}

func hasDeliveryAssessment(issues map[string]ReadyIssue, ids []string, base, tip string) bool {
	for _, id := range ids {
		issue, ok := issues[id]
		if !ok {
			continue
		}
		for _, att := range issue.assessments {
			if att.BaseSHA == base && att.HeadSHA == tip {
				return true
			}
		}
	}
	return false
}

func emptyContract(dod string, acceptance json.RawMessage) bool {
	if strings.TrimSpace(dod) == "" {
		return true
	}
	trimmed := bytes.TrimSpace(acceptance)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return true
	}
	var arr []json.RawMessage
	if err := json.Unmarshal(trimmed, &arr); err == nil && len(arr) == 0 {
		return true
	}
	return false
}
