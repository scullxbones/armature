package harness_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBootstrapInitializesCollapsedLayout_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := freshRepo(t)

	res := armHuman(h, h.WorkDir, "bootstrap")
	requireOK(t, res)
	requireText(t, res, "Initialized Armature in collapsed layout")
	requireText(t, res, "Deployed skills to")
	requireText(t, res, "Bootstrap complete.")
	require.DirExists(t, filepath.Join(h.WorkDir, ".armature", "ops"))
	require.FileExists(t, filepath.Join(h.WorkDir, ".armature", "config.json"))
	require.DirExists(t, filepath.Join(h.WorkDir, ".claude", "skills"))
	gitfile, err := os.Stat(filepath.Join(h.WorkDir, ".armature", ".git"))
	require.NoError(t, err)
	require.False(t, gitfile.IsDir(), ".armature/.git should be a worktree pointer")
	exclude, err := os.ReadFile(filepath.Join(h.WorkDir, ".git", "info", "exclude"))
	require.NoError(t, err)
	require.Contains(t, string(exclude), ".armature/")
	require.Contains(t, string(exclude), ".worktrees/")
	require.Contains(t, gitOK(t, h.WorkDir, "config", "--get", "armature.ops-worktree-path"),
		filepath.Join(h.WorkDir, ".armature"))
}

func TestBootstrapJSONReportsInitialized_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := freshRepo(t)
	res := armFormat(h, h.WorkDir, "json", "bootstrap")
	requireOK(t, res)
	requireText(t, res, `"repo_setup"`)
	requireText(t, res, `"status": "initialized"`)
	requireText(t, res, `"harness_setup"`)
}

func TestBootstrapSecondRunIsAlreadyInitialized_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := freshRepo(t)
	requireOK(t, armHuman(h, h.WorkDir, "bootstrap"))
	res := armHuman(h, h.WorkDir, "bootstrap")
	requireOK(t, res)
	requireText(t, res, "Armature already initialized")
	requireText(t, res, "Bootstrap complete.")
	require.FileExists(t, filepath.Join(h.WorkDir, ".armature", "config.json"))
}

func TestBootstrapRejectsUnknownPlatform_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := freshRepo(t)
	res := armHuman(h, h.WorkDir, "bootstrap", "--platform", "nope")
	requireFail(t, res)
	requireText(t, res, "unknown platform: nope")
	_, err := os.Stat(filepath.Join(h.WorkDir, ".armature"))
	require.True(t, os.IsNotExist(err), "rejected platform must not leave a repo setup behind")
}

func TestBootstrapRejectsPlatformWithoutRequestedArtifacts_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := freshRepo(t)
	res := armHuman(h, h.WorkDir, "bootstrap", "--platform", "codex")
	requireFail(t, res)
	requireText(t, res, "platform codex has no supported requested artifacts")

	withHooks := armHuman(h, h.WorkDir, "bootstrap", "--platform", "codex", "--with-hooks")
	requireOK(t, withHooks)
	requireText(t, withHooks, "Bootstrap complete.")
}

func TestBootstrapRejectsDirtyWorktree_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := freshRepo(t)
	require.NoError(t, os.WriteFile(filepath.Join(h.WorkDir, "README.md"), []byte("tracked\n"), 0o600))
	gitOK(t, h.WorkDir, "add", "README.md")
	gitOK(t, h.WorkDir, "commit", "-m", "track readme")
	require.NoError(t, os.WriteFile(filepath.Join(h.WorkDir, "README.md"), []byte("dirty\n"), 0o600))
	res := armHuman(h, h.WorkDir, "bootstrap")
	requireFail(t, res)
	requireText(t, res, "working tree is dirty (contains uncommitted changes)")
	_, err := os.Stat(filepath.Join(h.WorkDir, ".armature", "config.json"))
	require.True(t, os.IsNotExist(err))
}

func TestBootstrapRejectsOpsBranchCheckout_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := freshRepo(t)
	requireOK(t, armHuman(h, h.WorkDir, "bootstrap"))
	ops := filepath.Join(h.WorkDir, ".armature")
	res := armHuman(h, ops, "bootstrap")
	requireFail(t, res)
	requireText(t, res, "refusing to bootstrap a checkout of the _armature ops branch")
}

func TestBootstrapMigratesDualBranchLayout_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := freshRepo(t)
	gitOK(t, h.WorkDir, "switch", "--orphan", "_armature")
	gitOK(t, h.WorkDir, "commit", "--allow-empty", "-m", "ops")
	gitOK(t, h.WorkDir, "switch", "main")
	armPath := filepath.Join(h.WorkDir, ".arm")
	gitOK(t, h.WorkDir, "worktree", "add", armPath, "_armature")
	require.NoError(t, os.MkdirAll(filepath.Join(armPath, ".armature", "ops"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(armPath, ".armature", "ops", "seed.log"), []byte("seed\n"), 0o600))
	gitOK(t, armPath, "add", ".armature")
	gitOK(t, armPath, "commit", "-m", "seed dual-branch ops")

	res := armHuman(h, h.WorkDir, "bootstrap")
	requireOK(t, res)
	requireText(t, res, "Migrated dual-branch .arm/.armature layout to collapsed .armature")
	_, err := os.Stat(armPath)
	require.True(t, os.IsNotExist(err), ".arm worktree should be collapsed away")
	seed, err := os.ReadFile(filepath.Join(h.WorkDir, ".armature", "ops", "seed.log"))
	require.NoError(t, err)
	require.Equal(t, "seed\n", string(seed))
	require.DirExists(t, filepath.Join(h.WorkDir, ".claude", "skills"))
}

func TestBootstrapRejectsDirtyDualBranchWorktree_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := freshRepo(t)
	gitOK(t, h.WorkDir, "switch", "--orphan", "_armature")
	gitOK(t, h.WorkDir, "commit", "--allow-empty", "-m", "ops")
	gitOK(t, h.WorkDir, "switch", "main")
	armPath := filepath.Join(h.WorkDir, ".arm")
	gitOK(t, h.WorkDir, "worktree", "add", armPath, "_armature")
	require.NoError(t, os.MkdirAll(filepath.Join(armPath, ".armature", "ops"), 0o750))
	tracked := filepath.Join(armPath, "tracked.txt")
	require.NoError(t, os.WriteFile(tracked, []byte("v1"), 0o600))
	gitOK(t, armPath, "add", "tracked.txt")
	gitOK(t, armPath, "commit", "-m", "track")
	require.NoError(t, os.WriteFile(tracked, []byte("v2"), 0o600))

	res := armHuman(h, h.WorkDir, "bootstrap")
	requireFail(t, res)
	requireText(t, res, "_armature worktree has uncommitted changes")
	require.DirExists(t, armPath)
}
