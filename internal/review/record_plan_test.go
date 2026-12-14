package review

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scullxbones/armature/internal/attestation"
	"github.com/scullxbones/armature/internal/gitoid"
	"github.com/stretchr/testify/require"
)

func TestPlanRecordFlags_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	t.Run("issue", func(t *testing.T) {
		t.Parallel()
		got := PlanRecord(RecordFacts{BundleArg: `{"not":"a path"}`})
		require.EqualError(t, got.Err, "--issue is required")
		require.False(t, got.StatBundle)
	})

	t.Run("assessment", func(t *testing.T) {
		t.Parallel()
		got := PlanRecord(RecordFacts{IssueID: "T", BundleArg: `{"not":"a path"}`})
		require.EqualError(t, got.Err, "--assessment is required")
		require.False(t, got.StatBundle)
	})

	t.Run("json object needs a stat", func(t *testing.T) {
		t.Parallel()
		got := PlanRecord(RecordFacts{
			IssueID: "T", AssessmentPath: "a.json", BundleArg: "  {\"schema_version\":1}",
		})
		require.NoError(t, got.Err)
		require.True(t, got.StatBundle)
		require.False(t, got.ReadAssessment)
	})

	t.Run("json array needs a stat", func(t *testing.T) {
		t.Parallel()
		got := PlanRecord(RecordFacts{
			IssueID: "T", AssessmentPath: "a.json", BundleArg: "[1]", BundleMissing: true,
		})
		require.True(t, got.StatBundle)
		require.NoError(t, got.Err)
	})

	t.Run("missing json path", func(t *testing.T) {
		t.Parallel()
		got := PlanRecord(RecordFacts{
			IssueID: "T", AssessmentPath: "a.json", BundleArg: `{"schema_version":1}`,
			BundleStatDone: true, BundleMissing: true,
		})
		require.EqualError(t, got.Err, "--bundle expects a file path, not JSON content")
		require.False(t, got.StatBundle)
		require.False(t, got.ReadAssessment)
	})

	t.Run("json path that exists is read as a file", func(t *testing.T) {
		t.Parallel()
		got := PlanRecord(RecordFacts{
			IssueID: "T", AssessmentPath: "a.json", BundleArg: `{"schema_version":1}`,
			BundleStatDone: true,
		})
		require.NoError(t, got.Err)
		require.True(t, got.ReadAssessment)
		require.False(t, got.StatBundle)
	})

	t.Run("ordinary path skips the stat", func(t *testing.T) {
		t.Parallel()
		got := PlanRecord(RecordFacts{IssueID: "T", AssessmentPath: "a.json", BundleArg: "bundle.json"})
		require.NoError(t, got.Err)
		require.True(t, got.ReadAssessment)
		require.False(t, got.StatBundle)
	})
}

func TestPlanRecordLoads_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	base := RecordFacts{IssueID: "T", AssessmentPath: "a.json", BundleArg: "bundle.json"}

	t.Run("assessment file", func(t *testing.T) {
		t.Parallel()
		got := PlanRecord(base)
		require.True(t, got.ReadAssessment)
		require.False(t, got.ReadBundle)
		require.NoError(t, got.Err)
	})

	t.Run("assessment read error", func(t *testing.T) {
		t.Parallel()
		facts := base
		facts.AssessmentRead = true
		facts.AssessmentErr = errors.New("read assessment file: missing")
		got := PlanRecord(facts)
		require.EqualError(t, got.Err, "read assessment file: missing")
		require.False(t, got.ReadBundle)
	})

	t.Run("assessment json", func(t *testing.T) {
		t.Parallel()
		facts := base
		facts.AssessmentRead = true
		facts.AssessmentBytes = []byte("{")
		got := PlanRecord(facts)
		require.Error(t, got.Err)
		require.Contains(t, got.Err.Error(), "parse assessment JSON:")
		require.False(t, got.ReadBundle)
		require.False(t, got.LoadSnapshot)
	})

	t.Run("bundle file", func(t *testing.T) {
		t.Parallel()
		facts := decodedAssessmentFacts(t)
		facts.BundleArg = "bundle.json"
		got := PlanRecord(facts)
		require.True(t, got.ReadBundle)
		require.False(t, got.LoadSnapshot)
		require.NoError(t, got.Err)
	})

	t.Run("bundle read error", func(t *testing.T) {
		t.Parallel()
		facts := decodedAssessmentFacts(t)
		facts.BundleArg = "bundle.json"
		facts.BundleRead = true
		facts.BundleReadErr = errors.New("read bundle file: missing")
		got := PlanRecord(facts)
		require.EqualError(t, got.Err, "read bundle file: missing")
		require.False(t, got.LoadSnapshot)
	})

	t.Run("bundle json", func(t *testing.T) {
		t.Parallel()
		facts := decodedAssessmentFacts(t)
		facts.BundleArg = "bundle.json"
		facts.BundleRead = true
		facts.BundleBytes = []byte("{")
		got := PlanRecord(facts)
		require.Error(t, got.Err)
		require.Contains(t, got.Err.Error(), "parse bundle JSON:")
		require.False(t, got.LoadSnapshot)
	})

	t.Run("snapshot before the issue check", func(t *testing.T) {
		t.Parallel()
		facts := decodedAssessmentFacts(t)
		got := PlanRecord(facts)
		require.True(t, got.LoadSnapshot)
		require.NoError(t, got.Err)
	})

	t.Run("missing issue", func(t *testing.T) {
		t.Parallel()
		facts := decodedAssessmentFacts(t)
		facts.SnapshotLoaded = true
		got := PlanRecord(facts)
		require.EqualError(t, got.Err, `issue "T" not found`)
		require.False(t, got.Append)
	})
}

