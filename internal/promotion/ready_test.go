package promotion

import (
	"encoding/json"
	"testing"

	"github.com/scullxbones/armature/internal/ops"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckReady_EmptyContractFails_REQ_480(t *testing.T) {
	t.Parallel()
	base, tip := "base1", "tip1"
	err := checkReady(readyInput{
		BaseSHA: base,
		HeadSHA: tip,
		Issues: map[string]ReadyIssue{
			"task-empty": {
				definitionOfDone: "",
				acceptance:       json.RawMessage(`["done"]`),
				assessments:      []assessmentFact{{BaseSHA: base, HeadSHA: tip}},
			},
		},
		IssueIDs:     []string{"task-empty"},
		GateEvidence: []ops.GateEvidence{ciFullEvidence(tip)},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "empty contract")
}

func TestCheckReady_UnknownScopeFails_REQ_480(t *testing.T) {
	t.Parallel()
	err := checkReady(readyInput{
		BaseSHA:      "base1",
		HeadSHA:      "tip1",
		Issues:       map[string]ReadyIssue{},
		IssueIDs:     []string{"task-missing"},
		GateEvidence: []ops.GateEvidence{ciFullEvidence("tip1")},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unknown scope")
}

func TestCheckReady_MissingCIGateEvidenceFails_REQ_480(t *testing.T) {
	t.Parallel()
	base, tip := "base1", "tip1"
	err := checkReady(readyInput{
		BaseSHA: base,
		HeadSHA: tip,
		Issues: map[string]ReadyIssue{
			"task-01": {
				definitionOfDone: "ship it",
				acceptance:       json.RawMessage(`["ok"]`),
				assessments:      []assessmentFact{{BaseSHA: base, HeadSHA: tip}},
			},
		},
		IssueIDs: []string{"task-01"},
		GateEvidence: []ops.GateEvidence{{
			Profile: "full",
			HeadSHA: tip,
			Exit:    0,
			CI:      false,
		}},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "gate evidence")
}

func TestCheckReady_StaleHeadAssessmentFails_REQ_480(t *testing.T) {
	t.Parallel()
	base, oldTip, newTip := "base1", "tip-old", "tip-new"
	err := checkReady(readyInput{
		BaseSHA: base,
		HeadSHA: newTip,
		Issues: map[string]ReadyIssue{
			"task-01": {
				definitionOfDone: "ship it",
				acceptance:       json.RawMessage(`["ok"]`),
				assessments:      []assessmentFact{{BaseSHA: base, HeadSHA: oldTip}},
			},
		},
		IssueIDs:     []string{"task-01"},
		GateEvidence: []ops.GateEvidence{ciFullEvidence(newTip)},
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "assessment")
}

func TestCheckReady_FreshPass_REQ_480(t *testing.T) {
	t.Parallel()
	base, tip := "base1", "tip1"
	err := checkReady(readyInput{
		BaseSHA: base,
		HeadSHA: tip,
		Issues: map[string]ReadyIssue{
			"task-01": {
				definitionOfDone: "ship it",
				acceptance:       json.RawMessage(`["ok"]`),
				assessments:      []assessmentFact{{BaseSHA: base, HeadSHA: tip}},
			},
		},
		IssueIDs:     []string{"task-01"},
		GateEvidence: []ops.GateEvidence{ciFullEvidence(tip)},
	})
	require.NoError(t, err)
}

func TestCheckReady_SharedDiffOneAssessmentSeveralLeaves_REQ_480(t *testing.T) {
	t.Parallel()
	base, tip := "base-shared", "tip-shared"
	err := checkReady(readyInput{
		BaseSHA: base,
		HeadSHA: tip,
		Issues: map[string]ReadyIssue{
			"leaf-a": {
				definitionOfDone: "a done",
				acceptance:       json.RawMessage(`["a"]`),
				assessments:      nil,
			},
			"leaf-b": {
				definitionOfDone: "b done",
				acceptance:       json.RawMessage(`["b"]`),
				assessments:      []assessmentFact{{BaseSHA: base, HeadSHA: tip}},
			},
		},
		IssueIDs:     []string{"leaf-a", "leaf-b"},
		GateEvidence: []ops.GateEvidence{ciFullEvidence(tip)},
	})
	require.NoError(t, err)
}

func ciFullEvidence(head string) ops.GateEvidence {
	return ops.GateEvidence{
		Profile: "full",
		HeadSHA: head,
		Exit:    0,
		CI:      true,
	}
}

func TestCheckReady_ActionsRunIDBindsEvidence_REQ_480(t *testing.T) {
	t.Parallel()
	base, tip := "base1", "tip1"
	ev := ciFullEvidence(tip)
	assert.True(t, ev.PromotionReadyEvidence(tip), "run id is not part of PromotionReadyEvidence")
	in := readyInput{
		BaseSHA: base, HeadSHA: tip,
		Issues: map[string]ReadyIssue{
			"task-01": {
				definitionOfDone: "done",
				acceptance:       []byte(`["ok"]`),
				assessments:      []assessmentFact{{BaseSHA: base, HeadSHA: tip}},
			},
		},
		IssueIDs:     []string{"task-01"},
		GateEvidence: []ops.GateEvidence{ev},
		ActionsRunID: "999",
	}
	err := checkReady(in)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "actions run 999")

	ev.ActionsRunID = "999"
	in.GateEvidence = []ops.GateEvidence{ev}
	require.NoError(t, checkReady(in))
}
