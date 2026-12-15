package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/scullxbones/armature/internal/gittest"
	"github.com/stretchr/testify/require"
)

func TestDecomposeApplyStructuredStdoutWriteError_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	repo := gittest.InitWithOrigin(t).Dir
	run(t, repo, "git", "commit", "--allow-empty", "-m", "init")
	_, err := runTrls(t, repo, "bootstrap")
	require.NoError(t, err)
	_, err = runTrls(t, repo, "worker-init")
	require.NoError(t, err)

	plan := filepath.Join(t.TempDir(), "empty.json")
	require.NoError(t, os.WriteFile(plan, []byte(`{"version":1,"title":"empty","issues":[]}`), 0o600))

	require.ErrorIs(t, runDecomposeApplyOut(t, repo, "dag", "apply", "--plan", plan, "--dry-run", "--format", "json"), errStdoutFull)
	require.ErrorIs(t, runDecomposeApplyOut(t, repo, "dag", "apply", "--plan", plan, "--format", "json"), errStdoutFull)
	require.ErrorIs(t, runDecomposeApplyOut(t, repo, "dag", "apply", "--plan", plan, "--dry-run", "--format", "agent"), errStdoutFull)
	require.NoError(t, runDecomposeApplyOut(t, repo, "dag", "apply", "--plan", plan, "--dry-run", "--format", "human"))
	require.NoError(t, runDecomposeApplyOut(t, repo, "dag", "apply", "--schema", "--format", "json"))
	require.NoError(t, runDecomposeApplyOut(t, repo, "dag", "apply", "--example", "--format", "json"))
}

var errStdoutFull = errors.New("stdout full")

type rejectStdout struct{}

func (rejectStdout) Write([]byte) (int, error) { return 0, errStdoutFull }

func runDecomposeApplyOut(t *testing.T, repo string, args ...string) error {
	t.Helper()
	root := testRoot(t, nil, rejectStdout{}, nil)
	root.SetArgs(append(append([]string{}, args...), "--repo", repo, "--non-interactive"))
	return root.Execute()
}