func TestPlanRecordOutcome_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	t.Run("validation stays on the record error", func(t *testing.T) {
		t.Parallel()
		facts := decodedAssessmentFacts(t)
		facts.SnapshotLoaded = true
		facts.IssueFound = true
		facts.AssessmentBytes = []byte("{}")
		got := PlanRecord(facts)
		require.Error(t, got.Err)
		require.Contains(t, got.Err.Error(), "assessment validation failed:")
		require.False(t, got.Append)
	})

	t.Run("append then plain line", func(t *testing.T) {
		t.Parallel()
		facts := readyRecordFacts(t)
		got := PlanRecord(facts)
		require.NoError(t, got.Err)
		require.True(t, got.Append)
		require.NotNil(t, got.Attestation)
		require.Equal(t, "bundle-123", got.Attestation.BundleID)
		require.Equal(t, attestation.Green, got.Attestation.Rating)
		require.Empty(t, got.Plain)

		facts.Appended = true
		facts.Recorded = got.Attestation
		printed := PlanRecord(facts)
		require.NoError(t, printed.Err)
		require.False(t, printed.Append)
		require.Equal(t, "Assessment for bundle bundle-123 recorded with rating green\n", printed.Plain)
	})

	t.Run("structured recorded line", func(t *testing.T) {
		t.Parallel()
		facts := readyRecordFacts(t)
		decided := PlanRecord(facts)
		require.True(t, decided.Append)
		facts.Structured = true
		facts.Appended = true
		facts.Recorded = decided.Attestation
		got := PlanRecord(facts)
		require.Equal(t, "recorded", got.Status)
		require.Equal(t, "bundle-123", got.BundleID)
		require.Equal(t, "green", got.Rating)
		require.Empty(t, got.Plain)
		require.False(t, got.Append)
	})

	t.Run("duplicate plain and structured", func(t *testing.T) {
		t.Parallel()
		facts := readyRecordFacts(t)
		facts.Attestations = []attestation.AssessmentAttestation{recordPlanAttestation(t, facts)}

		plain := PlanRecord(facts)
		require.NoError(t, plain.Err)
		require.False(t, plain.Append)
		require.Equal(t, "Assessment for bundle bundle-123 already recorded (idempotent)\n", plain.Plain)

		facts.Structured = true
		structured := PlanRecord(facts)
		require.Equal(t, "duplicate", structured.Status)
		require.Equal(t, "bundle-123", structured.BundleID)
		require.Empty(t, structured.Rating)
		require.Empty(t, structured.Plain)
		require.False(t, structured.Append)
	})

	t.Run("different result is not a duplicate", func(t *testing.T) {
		t.Parallel()
		facts := readyRecordFacts(t)
		prior := recordPlanAttestation(t, facts)
		prior.ResultFingerprint = "sha256:different"
		facts.Attestations = []attestation.AssessmentAttestation{prior}
		got := PlanRecord(facts)
		require.NoError(t, got.Err)
		require.True(t, got.Append)
	})

	t.Run("tampered bundle fails before append", func(t *testing.T) {
		t.Parallel()
		facts := readyRecordFacts(t)
		facts.BundleArg = "bundle.json"
		facts.BundleRead = true
		facts.BundleBytes = tamperedBundleBytes(t)
		got := PlanRecord(facts)
		require.Error(t, got.Err)
		require.Contains(t, got.Err.Error(), "bundle integrity check failed")
		require.False(t, got.Append)
	})
}

