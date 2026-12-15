package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/scullxbones/armature/internal/sources"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStaleReviewCmd_NoStaleSources(t *testing.T) {
	t.Parallel()
	repo := setupRepoWithTask(t)

	buf := new(bytes.Buffer)
	root := testRootCmd(t)
	root.SetOut(buf)
	root.SetArgs([]string{"sources", "stale-review", "--repo", repo})
	require.NoError(t, root.Execute())

	assert.Contains(t, buf.String(), "No stale sources detected.")
}

func TestStaleReviewCmd_StaleSource_NoCacheFile(t *testing.T) {
	t.Parallel()
	repo := setupRepoWithTask(t)

	issuesDir := filepath.Join(repo, ".armature")
	srcDir := filepath.Join(issuesDir, "sources")
	require.NoError(t, os.MkdirAll(srcDir, 0o755))

	require.NoError(t, sources.Put(armIO(), srcDir, "src-001", "", "", "abc123def456", "", false, nil))

	buf := new(bytes.Buffer)
	root := testRootCmd(t)
	root.SetOut(buf)
	root.SetArgs([]string{"sources", "stale-review", "--repo", repo, "--format", "json"})
	require.NoError(t, root.Execute())

	var result map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &result))
	staleSources, ok := result["stale_sources"].([]any)
	require.True(t, ok, "expected stale_sources array in output")
	require.Len(t, staleSources, 1)
	first := asMap(t, staleSources[0])
	assert.Equal(t, "src-001", first["source_id"])
	assert.Contains(t, first["change_summary"], "no cache found")
}

func TestStaleReviewCmd_StaleSource_FingerprintMismatch(t *testing.T) {
	t.Parallel()
	repo := setupRepoWithTask(t)

	issuesDir := filepath.Join(repo, ".armature")
	srcDir := filepath.Join(issuesDir, "sources")
	require.NoError(t, os.MkdirAll(srcDir, 0o755))

	require.NoError(t, sources.Put(armIO(), srcDir, "src-002", "", "", "deadbeefdeadbeef", "", false, []byte("original content")))

	buf := new(bytes.Buffer)
	root := testRootCmd(t)
	root.SetOut(buf)
	root.SetArgs([]string{"sources", "stale-review", "--repo", repo, "--format", "json"})
	require.NoError(t, root.Execute())

	var result map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &result))
	staleSources, ok := result["stale_sources"].([]any)
	require.True(t, ok, "expected stale_sources array in output")
	require.Len(t, staleSources, 1)
	first := asMap(t, staleSources[0])
	assert.Equal(t, "src-002", first["source_id"])
	assert.Contains(t, first["change_summary"], "fingerprint changed")
}

func TestStaleReviewCmd_MultipleStaleSources(t *testing.T) {
	t.Parallel()
	repo := setupRepoWithTask(t)

	issuesDir := filepath.Join(repo, ".armature")
	srcDir := filepath.Join(issuesDir, "sources")
	require.NoError(t, os.MkdirAll(srcDir, 0o755))

	require.NoError(t, sources.Put(armIO(), srcDir, "src-a", "", "", "fp-a", "", false, nil))
	require.NoError(t, sources.Put(armIO(), srcDir, "src-b", "", "", "fp-b", "", false, nil))

	buf := new(bytes.Buffer)
	root := testRootCmd(t)
	root.SetOut(buf)
	root.SetArgs([]string{"sources", "stale-review", "--repo", repo, "--format", "json"})
	require.NoError(t, root.Execute())

	var result map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &result))
	count, ok := result["count"].(float64)
	require.True(t, ok, "expected count field")
	assert.Equal(t, float64(2), count)
}

func TestStaleReviewCmd_StaleSource_WithCitedIssue(t *testing.T) {
	t.Parallel()
	repo := setupRepoWithTask(t)
	_, err := runTrls(t, repo, "worker-init")
	require.NoError(t, err)

	issuesDir := filepath.Join(repo, ".armature")
	srcDir := filepath.Join(issuesDir, "sources")
	require.NoError(t, os.MkdirAll(srcDir, 0o755))

	require.NoError(t, sources.Put(armIO(), srcDir, "src-cite-01", "", "", "matches-until-overwrite", "", false, []byte("some source content")))

	_, err = runTrls(t, repo, "sources", "link",
		"--issue", "task-01",
		"--source-id", "src-cite-01",
	)
	require.NoError(t, err)

	require.NoError(t, sources.Put(armIO(), srcDir, "src-cite-01", "", "", "mismatched-fingerprint", "", false, nil))

	buf := new(bytes.Buffer)
	root := testRootCmd(t)
	root.SetOut(buf)
	root.SetArgs([]string{"sources", "stale-review", "--repo", repo, "--format", "json"})
	require.NoError(t, root.Execute())

	var result map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &result))
	staleSources, ok := result["stale_sources"].([]any)
	require.True(t, ok, "expected stale_sources array")
	require.Len(t, staleSources, 1)
	first := asMap(t, staleSources[0])
	assert.Equal(t, "src-cite-01", first["source_id"])
	cited := asAnySlice(t, first["cited_issues"])
	assert.NotEmpty(t, cited, "expected task-01 to appear in cited_issues")
}

func TestStaleReviewCmd_StaleSource_SyncFailed(t *testing.T) {
	t.Parallel()
	repo := setupRepoWithTask(t)

	issuesDir := filepath.Join(repo, ".armature")
	srcDir := filepath.Join(issuesDir, "sources")
	require.NoError(t, os.MkdirAll(srcDir, 0o755))

	require.NoError(t, sources.Put(armIO(), srcDir, "src-syncfail", "", "", "fp-syncfail", "", true, nil))

	buf := new(bytes.Buffer)
	root := testRootCmd(t)
	root.SetOut(buf)
	root.SetArgs([]string{"sources", "stale-review", "--repo", repo, "--format", "json"})
	require.NoError(t, root.Execute())

	var result map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &result))
	staleSources, ok := result["stale_sources"].([]any)
	require.True(t, ok, "expected stale_sources array in output")
	require.Len(t, staleSources, 1)
	first := asMap(t, staleSources[0])
	assert.Equal(t, "src-syncfail", first["source_id"])
	assert.Contains(t, first["change_summary"], "last sync failed")
}

func TestStaleReviewCmd_CorruptManifest(t *testing.T) {
	t.Parallel()
	repo := setupRepoWithTask(t)

	issuesDir := filepath.Join(repo, ".armature")
	srcDir := filepath.Join(issuesDir, "sources")
	require.NoError(t, os.MkdirAll(srcDir, 0o755))

	manifestPath := filepath.Join(srcDir, "manifest.json")
	require.NoError(t, os.WriteFile(manifestPath, []byte("{ invalid json ]"), 0o644))

	buf := new(bytes.Buffer)
	errBuf := new(bytes.Buffer)
	root := testRootCmd(t)
	root.SetOut(buf)
	root.SetErr(errBuf)
	root.SetArgs([]string{"sources", "stale-review", "--repo", repo})

	err := root.Execute()
	require.Error(t, err, "expected stale-review to fail with corrupt manifest")
	assert.Contains(t, err.Error(), "manifest", "error message should mention manifest issue")
}
