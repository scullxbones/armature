package review

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/scullxbones/armature/internal/attestation"
	"github.com/scullxbones/armature/internal/gitoid"
	"github.com/stretchr/testify/require"
)

func TestPlanRecordOutcome_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	t.Run("missing issue", func(t *testing.T) {
		t.Parallel()
		_, assessment := recordPlanFixture(t)
		_, err := PlanRecord(RecordInput{IssueID: "T", Assessment: &assessment}, nil, false)
		require.EqualError(t, err, `issue "T" not found`)
	})

	t.Run("validation stays on the record error", func(t *testing.T) {
		t.Parallel()
		input := readyRecordInput(t)
		input.Assessment = &ConformanceAssessment{}
		_, err := PlanRecord(input, nil, false)
		require.Error(t, err)
		require.Contains(t, err.Error(), "assessment validation failed:")
	})

	t.Run("record plain line", func(t *testing.T) {
		t.Parallel()
		got, err := PlanRecord(readyRecordInput(t), nil, false)
		require.NoError(t, err)
		require.NotNil(t, got.Append)
		require.Equal(t, "bundle-123", got.Append.BundleID)
		require.Equal(t, attestation.Green, got.Append.Rating)
		require.Equal(t, "Assessment for bundle bundle-123 recorded with rating green\n", got.Line)
	})

	t.Run("structured recorded line", func(t *testing.T) {
		t.Parallel()
		got, err := PlanRecord(readyRecordInput(t), nil, true)
		require.NoError(t, err)
		require.NotNil(t, got.Append)
		require.Equal(t, "recorded", got.Status)
		require.Equal(t, "bundle-123", got.BundleID)
		require.Equal(t, "green", got.Rating)
		require.Empty(t, got.Line)
	})

	t.Run("duplicate plain and structured", func(t *testing.T) {
		t.Parallel()
		input := readyRecordInput(t)
		existing := []attestation.AssessmentAttestation{recordPlanAttestation(t, input)}
		plain, err := PlanRecord(input, existing, false)
		require.NoError(t, err)
		require.Nil(t, plain.Append)
		require.Equal(t, "Assessment for bundle bundle-123 already recorded (idempotent)\n", plain.Line)

		structured, err := PlanRecord(input, existing, true)
		require.NoError(t, err)
		require.Nil(t, structured.Append)
		require.Equal(t, "duplicate", structured.Status)
		require.Equal(t, "bundle-123", structured.BundleID)
		require.Empty(t, structured.Rating)
		require.Empty(t, structured.Line)
	})

	t.Run("different result is not a duplicate", func(t *testing.T) {
		t.Parallel()
		input := readyRecordInput(t)
		prior := recordPlanAttestation(t, input)
		prior.ResultFingerprint = "sha256:different"
		got, err := PlanRecord(input, []attestation.AssessmentAttestation{prior}, false)
		require.NoError(t, err)
		require.NotNil(t, got.Append)
	})

	t.Run("tampered bundle fails before append", func(t *testing.T) {
		t.Parallel()
		input := readyRecordInput(t)
		input.Bundle = tamperedRecordBundle(t)
		_, err := PlanRecord(input, nil, false)
		require.Error(t, err)
		require.Contains(t, err.Error(), "bundle integrity check failed")
	})
}

func TestPlanRecordRetainsOutcomeWhenEvidenceChanges_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	t.Run("removed", func(t *testing.T) {
		t.Parallel()
		input, logPath := gateRecordInput(t)
		got, err := PlanRecord(input, nil, false)
		require.NoError(t, err)
		require.NotNil(t, got.Append)
		require.Contains(t, got.Line, "recorded with rating green")
		require.NoError(t, os.Remove(logPath))
		require.Contains(t, got.Line, "recorded with rating green")
		_, err = PlanRecord(input, nil, false)
		require.Error(t, err)
		require.Contains(t, err.Error(), "gate evidence")
	})

	t.Run("tampered", func(t *testing.T) {
		t.Parallel()
		input, logPath := gateRecordInput(t)
		got, err := PlanRecord(input, nil, false)
		require.NoError(t, err)
		require.Contains(t, got.Line, "recorded with rating green")
		require.NoError(t, os.WriteFile(logPath, []byte("tampered\n"), 0o600))
		require.Contains(t, got.Line, "recorded with rating green")
		_, err = PlanRecord(input, nil, false)
		require.Error(t, err)
		require.Contains(t, err.Error(), "gate evidence")
	})

	t.Run("missing before the decision", func(t *testing.T) {
		t.Parallel()
		input, logPath := gateRecordInput(t)
		require.NoError(t, os.Remove(logPath))
		_, err := PlanRecord(input, nil, false)
		require.Error(t, err)
		require.Contains(t, err.Error(), "gate evidence")
	})
}

