package harness_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWorktreeGCWarnsPassThroughAndDropsParent_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	applyVerified(t, h, []map[string]any{taskIssue("THIN-RM", "rm.go")})
	wt := claimWorktree(t, h, "THIN-RM")

	parentKey := "branch.task/THIN-RM.armature-parent"
	parent := strings.TrimSpace(gitOK(t, h.WorkDir, "config", "--get", parentKey))
	require.NotEmpty(t, parent)

	gitDir := strings.TrimSpace(gitOK(t, wt, "rev-parse", "--absolute-git-dir"))
	require.NoError(t, os.WriteFile(filepath.Join(gitDir, "armature-hook.log"), []byte("t pass-through: planted\n"), 0o600))

	cancelled := armHuman(h, wt, "transition", "--issue", "THIN-RM", "--to", "cancelled")
	requireOK(t, cancelled)
	require.Equal(t, "cancelled", showField(t, h, h.WorkDir, "THIN-RM", "status"))

	removed := armHuman(h, h.WorkDir, "worktree", "gc")
	requireOK(t, removed)
	require.Contains(t, removed.Stdout, "Removed 1 worktree(s):\n  THIN-RM\n")
	require.Contains(t, removed.Stderr, "Warning: THIN-RM has pass-through entries in armature-hook.log\n")
	_, statErr := os.Stat(wt)
	require.True(t, os.IsNotExist(statErr))

	cmd := exec.CommandContext(t.Context(), "git", "config", "--get", parentKey)
	cmd.Dir = h.WorkDir
	out, err := cmd.CombinedOutput()
	require.Error(t, err)
	require.Empty(t, strings.TrimSpace(string(out)))
}
