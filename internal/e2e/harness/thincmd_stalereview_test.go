package harness_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestStaleReviewReportsCacheDrift_REQ_THINCMD is the #560 black-box for
// sources stale-review beyond the empty-manifest case. It drives the arm
// binary only: a registered source with no cache, a clean sync, a sync that
// failed, a cache whose bytes no longer match the stored fingerprint, a
// cited issue, and a corrupt manifest.
func TestStaleReviewReportsCacheDrift_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	applyVerified(t, h, []map[string]any{taskIssue("THIN-STALE", "spec.txt")})

	spec := filepath.Join(h.WorkDir, "spec.txt")
	require.NoError(t, os.WriteFile(spec, []byte("version one\n"), 0o600))
	added := armHuman(h, h.WorkDir, "sources", "add", "--url", spec, "--type", "filesystem", "--title", "Spec")
	requireOK(t, added)
	sourceID := sourceIDFromAdd(t, added)
	t.Logf("added source: %s", sourceID)

	missing := armFormat(h, h.WorkDir, "json", "sources", "stale-review")
	requireOK(t, missing)
	t.Logf("missing-cache stdout:\n%s", missing.Stdout)
	missed := decodeStaleReview(t, missing.Stdout)
	require.Equal(t, 1, missed.Count)
	require.Len(t, missed.Sources, 1)
	require.Equal(t, sourceID, missed.Sources[0].SourceID)
	require.Equal(t, "no cache found", missed.Sources[0].ChangeSummary)
	require.Nil(t, missed.Sources[0].CitedIssues)

	synced := armHuman(h, h.WorkDir, "sources", "sync")
	requireOK(t, synced)
	t.Logf("sync stdout:\n%s", synced.Stdout)
	none := armHuman(h, h.WorkDir, "sources", "stale-review")
	requireOK(t, none)
	t.Logf("clean stdout:\n%s", none.Stdout)
	require.Equal(t, "No stale sources detected.\n", none.Stdout)

	gone := filepath.Join(h.WorkDir, "missing-spec.txt")
	failedAdd := armHuman(h, h.WorkDir, "sources", "add", "--url", gone, "--type", "filesystem", "--title", "Missing")
	requireOK(t, failedAdd)
	failedID := sourceIDFromAdd(t, failedAdd)
	resynced := armHuman(h, h.WorkDir, "sources", "sync")
	requireOK(t, resynced)
	t.Logf("partial sync stdout:\n%s\nstderr:\n%s", resynced.Stdout, resynced.Stderr)
	staleOnly := armFormat(h, h.WorkDir, "json", "sources", "stale-review")
	requireOK(t, staleOnly)
	t.Logf("sync-failed stdout:\n%s", staleOnly.Stdout)
	failed := decodeStaleReview(t, staleOnly.Stdout)
	require.Equal(t, 1, failed.Count)
	require.Equal(t, failedID, failed.Sources[0].SourceID)
	require.Equal(t, "last sync failed; cached content may be stale", failed.Sources[0].ChangeSummary)
	require.Nil(t, failed.Sources[0].CitedIssues)

	linked := armHuman(h, h.WorkDir, "sources", "link", "THIN-STALE", "--source-id", sourceID)
	requireOK(t, linked)
	cache := filepath.Join(h.WorkDir, ".armature", "sources", sourceID+".cache")
	require.NoError(t, os.WriteFile(cache, []byte("tampered cache\n"), 0o600))

	drifted := armFormat(h, h.WorkDir, "json", "sources", "stale-review")
	requireOK(t, drifted)
	t.Logf("drifted stdout:\n%s", drifted.Stdout)
	both := decodeStaleReview(t, drifted.Stdout)
	require.Equal(t, 2, both.Count)
	require.Len(t, both.Sources, 2)
	require.Less(t, both.Sources[0].SourceID, both.Sources[1].SourceID)
	byID := map[string]staleSourceJSON{}
	for _, item := range both.Sources {
		byID[item.SourceID] = item
	}
	changed := byID[sourceID]
	require.Contains(t, changed.ChangeSummary, "fingerprint changed (stored: ")
	require.Contains(t, changed.ChangeSummary, ", current: ")
	require.Equal(t, []string{"THIN-STALE"}, changed.CitedIssues)
	require.Equal(t, "last sync failed; cached content may be stale", byID[failedID].ChangeSummary)
	require.Nil(t, byID[failedID].CitedIssues)

	manifest := filepath.Join(h.WorkDir, ".armature", "sources", "manifest.json")
	require.NoError(t, os.WriteFile(manifest, []byte("{ invalid json ]"), 0o600))
	corrupt := armHuman(h, h.WorkDir, "sources", "stale-review")
	t.Logf("corrupt exit=%d\nstdout:\n%s\nstderr:\n%s", corrupt.ExitCode, corrupt.Stdout, corrupt.Stderr)
	requireExit(t, corrupt, 1)
	requireText(t, corrupt, "Error [SOURCES-1]: verify sources: read manifest: parsing manifest:")
}

type staleReviewJSON struct {
	Count   int               `json:"count"`
	Sources []staleSourceJSON `json:"stale_sources"`
}

type staleSourceJSON struct {
	SourceID      string   `json:"source_id"`
	ChangeSummary string   `json:"change_summary"`
	CitedIssues   []string `json:"cited_issues"`
}

func decodeStaleReview(t *testing.T, stdout string) staleReviewJSON {
	t.Helper()
	var decoded staleReviewJSON
	require.NoError(t, json.Unmarshal([]byte(stdout), &decoded), "stdout:\n%s", stdout)
	return decoded
}

func sourceIDFromAdd(t *testing.T, res RunResult) string {
	t.Helper()
	for _, line := range strings.Split(res.Stdout, "\n") {
		const prefix = "added source "
		if !strings.HasPrefix(line, prefix) {
			continue
		}
		rest := strings.TrimPrefix(line, prefix)
		id, _, ok := strings.Cut(rest, " ")
		require.True(t, ok, "add line %q", line)
		return id
	}
	t.Fatalf("no source id in stdout:\n%s\nstderr:\n%s", res.Stdout, res.Stderr)
	return ""
}