func TestPlanRecordRetainsOutcomeWhenEvidenceChanges_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	t.Run("removed", func(t *testing.T) {
		t.Parallel()
		facts, logPath := recordedGateFacts(t)
		before := PlanRecord(facts)
		require.NoError(t, before.Err)
		require.True(t, before.Append)
		require.NoError(t, os.Remove(logPath))
		after := planAfterAppend(facts, before)
		require.NoError(t, after.Err)
		require.False(t, after.Append)
		require.Contains(t, after.Plain, "recorded with rating green")
	})

	t.Run("tampered", func(t *testing.T) {
		t.Parallel()
		facts, logPath := recordedGateFacts(t)
		before := PlanRecord(facts)
		require.NoError(t, before.Err)
		require.True(t, before.Append)
		require.NoError(t, os.WriteFile(logPath, []byte("tampered\n"), 0o600))
		after := planAfterAppend(facts, before)
		require.NoError(t, after.Err)
		require.False(t, after.Append)
		require.Contains(t, after.Plain, "recorded with rating green")
	})

	t.Run("missing before append", func(t *testing.T) {
		t.Parallel()
		facts, logPath := recordedGateFacts(t)
		require.NoError(t, os.Remove(logPath))
		got := PlanRecord(facts)
		require.Error(t, got.Err)
		require.Contains(t, got.Err.Error(), "gate evidence")
		require.False(t, got.Append)
	})
}

func planAfterAppend(facts RecordFacts, before RecordPlan) RecordPlan {
	facts.Appended = true
	facts.Recorded = before.Attestation
	return PlanRecord(facts)
}

func recordedGateFacts(t *testing.T) (RecordFacts, string) {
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
	assessmentBytes, err := json.Marshal(assessment)
	require.NoError(t, err)
	bundleBytes, err := json.Marshal(bundle)
	require.NoError(t, err)
	return RecordFacts{
		IssueID:         "task-01",
		AssessmentPath:  "a.json",
		BundleArg:       "bundle.json",
		AssessmentRead:  true,
		AssessmentBytes: assessmentBytes,
		BundleRead:      true,
		BundleBytes:     bundleBytes,
		SnapshotLoaded:  true,
		IssueFound:      true,
		Issue: IssueData{
			DefinitionOfDone: "Done",
			Acceptance:       string(acceptance),
		},
	}, logPath
}

func decodedAssessmentFacts(t *testing.T) RecordFacts {
	t.Helper()
	_, assessment := recordPlanFixture(t)
	raw, err := json.Marshal(assessment)
	require.NoError(t, err)
	return RecordFacts{
		IssueID:         "T",
		AssessmentPath:  "a.json",
		AssessmentRead:  true,
		AssessmentBytes: raw,
	}
}

func readyRecordFacts(t *testing.T) RecordFacts {
	t.Helper()
	issue, _ := recordPlanFixture(t)
	facts := decodedAssessmentFacts(t)
	facts.IssueID = "task-01"
	facts.SnapshotLoaded = true
	facts.IssueFound = true
	facts.Issue = issue
	return facts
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

func recordPlanAttestation(t *testing.T, facts RecordFacts) attestation.AssessmentAttestation {
	t.Helper()
	assessment, err := DecodeConformanceAssessment(facts.AssessmentBytes)
	require.NoError(t, err)
	issue := facts.Issue
	result, err := record(RecordInput{Assessment: &assessment, Issue: &issue, IssueID: facts.IssueID})
	require.NoError(t, err)
	require.NotNil(t, result.Attestation)
	return *result.Attestation
}

func tamperedBundleBytes(t *testing.T) []byte {
	t.Helper()
	sha := strings.Repeat("a", 40)
	bundle := ReviewBundle{
		SchemaVersion: SchemaVersion,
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
	bundle.BundleID = "tampered-bundle-id"
	raw, err := json.Marshal(bundle)
	require.NoError(t, err)
	return raw
}
