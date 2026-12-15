package harness_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestReviewPrepareWritesBundleAndRejectsBadInput_REQ_THINCMD is the #560
// black-box for arm review prepare. It drives the arm binary only: missing
// flags, an unknown issue, an unreachable base, stdout JSON, the file
// sentence, and the JSON bundles envelope.
func TestReviewPrepareWritesBundleAndRejectsBadInput_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)

	missingIssue := armHuman(h, h.WorkDir, "review", "prepare")
	requireExit(t, missingIssue, 2)
	require.Empty(t, missingIssue.Stderr)
	require.Equal(t, "Error [USAGE]: --issue is required\nTry: arm review --help\n", missingIssue.Stdout)

	missingBase := armHuman(h, h.WorkDir, "review", "prepare", "--issue", "THIN-PREPARE")
	requireExit(t, missingBase, 2)
	require.Empty(t, missingBase.Stderr)
	require.Equal(t, "Error [USAGE]: --base is required\nTry: arm review --help\n", missingBase.Stdout)

	missingHead := armHuman(h, h.WorkDir, "review", "prepare", "--issue", "THIN-PREPARE", "--base", "HEAD")
	requireExit(t, missingHead, 2)
	require.Empty(t, missingHead.Stderr)
	require.Equal(t, "Error [USAGE]: --head is required\nTry: arm review --help\n", missingHead.Stdout)

	unknown := armHuman(h, h.WorkDir, "review", "prepare",
		"--issue", "THIN-NO-PREPARE", "--base", "HEAD", "--head", "HEAD")
	requireExit(t, unknown, 1)
	require.Empty(t, unknown.Stderr)
	require.Equal(t, "Error [TRACEABILITY-1]: issue \"THIN-NO-PREPARE\" not found\nTry: arm list\nTry: arm show\n", unknown.Stdout)

	applyVerified(t, h, []map[string]any{taskIssue("THIN-PREPARE", "review_prepare_target.go")})
	unreachable := armHuman(h, h.WorkDir, "review", "prepare",
		"--issue", "THIN-PREPARE", "--base", "nosuchrev", "--head", "HEAD")
	requireExit(t, unreachable, 1)
	require.Empty(t, unreachable.Stderr)
	wantUnreachable := "Error [TRACEABILITY-1]: prepare review bundle: " +
		"failed to resolve base revision nosuchrev: " +
		"failed to resolve revision nosuchrev: exit status 128\n" +
		"Try: arm review prepare --issue <issue-id> --base <reachable-ref> --head <reachable-ref>\n"
	require.Equal(t, wantUnreachable, unreachable.Stdout)

	base := gitHead(t, h.WorkDir)
	require.NoError(t, os.WriteFile(filepath.Join(h.WorkDir, "review_prepare_target.go"), []byte("package scenario\n"), 0o600))
	gitOK(t, h.WorkDir, "add", "review_prepare_target.go")
	gitOK(t, h.WorkDir, "commit", "-m", "feat: THIN-PREPARE")
	tip := gitHead(t, h.WorkDir)

	stdoutBundle := armHuman(h, h.WorkDir, "review", "prepare",
		"--issue", "THIN-PREPARE", "--base", base, "--head", tip)
	requireOK(t, stdoutBundle)
	require.Empty(t, stdoutBundle.Stderr)
	require.True(t, len(stdoutBundle.Stdout) > 0 && stdoutBundle.Stdout[len(stdoutBundle.Stdout)-1] == '\n')
	var decoded map[string]any
	require.NoError(t, json.Unmarshal([]byte(stdoutBundle.Stdout), &decoded))
	issue, ok := decoded["issue"].(map[string]any)
	require.True(t, ok, "stdout:\n%s", stdoutBundle.Stdout)
	require.Equal(t, "THIN-PREPARE", issue["id"])
	require.NotEmpty(t, decoded["bundle_id"])
	_, envelopeShaped := decoded["bundles"]
	require.False(t, envelopeShaped, "stdout bundle must not be a bundles envelope:\n%s", stdoutBundle.Stdout)

	jsonStdout := armFormat(h, h.WorkDir, "json", "review", "prepare",
		"--issue", "THIN-PREPARE", "--base", base, "--head", tip)
	requireOK(t, jsonStdout)
	require.Empty(t, jsonStdout.Stderr)
	require.Equal(t, stdoutBundle.Stdout, jsonStdout.Stdout)

	bundlePath := filepath.Join(h.TempDir, "THIN-PREPARE-bundle.json")
	written := armHuman(h, h.WorkDir, "review", "prepare",
		"--issue", "THIN-PREPARE", "--base", base, "--head", tip, "--output", bundlePath)
	requireOK(t, written)
	require.Empty(t, written.Stderr)
	require.Equal(t, "Review bundle written to "+bundlePath+"\n", written.Stdout)
	fileBody, err := os.ReadFile(bundlePath)
	require.NoError(t, err)
	require.Equal(t, string(fileBody)+"\n", stdoutBundle.Stdout)
	info, err := os.Stat(bundlePath)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	var bundle map[string]any
	require.NoError(t, json.Unmarshal(fileBody, &bundle))
	rawID, isString := bundle["bundle_id"].(string)
	require.True(t, isString)
	bundleID := rawID
	require.NotEmpty(t, bundleID)

	envelopePath := filepath.Join(h.TempDir, "THIN-PREPARE-envelope.json")
	envelope := armFormat(h, h.WorkDir, "json", "review", "prepare",
		"--issue", "THIN-PREPARE", "--base", base, "--head", tip, "--output", envelopePath)
	requireOK(t, envelope)
	require.Empty(t, envelope.Stderr)
	require.Equal(t, reviewPrepareEnvelope(envelopePath, "THIN-PREPARE", bundleID), envelope.Stdout)
	envelopeBody, err := os.ReadFile(envelopePath)
	require.NoError(t, err)
	require.Equal(t, fileBody, envelopeBody)
}

func reviewPrepareEnvelope(path, issue, bundleID string) string {
	row := `{"path":"` + path + `","issue":"` + issue + `","bundle_id":"` + bundleID + `"}`
	help := `["arm review record --issue ` + issue + ` --assessment <assessment.json> --bundle ` + path + `"]`
	return `{"count":1,"bundles":[` + row + `],"help":` + help + "}\n"
}
