package materialize

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/portfake"
)

func TestIssueStateRoundTrip(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	issuesDir := filepath.Join(dir, "issues")
	require.NoError(t, os.MkdirAll(issuesDir, 0755))

	issue := Issue{
		ID:     "task-01",
		Type:   "task",
		Status: "open",
		Title:  "Fix auth",
		Parent: "story-01",
		Scope:  []string{"src/auth/**"},
	}

	require.NoError(t, WriteIssue(portfake.IO(), issuesDir, issue))

	loaded, err := LoadIssue(portfake.IO(), filepath.Join(issuesDir, "task-01.json"))
	require.NoError(t, err)
	assert.Equal(t, "task-01", loaded.ID)
	assert.Equal(t, "Fix auth", loaded.Title)
}

func TestLoadIssue_NormalizesLegacyEmptyEntries(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	issuePath := filepath.Join(dir, "task-01.json")

	raw := []byte(`{
		"id": "task-01",
		"type": "task",
		"status": "open",
		"title": "Fix auth",
		"scope": ["src/auth/**", "", "src/session/**"],
		"context_files": ["docs/design.md", "", "docs/adr.md"]
	}`)
	require.NoError(t, os.WriteFile(issuePath, raw, 0644))

	loaded, err := LoadIssue(portfake.IO(), issuePath)
	require.NoError(t, err)
	assert.Equal(t, []string{"src/auth/**", "src/session/**"}, loaded.Scope)
	assert.Equal(t, []string{"docs/design.md", "docs/adr.md"}, loaded.ContextFiles)
}

func TestIndexRoundTrip(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	indexPath := filepath.Join(dir, "index.json")

	index := Index{
		"task-01": IndexEntry{Status: "open", Type: "task", Title: "Fix auth", Parent: "story-01"},
	}

	require.NoError(t, WriteIndex(portfake.IO(), indexPath, index))

	loaded, err := LoadIndex(portfake.IO(), indexPath)
	require.NoError(t, err)
	assert.Equal(t, "open", loaded["task-01"].Status)
}

func TestLoadIssueNormalization(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	issuesDir := filepath.Join(dir, "issues")
	require.NoError(t, os.MkdirAll(issuesDir, 0755))

	issue := Issue{
		ID:           "task-normalize",
		Type:         "task",
		Status:       "open",
		Title:        "Fix normalization",
		Scope:        []string{" ", "src/auth/**", "", "src/db/**, src/cache/**"},
		ContextFiles: []string{"", "docs/plan.md", "   "},
	}

	require.NoError(t, WriteIssue(portfake.IO(), issuesDir, issue))

	loaded, err := LoadIssue(portfake.IO(), filepath.Join(issuesDir, "task-normalize.json"))
	require.NoError(t, err)

	assert.Equal(t, []string{"src/auth/**", "src/db/**, src/cache/**"}, loaded.Scope)
	assert.Equal(t, []string{"docs/plan.md"}, loaded.ContextFiles)
}

func TestLoadIssue_PreservesCommaInScopeAndContextFilePath_REQ_MATENC_S1_T1(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	issuePath := filepath.Join(dir, "task-01.json")

	raw := []byte(`{
		"id": "task-01",
		"type": "task",
		"status": "open",
		"title": "Fix auth",
		"scope": ["a.go,b.go"],
		"context_files": ["docs/design,v2.md"]
	}`)
	require.NoError(t, os.WriteFile(issuePath, raw, 0644))

	loaded, err := LoadIssue(portfake.IO(), issuePath)
	require.NoError(t, err)
	assert.Equal(t, []string{"a.go,b.go"}, loaded.Scope)
	assert.Equal(t, []string{"docs/design,v2.md"}, loaded.ContextFiles)
}

func TestIssueHeldByExactWorkerAndClaimToken_REQ_LNGHZN_S5_T9(t *testing.T) {
	t.Parallel()

	t.Run("nil receiver is never held", func(t *testing.T) {
		t.Parallel()
		var issue *Issue
		assert.False(t, issue.HeldByExactWorkerAndClaimToken("worker-a", "token-a"))
	})

	t.Run("empty claim token is never held, even if fields happen to match", func(t *testing.T) {
		t.Parallel()
		issue := &Issue{Status: ops.StatusClaimed, ClaimedBy: "worker-a", ClaimToken: ""}
		assert.False(t, issue.HeldByExactWorkerAndClaimToken("worker-a", ""))
	})

	t.Run("wrong worker is not held", func(t *testing.T) {
		t.Parallel()
		issue := &Issue{Status: ops.StatusClaimed, ClaimedBy: "worker-a", ClaimToken: "token-a"}
		assert.False(t, issue.HeldByExactWorkerAndClaimToken("worker-b", "token-a"))
	})

	t.Run("wrong token is not held", func(t *testing.T) {
		t.Parallel()
		issue := &Issue{Status: ops.StatusClaimed, ClaimedBy: "worker-a", ClaimToken: "token-a"}
		assert.False(t, issue.HeldByExactWorkerAndClaimToken("worker-a", "token-b"))
	})

	t.Run("exact worker and token in claimed status is held", func(t *testing.T) {
		t.Parallel()
		issue := &Issue{Status: ops.StatusClaimed, ClaimedBy: "worker-a", ClaimToken: "token-a"}
		assert.True(t, issue.HeldByExactWorkerAndClaimToken("worker-a", "token-a"))
	})

	for _, status := range []string{
		ops.StatusOpen, ops.StatusInProgress, ops.StatusBlocked, ops.StatusDone, ops.StatusMerged, ops.StatusCancelled,
	} {
		t.Run("not held in status "+status, func(t *testing.T) {
			t.Parallel()
			issue := &Issue{Status: status, ClaimedBy: "worker-a", ClaimToken: "token-a"}
			assert.False(t, issue.HeldByExactWorkerAndClaimToken("worker-a", "token-a"))
		})
	}
}