func readyRecordInput(t *testing.T) RecordInput {
	t.Helper()
	issue, assessment := recordPlanFixture(t)
	return RecordInput{
		Assessment: &assessment,
		Issue:      &issue,
		IssueID:    "task-01",
	}
}

func recordPlanFixture(t *testing.T) (IssueData, ConformanceAssessment) {
	t.Helper()
	acceptance := []string{"Feature works correctly"}
	raw, err := json.Marshal(acceptance)
	require.NoError(t, err)
	issue := IssueData{
		DefinitionOfDone: "Implementation complete",
		Scope:            []string{"impl.go"},
		Acceptance:       string(raw),
	}
	assessment := ConformanceAssessment{
		SchemaVersion: SchemaVersion,
		BundleID:      "bundle-123",
		ContractFingerprint: fingerprintContract(Contract{
			DefinitionOfDone: issue.DefinitionOfDone,
			Scope:            issue.Scope,
			Acceptance:       acceptance,
		}),
		DeliveryFingerprint: "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		Results: []CriterionResult{
			citedSatisfied("definition_of_done", "Implementation is complete."),
			citedSatisfied("acceptance[0]", "Feature works."),
		},
	}
	return issue, assessment
}

func recordPlanAttestation(t *testing.T, input RecordInput) attestation.AssessmentAttestation {
	t.Helper()
	result, err := record(input)
	require.NoError(t, err)
	require.NotNil(t, result.Attestation)
	return *result.Attestation
}

func tamperedRecordBundle(t *testing.T) *ReviewBundle {
	t.Helper()
	sha := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	bundle := ReviewBundle{
		SchemaVersion: SchemaVersion,
		BundleID:      "tampered-bundle-id",
		Issue:         IssueInfo{ID: "task-01", Type: "task", Title: "Test Task"},
		Contract:      Contract{DefinitionOfDone: "Implementation complete", Acceptance: []string{}},
		Delivery: Delivery{
			BaseSHA:      sha,
			HeadSHA:      sha,
			ChangedFiles: []string{"impl.go"},
			Diff:         "--- a/impl.go\n+++ b/impl.go\n@@ -1,0 +1,1 @@\n+package main",
		},
		Fingerprints: Fingerprints{
			Contract: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			Delivery: "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		},
	}
	return &bundle
}

func gateRecordInput(t *testing.T) (RecordInput, string) {
	t.Helper()
	logPath := filepath.Join(t.TempDir(), "full.log")
	content := []byte("gate output\n")
	require.NoError(t, os.WriteFile(logPath, content, 0o600))
	sum := sha256.Sum256(content)
	bundle, assessment := gateEvidenceRecordFixture(t, gateEvidence{
		Profile:    "full",
		Command:    []string{"true"},
		HeadSHA:    gitoid.PadSHA1("b"),
		Start:      1,
		End:        2,
		Exit:       0,
		OutputHash: hex.EncodeToString(sum[:]),
		LogPath:    logPath,
	})
	bundle.Delivery.ChangedFiles = []string{"f.go"}
	fp := fingerprintContract(bundle.Contract)
	bundle.Fingerprints.Contract = fp
	assessment.ContractFingerprint = fp
	var err error
	bundle.BundleID, err = ComputeBundleID(*bundle)
	require.NoError(t, err)
	assessment.BundleID = bundle.BundleID
	acceptance, err := json.Marshal([]string{"Works"})
	require.NoError(t, err)
	issue := IssueData{DefinitionOfDone: "Done", Acceptance: string(acceptance)}
	return RecordInput{
		Assessment: assessment,
		Bundle:     bundle,
		Issue:      &issue,
		IssueID:    "task-01",
	}, logPath
}
