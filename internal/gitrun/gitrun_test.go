package gitrun_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scullxbones/armature/internal/gitrun"
	"github.com/scullxbones/armature/internal/gittest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMain(m *testing.M) {
	os.Exit(gittest.Main(m))
}

func TestCommandStripsRepoSelectionAndDisablesPrompts(t *testing.T) {
	t.Setenv("GIT_DIR", "/tmp/other.git")
	t.Setenv("GIT_WORK_TREE", "/tmp/other")
	t.Setenv("GIT_INDEX_FILE", "/tmp/index")
	t.Setenv("GIT_OBJECT_DIRECTORY", "/tmp/objects")
	t.Setenv("GIT_COMMON_DIR", "/tmp/common")
	t.Setenv("GIT_DIRECTORY", "/keep")

	cmd := gitrun.Command("/repo", "status", "--short")
	assert.Equal(t, []string{"git", "-C", "/repo", "status", "--short"}, cmd.Args)
	joined := "\n" + strings.Join(cmd.Env, "\n")
	for _, prefix := range []string{"\nGIT_DIR=", "\nGIT_WORK_TREE=", "\nGIT_INDEX_FILE=", "\nGIT_OBJECT_DIRECTORY=", "\nGIT_COMMON_DIR="} {
		assert.NotContains(t, joined, prefix)
	}
	assert.Contains(t, joined, "\nGIT_DIRECTORY=/keep")
	assert.Contains(t, joined, "\nGIT_TERMINAL_PROMPT=0")
	assert.Contains(t, joined, "\nGIT_EDITOR=true")
	assert.Contains(t, joined, "\nGIT_ASKPASS=true")
}

func TestInitWorktreeSetsMainHEAD(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	require.NoError(t, gitrun.Init(dir, false))
	head, err := os.ReadFile(filepath.Join(dir, ".git", "HEAD"))
	require.NoError(t, err)
	assert.Contains(t, string(head), "refs/heads/main")
}

func TestInitBareSetsMainHEAD(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "origin.git")
	require.NoError(t, gitrun.Init(dir, true))
	head, err := os.ReadFile(filepath.Join(dir, "HEAD"))
	require.NoError(t, err)
	assert.Contains(t, string(head), "refs/heads/main")
	_, err = os.Stat(filepath.Join(dir, ".git"))
	assert.True(t, os.IsNotExist(err))
}

func TestInitRejectsFilePath(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "not-a-dir")
	require.NoError(t, os.WriteFile(path, []byte("x"), 0o600))
	err := gitrun.Init(path, false)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cannot mkdir")
}

func TestInitAppliesExtraEnv(t *testing.T) {
	t.Parallel()
	bad := filepath.Join(t.TempDir(), "not-a-file")
	require.NoError(t, os.Mkdir(bad, 0o750))
	err := gitrun.Init(t.TempDir(), false, "GIT_CONFIG_GLOBAL="+bad)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "configuration files")
}

func TestInitIgnoresInheritedGitDir(t *testing.T) {
	other := t.TempDir()
	require.NoError(t, gitrun.Init(other, false))
	marker := filepath.Join(other, "KEEP")
	require.NoError(t, os.WriteFile(marker, []byte("untouched"), 0o644))
	headBefore, err := os.ReadFile(filepath.Join(other, ".git", "HEAD"))
	require.NoError(t, err)

	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	dir := t.TempDir()
	require.NoError(t, gitrun.Init(dir, false))

	head, err := os.ReadFile(filepath.Join(dir, ".git", "HEAD"))
	require.NoError(t, err)
	assert.Contains(t, string(head), "refs/heads/main")
	headAfter, err := os.ReadFile(filepath.Join(other, ".git", "HEAD"))
	require.NoError(t, err)
	assert.Equal(t, string(headBefore), string(headAfter))
	keep, err := os.ReadFile(marker)
	require.NoError(t, err)
	assert.Equal(t, "untouched", string(keep))
	_, err = os.Stat(filepath.Join(dir, "KEEP"))
	assert.True(t, os.IsNotExist(err))
}
