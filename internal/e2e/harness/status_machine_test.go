package harness_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/scullxbones/armature/internal/e2e/harness"
	"github.com/stretchr/testify/require"
)

func TestClaimOnDoneAsksForReopen_REQ_STATUSMACHINE(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	applyVerified(t, h, []map[string]any{taskIssue("SM-DONE", "sm-done.go")})
	markDone(t, h, "SM-DONE")

	again := armHuman(h, h.WorkDir, "claim", "--issue", "SM-DONE", "--worktree")
	requireFail(t, again)
	requireText(t, again, "arm reopen")
	require.Equal(t, "done", showField(t, h, h.WorkDir, "SM-DONE", "status"))
}

func TestReopenLandsOpenFromEachAllowedStatus_REQ_STATUSMACHINE(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	applyVerified(t, h, []map[string]any{
		taskIssue("SM-CLAIM", "sm-claim.go"),
		taskIssue("SM-BLOCK", "sm-block.go"),
		taskIssue("SM-CANCEL", "sm-cancel.go"),
		taskIssue("SM-REOPEN-DONE", "sm-reopen-done.go"),
		taskIssue("SM-MERGE", "sm-merge.go"),
	})

	claimWorktree(t, h, "SM-CLAIM")
	reopenOpen(t, h, "SM-CLAIM")

	requireOK(t, armHuman(h, h.WorkDir, "transition", "--issue", "SM-BLOCK", "--to", "blocked"))
	reopenOpen(t, h, "SM-BLOCK")

	requireOK(t, armHuman(h, h.WorkDir, "transition", "--issue", "SM-CANCEL", "--to", "cancelled"))
	reopenOpen(t, h, "SM-CANCEL")

	markDone(t, h, "SM-REOPEN-DONE")
	reopenOpen(t, h, "SM-REOPEN-DONE")

	promoteLeaf(t, h, "SM-MERGE", "sm-merge.go")
	reopenOpen(t, h, "SM-MERGE")
}

func TestReopenHelpListsAllowedStatuses_REQ_STATUSMACHINE(t *testing.T) {
	t.Parallel()
	h := freshRepo(t)
	help := armHuman(h, h.WorkDir, "reopen", "--help")
	requireOK(t, help)
	requireText(t, help, "Reopen a done, blocked, claimed, cancelled, or merged issue")
}

func markDone(t *testing.T, h *harness.Harness, id string) {
	t.Helper()
	wt := claimWorktree(t, h, id)
	requireOK(t, armHuman(h, wt, "transition", "--issue", id, "--to", "in-progress"))
	name := id + ".txt"
	require.NoError(t, os.WriteFile(filepath.Join(wt, name), []byte("package scenario\n"), 0o600))
	gitOK(t, wt, "add", name)
	gitOK(t, wt, "commit", "-m", "feat: "+id)
	done := armHuman(h, wt, "transition", "--issue", id, "--to", "done",
		"--force", "--skip-delivery-gate", "--branch", gitBranch(t, wt),
		"--outcome", "scenario completed for the black-box proof")
	requireOK(t, done)
	require.Equal(t, "done", showField(t, h, h.WorkDir, id, "status"))
}

func reopenOpen(t *testing.T, h *harness.Harness, id string) {
	t.Helper()
	requireOK(t, armHuman(h, h.WorkDir, "reopen", "--issue", id))
	require.Equal(t, "open", showField(t, h, h.WorkDir, id, "status"))
}
