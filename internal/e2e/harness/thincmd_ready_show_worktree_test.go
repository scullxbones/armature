package harness_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReadyListsVerifiedTaskAndHonorsFilters_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	story := taskIssue("THIN-READY-STORY", "story.go")
	story["type"] = "story"
	child := taskIssue("THIN-READY-CHILD", "child.go")
	child["parent"] = "THIN-READY-STORY"
	other := taskIssue("THIN-READY-OTHER", "other.go")
	blocked := taskIssue("THIN-READY-BLOCKED", "blocked.go")
	blocked["blocked_by"] = []string{"THIN-READY-CHILD"}
	applyVerified(t, h, []map[string]any{story, child, other, blocked})

	ready := armHuman(h, h.WorkDir, "ready")
	requireOK(t, ready)
	requireText(t, ready, "THIN-READY-CHILD")
	requireText(t, ready, "THIN-READY-OTHER")
	require.NotContains(t, ready.Combined(), "THIN-READY-BLOCKED")

	parent := armHuman(h, h.WorkDir, "ready", "--parent", "THIN-READY-STORY")
	requireOK(t, parent)
	requireText(t, parent, "THIN-READY-CHILD")
	require.NotContains(t, parent.Combined(), "THIN-READY-OTHER")

	assigned := armHuman(h, h.WorkDir, "ready", "--assigned-to", "nobody-worker")
	requireOK(t, assigned)
	require.NotContains(t, assigned.Combined(), "THIN-READY-CHILD")

	waves := armHuman(h, h.WorkDir, "ready", "--waves")
	requireOK(t, waves)
	requireText(t, waves, `"waves"`)
	plain := armHuman(h, h.WorkDir, "ready")
	requireOK(t, plain)
	require.NotContains(t, plain.Combined(), `"waves"`)

	explain := armHuman(h, h.WorkDir, "ready", "--explain")
	requireOK(t, explain)
	requireText(t, explain, "THIN-READY-BLOCKED")
}

func TestShowRequiresIssueAndPrintsFields_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	applyVerified(t, h, []map[string]any{
		taskIssue("THIN-SHOW-A", "a.go"),
		taskIssue("THIN-SHOW-B", "b.go"),
	})

	missing := armHuman(h, h.WorkDir, "show")
	requireFail(t, missing)
	requireText(t, missing, "issue ID is required")

	unknown := armHuman(h, h.WorkDir, "show", "THIN-NOPE")
	requireFail(t, unknown)
	requireText(t, unknown, `issue "THIN-NOPE" not found`)

	require.Equal(t, "open", showField(t, h, h.WorkDir, "THIN-SHOW-A", "status"))
	both := armHuman(h, h.WorkDir, "show", "THIN-SHOW-A", "THIN-SHOW-B")
	requireOK(t, both)
	requireText(t, both, "THIN-SHOW-A")
	requireText(t, both, "THIN-SHOW-B")
	requireText(t, both, "---")

	js := armFormat(h, h.WorkDir, "json", "show", "--issue", "THIN-SHOW-A")
	requireOK(t, js)
	requireText(t, js, "THIN-SHOW-A")
	requireText(t, js, `"status"`)
}

func TestWorktreeListEmptyThenBound_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	empty := armHuman(h, h.WorkDir, "worktree", "list")
	requireOK(t, empty)
	requireText(t, empty, "No worktrees found or all are in order.")

	applyVerified(t, h, []map[string]any{taskIssue("THIN-WT", "wt.go")})
	wt := claimWorktree(t, h, "THIN-WT")
	listed := armHuman(h, h.WorkDir, "worktree", "list")
	requireOK(t, listed)
	requireText(t, listed, "BOUND WORKTREES:")
	requireText(t, listed, "THIN-WT")

	stray := filepath.Join(h.WorkDir, ".worktrees", "stray")
	gitOK(t, h.WorkDir, "worktree", "add", "-b", "stray-branch", stray, "HEAD")
	again := armHuman(h, h.WorkDir, "worktree", "list")
	requireOK(t, again)
	requireText(t, again, "UNRECOGNIZED")
	requireText(t, again, stray)
	_ = wt
}

func TestWorktreeGCDryRunNone_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	res := armHuman(h, h.WorkDir, "worktree", "gc", "--dry-run")
	requireOK(t, res)
	requireText(t, res, "dry-run: no worktrees to remove")
}

func TestWorktreeGCRemovesCancelled_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	applyVerified(t, h, []map[string]any{taskIssue("THIN-GC", "gc.go")})
	wt := claimWorktree(t, h, "THIN-GC")

	dry := armHuman(h, h.WorkDir, "worktree", "gc", "--dry-run")
	requireOK(t, dry)
	requireText(t, dry, "dry-run: no worktrees to remove")
	require.DirExists(t, wt)

	cancelled := armHuman(h, wt, "transition", "--issue", "THIN-GC", "--to", "cancelled")
	requireOK(t, cancelled)
	require.Equal(t, "cancelled", showField(t, h, h.WorkDir, "THIN-GC", "status"))

	preview := armHuman(h, h.WorkDir, "worktree", "gc", "--dry-run")
	requireOK(t, preview)
	requireText(t, preview, "dry-run: would remove")
	requireText(t, preview, "THIN-GC")
	require.DirExists(t, wt)

	removed := armHuman(h, h.WorkDir, "worktree", "gc")
	requireOK(t, removed)
	requireText(t, removed, "Removed 1 worktree(s)")
	requireText(t, removed, "THIN-GC")
	_, err := os.Stat(wt)
	require.True(t, os.IsNotExist(err))
}
