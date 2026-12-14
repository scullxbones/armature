package harness_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestReviewRecordAttestsAndRejectsBadInput_REQ_THINCMD is the #560 black-box
// for arm review record. It drives the arm binary only: missing flags, a
// bundle argument that is JSON instead of a path, a missing issue, a
// recorded assessment, the idempotent duplicate, and the JSON envelope.
func TestReviewRecordAttestsAndRejectsBadInput_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)

	missingIssue := armHuman(h, h.WorkDir, "review", "record")
	requireExit(t, missingIssue, 2)
	require.Empty(t, missingIssue.Stderr)
	require.Equal(t, "Error [USAGE]: --issue is required\nTry: arm review --help\n", missingIssue.Stdout)

	missingAssessment := armHuman(h, h.WorkDir, "review", "record", "--issue", "THIN-REVIEW")
	requireExit(t, missingAssessment, 2)
	require.Empty(t, missingAssessment.Stderr)
	require.Equal(t, "Error [USAGE]: --assessment is required\nTry: arm review --help\n", missingAssessment.Stdout)

	jsonArg := armHuman(h, h.WorkDir, "review", "record",
		"--issue", "THIN-REVIEW",
		"--assessment", filepath.Join(h.TempDir, "unused-assessment.json"),
		"--bundle", `{"schema_version":1}`)
	requireExit(t, jsonArg, 1)
	require.Empty(t, jsonArg.Stderr)
	require.Equal(t, "Error [TRACEABILITY-1]: --bundle expects a file path, not JSON content\n"+
		"Try: arm review prepare --output <bundle.json>\n"+
		"Try: arm review record --bundle <bundle.json>\n", jsonArg.Stdout)

	emptyAssessment := filepath.Join(h.TempDir, "empty-assessment.json")
	require.NoError(t, os.WriteFile(emptyAssessment, []byte("{}\n"), 0o600))
	unknown := armHuman(h, h.WorkDir, "review", "record",
		"--issue", "THIN-NO-REVIEW", "--assessment", emptyAssessment)
	requireExit(t, unknown, 1)
	require.Empty(t, unknown.Stderr)
	require.Equal(t, "Error [TRACEABILITY-1]: issue \"THIN-NO-REVIEW\" not found\nTry: arm list\nTry: arm show\n", unknown.Stdout)

	applyVerified(t, h, []map[string]any{taskIssue("THIN-REVIEW", "review_target.go")})
	invalid := armHuman(h, h.WorkDir, "review", "record",
		"--issue", "THIN-REVIEW", "--assessment", emptyAssessment)
	requireExit(t, invalid, 1)
	require.Empty(t, invalid.Stderr)
	require.Contains(t, invalid.Stdout, "Error [TRACEABILITY-1]: assessment validation failed:")
	require.Contains(t, invalid.Stdout, "Try: jq empty <assessment.json>")

	base := gitHead(t, h.WorkDir)
	require.NoError(t, os.WriteFile(filepath.Join(h.WorkDir, "review_target.go"), []byte("package scenario\n"), 0o600))
	gitOK(t, h.WorkDir, "add", "review_target.go")
	gitOK(t, h.WorkDir, "commit", "-m", "feat: THIN-REVIEW")
	tip := gitHead(t, h.WorkDir)

	bundlePath := filepath.Join(h.TempDir, "THIN-REVIEW-bundle.json")
	prepared := armHuman(h, h.WorkDir, "review", "prepare",
		"--issue", "THIN-REVIEW", "--base", base, "--head", tip, "--output", bundlePath)
	requireOK(t, prepared)
	assessmentPath := writeReviewAssessment(t, h.TempDir, bundlePath, "review_target.go")

	recorded := armHuman(h, h.WorkDir, "review", "record",
		"--issue", "THIN-REVIEW", "--assessment", assessmentPath, "--bundle", bundlePath)
	requireOK(t, recorded)
	require.Empty(t, recorded.Stderr)
	bundleID := bundleIDFromRecordLine(t, recorded.Stdout)
	require.Equal(t, "Assessment for bundle "+bundleID+" recorded with rating green\n", recorded.Stdout)

	duplicate := armFormat(h, h.WorkDir, "json", "review", "record",
		"--issue", "THIN-REVIEW", "--assessment", assessmentPath, "--bundle", bundlePath)
	requireOK(t, duplicate)
	require.Empty(t, duplicate.Stderr)
	require.Equal(t, reviewRecordEnvelope("duplicate", "THIN-REVIEW", bundleID, ""), duplicate.Stdout)
}

func writeReviewAssessment(t *testing.T, dir, bundlePath, citePath string) string {
	t.Helper()
	bundleJSON, err := os.ReadFile(bundlePath)
	require.NoError(t, err)
	var bundle map[string]any
	require.NoError(t, json.Unmarshal(bundleJSON, &bundle))
	fps, ok := bundle["fingerprints"].(map[string]any)
	require.True(t, ok, "bundle fingerprints: %s", bundleJSON)
	assessment := map[string]any{
		"schema_version":       1,
		"bundle_id":            bundle["bundle_id"],
		"contract_fingerprint": fps["contract"],
		"delivery_fingerprint": fps["delivery"],
		"results": []map[string]any{{
			"id":        "definition_of_done",
			"status":    "satisfied",
			"rationale": "The scenario delivery satisfies the definition of done.",
			"citations": []map[string]any{{"path": citePath, "line": 1}},
		}, {
			"id":        "acceptance[0]",
			"status":    "satisfied",
			"rationale": "The declared test-passes criterion was met.",
			"citations": []map[string]any{{"path": citePath, "line": 1}},
		}},
	}
	raw, err := json.Marshal(assessment)
	require.NoError(t, err)
	path := filepath.Join(dir, "THIN-REVIEW-assessment.json")
	require.NoError(t, os.WriteFile(path, raw, 0o600))
	return path
}

func bundleIDFromRecordLine(t *testing.T, stdout string) string {
	t.Helper()
	const prefix = "Assessment for bundle "
	const marker = " recorded with rating green\n"
	require.True(t, strings.HasPrefix(stdout, prefix), "stdout:\n%s", stdout)
	require.True(t, strings.HasSuffix(stdout, marker), "stdout:\n%s", stdout)
	return strings.TrimSuffix(strings.TrimPrefix(stdout, prefix), marker)
}

func reviewRecordEnvelope(status, issue, bundleID, rating string) string {
	row := `{"issue":"` + issue + `","status":"` + status + `","bundle_id":"` + bundleID + `"`
	if rating != "" {
		row += `,"rating":"` + rating + `"`
	}
	row += `}`
	help := `["arm review commits ` + issue + ` lists delivery commits for the issue"]`
	if status == "duplicate" {
		help = `["assessment already recorded for this bundle; no op was appended","arm review commits ` + issue + ` lists delivery commits for the issue"]`
	}
	return `{"count":1,"assessments":[` + row + `],"help":` + help + "}\n"
}
