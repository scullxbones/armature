package harness_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestHookRecordsScopeRename_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	applyVerified(t, h, []map[string]any{taskIssue("THIN-REN", "old.txt")})
	wt := claimWorktree(t, h, "THIN-REN")

	require.NoError(t, os.WriteFile(filepath.Join(wt, "old.txt"), []byte("v1\n"), 0o600))
	gitOK(t, wt, "add", "old.txt")
	gitOK(t, wt, "commit", "-m", "add scoped file")
	gitOK(t, wt, "mv", "old.txt", "new.txt")
	gitOK(t, wt, "commit", "-m", "rename scoped file")

	post := armHuman(h, wt, "hook", "run", "post-commit")
	requireOK(t, post)
	requireText(t, post, "Heartbeat recorded for THIN-REN")
	requireText(t, post, "scope-rename: THIN-REN old.txt -> new.txt")
	require.NotContains(t, post.Stdout, "scope-delete:")

	scope := showField(t, h, h.WorkDir, "THIN-REN", "scope")
	require.Contains(t, scope, "new.txt")
	require.NotContains(t, scope, "old.txt")
}
