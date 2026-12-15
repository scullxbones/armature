package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupRepoWithDraftNode(t *testing.T) string {
	t.Helper()
	repo := setupRepoWithTask(t)
	_, err := runTrls(t, repo, "create",
		"--title", "Draft task",
		"--type", "task",
		"--id", "draft-task-01",
		"--scope", "cmd/armature/draft.go",
		"--dod", "Draft task is complete and tested",
		"--acceptance", `[{"type":"test_passes"}]`,
	)
	require.NoError(t, err)
	return repo
}

func TestDAGSummaryCmd_WithDraftNodes_EmitsJSON(t *testing.T) {
	t.Parallel()
	repo := setupRepoWithDraftNode(t)

	buf := new(bytes.Buffer)
	root := testRootCmd(t)
	root.SetOut(buf)
	root.SetArgs([]string{"dag", "summary", "--repo", repo, "--format", "json"})
	require.NoError(t, root.Execute())

	var result map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &result))
	count, ok := result["count"].(float64)
	require.True(t, ok, "expected count field")
	assert.Equal(t, float64(1), count, "expected one draft node")
}

func TestDAGSummaryCmd_ApproveAll_WithDraftNodes(t *testing.T) {
	t.Parallel()
	repo := setupRepoWithDraftNode(t)

	buf := new(bytes.Buffer)
	root := testRootCmd(t)
	root.SetOut(buf)
	root.SetArgs([]string{"dag", "summary", "--repo", repo, "--format", "json", "--approve-all"})
	require.NoError(t, root.Execute())

	var result map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &result))
	assert.Equal(t, float64(1), result["count"])
	assert.Equal(t, true, result["approve_all"])
}

func TestDAGSummaryCmd_IssueFlag_WithDraftSubtree(t *testing.T) {
	t.Parallel()
	repo := setupRepoWithTask(t)

	_, err := runTrls(t, repo, "create",
		"--title", "Draft epic",
		"--type", "epic",
		"--id", "epic-draft-01",
	)
	require.NoError(t, err)
	_, err = runTrls(t, repo, "materialize")
	require.NoError(t, err)
	_, err = runTrls(t, repo, "create",
		"--title", "Draft subtask",
		"--type", "task",
		"--id", "task-draft-sub-01",
		"--parent", "epic-draft-01",
	)
	require.NoError(t, err)

	buf := new(bytes.Buffer)
	root := testRootCmd(t)
	root.SetOut(buf)
	root.SetArgs([]string{"dag", "summary", "--repo", repo, "--format", "json", "--issue", "epic-draft-01"})
	require.NoError(t, root.Execute())

	var result map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &result))
	count, ok := result["count"].(float64)
	require.True(t, ok)
	assert.GreaterOrEqual(t, count, float64(1))
}

func TestDAGSummaryApproveAllWritesArtifact_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	repo := setupRepoWithDraftNode(t)

	root := testRootCmd(t)
	stdout := new(bytes.Buffer)
	stderr := new(bytes.Buffer)
	root.SetOut(stdout)
	root.SetErr(stderr)
	root.SetArgs([]string{"dag", "summary", "--repo", repo, "--format", "json", "--approve-all"})
	require.NoError(t, root.Execute())
	assert.NotContains(t, stderr.String(), "warning:")
	assert.Contains(t, stdout.String(), `"approve_all": true`)

	data, err := os.ReadFile(filepath.Join(getTestStateDir(t, repo), "dag-summary.md"))
	require.NoError(t, err)
	content := string(data)
	assert.Contains(t, content, "draft-task-01")
	assert.Contains(t, content, "approved")
	assert.Contains(t, content, "# DAG Summary Review")
}

func TestDAGSummaryCmd_IssueFlag_UnknownID(t *testing.T) {
	t.Parallel()
	repo := setupRepoWithTask(t)

	buf := new(bytes.Buffer)
	root := testRootCmd(t)
	root.SetOut(buf)
	root.SetArgs([]string{"dag", "summary", "--repo", repo, "--format", "json", "--issue", "nonexistent-id"})
	require.NoError(t, root.Execute())

	var result map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &result))
	count, ok := result["count"].(float64)
	require.True(t, ok)
	assert.Equal(t, float64(0), count)
}
