package harness_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const gcEnvelopeHint = "arm worktree list classifies bound, orphan, ghost, and gc-ready worktrees"

func TestWorktreeGCEnvelope_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)

	dryNone := armFormat(h, h.WorkDir, "json", "worktree", "gc", "--dry-run")
	requireExit(t, dryNone, 0)
	requireGCStdout(t, dryNone, gcEnvelopeJSON(0, `[]`, []string{
		"dry-run: no worktrees would be removed",
		gcEnvelopeHint,
	}, `"ambiguous":[],"ambiguous_count":0,"dry_run":true,"would_remove":[],"would_remove_count":0`))

	agentNone := armFormat(h, h.WorkDir, "agent", "worktree", "gc", "--dry-run")
	requireExit(t, agentNone, 0)
	require.Equal(t, dryNone.Stdout, agentNone.Stdout)
	require.Empty(t, agentNone.Stderr)

	applyNone := armFormat(h, h.WorkDir, "json", "worktree", "gc")
	requireExit(t, applyNone, 0)
	requireGCStdout(t, applyNone, gcEnvelopeJSON(0, `[]`, []string{
		"no worktrees removed",
		gcEnvelopeHint,
	}, `"ambiguous":[],"ambiguous_count":0,"failed":[],"failed_count":0,"removed":[],"removed_count":0,"skipped":[],"skipped_count":0`))

	applyVerified(t, h, []map[string]any{
		taskIssue("THIN-GC-A", "a.go"),
		taskIssue("THIN-GC-B", "b.go"),
		taskIssue("THIN-GC-C", "c.go"),
	})
	bound := claimWorktree(t, h, "THIN-GC-A")
	stray1 := bindStrayWorktree(t, h.WorkDir, "THIN-GC-B", "thin-gc-b-1")
	stray2 := bindStrayWorktree(t, h.WorkDir, "THIN-GC-B", "thin-gc-b-2")
	custom := filepath.Join(h.TempDir, "thin-gc-c")
	claimed := armHuman(h, h.WorkDir, "claim", "THIN-GC-C", "--worktree", custom)
	requireOK(t, claimed)
	require.NoError(t, os.WriteFile(filepath.Join(custom, "worker-output.txt"), []byte("keep this\n"), 0o600))
	for _, id := range []string{"THIN-GC-A", "THIN-GC-B", "THIN-GC-C"} {
		cancelled := armHuman(h, h.WorkDir, "transition", "--issue", id, "--to", "cancelled", "--force")
		requireOK(t, cancelled)
	}

	dry := armFormat(h, h.WorkDir, "json", "worktree", "gc", "--dry-run")
	requireExit(t, dry, 1)
	require.Equal(t, "1 ambiguous GC candidate(s) not removed; resolve manually\n", dry.Stderr)
	dryRows := `[{"id":"THIN-GC-A","action":"would_remove"},` +
		`{"id":"THIN-GC-C","action":"would_remove"},{"id":"THIN-GC-B","action":"ambiguous"}]`
	dryAdjuncts := `"ambiguous":["THIN-GC-B"],"ambiguous_count":1,"dry_run":true,` +
		`"would_remove":["THIN-GC-A","THIN-GC-C"],"would_remove_count":2`
	require.Equal(t, gcEnvelopeJSON(3, dryRows, []string{
		"dry-run: no worktrees were removed",
		gcEnvelopeHint,
	}, dryAdjuncts), dry.Stdout)
	require.DirExists(t, bound)
	require.DirExists(t, custom)
	require.DirExists(t, stray1)
	require.DirExists(t, stray2)

	removed := armFormat(h, h.WorkDir, "json", "worktree", "gc")
	requireExit(t, removed, 1)
	require.Equal(t, "failed to remove 1 worktree(s)\n", removed.Stderr)
	applyRows := `[{"id":"THIN-GC-A","action":"removed"},` +
		`{"id":"THIN-GC-C","action":"failed"},{"id":"THIN-GC-B","action":"ambiguous"}]`
	applyAdjuncts := `"ambiguous":["THIN-GC-B"],"ambiguous_count":1,"failed":["THIN-GC-C"],"failed_count":1,` +
		`"removed":["THIN-GC-A"],"removed_count":1,"skipped":[],"skipped_count":0`
	require.Equal(t, gcEnvelopeJSON(3, applyRows, []string{gcEnvelopeHint}, applyAdjuncts), removed.Stdout)
	_, err := os.Stat(bound)
	require.True(t, os.IsNotExist(err))
	require.DirExists(t, custom)
	contents, readErr := os.ReadFile(filepath.Join(custom, "worker-output.txt"))
	require.NoError(t, readErr)
	require.Equal(t, "keep this\n", string(contents))
	require.DirExists(t, stray1)
	require.DirExists(t, stray2)
}

func requireGCStdout(t *testing.T, res RunResult, stdout string) {
	t.Helper()
	require.Empty(t, res.Stderr)
	require.Equal(t, stdout, res.Stdout)
}

func gcEnvelopeJSON(count int, rows string, help []string, adjuncts string) string {
	quoted := make([]string, len(help))
	for i, line := range help {
		quoted[i] = `"` + line + `"`
	}
	return `{"count":` + strconv.Itoa(count) + `,"worktrees":` + rows + `,` + adjuncts + `,"help":[` + strings.Join(quoted, ",") + "]}\n"
}

func bindStrayWorktree(t *testing.T, repo, id, leaf string) string {
	t.Helper()
	path := filepath.Join(repo, ".worktrees", leaf)
	gitOK(t, repo, "worktree", "add", "-b", leaf, path, "HEAD")
	gitDir := strings.TrimSpace(gitOK(t, path, "rev-parse", "--git-dir"))
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(path, gitDir)
	}
	require.NoError(t, os.WriteFile(filepath.Join(gitDir, "armature-issue-id"), []byte(id), 0o600))
	return path
}
