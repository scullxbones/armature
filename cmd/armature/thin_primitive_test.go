package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scullxbones/armature/internal/testexec"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestThinPrimitiveDoneMergeAndPromoteWithoutForceOrReview(t *testing.T) {
	t.Parallel()
	repo := setupRepoWithTask(t)
	run(t, repo, "git", "branch", "-M", "main")

	require.NoError(t, os.WriteFile(filepath.Join(repo, ".gitignore"), []byte(".pytest_cache/\n"), 0o644))
	run(t, repo, "git", "add", ".gitignore")
	run(t, repo, "git", "commit", "-m", "chore: ignore pytest cache")

	_, err := runTrls(t, repo, "claim", "--issue", "task-01", "--worktree")
	require.NoError(t, err)

	wt := filepath.Join(repo, ".worktrees", "task-01")
	require.NoError(t, os.MkdirAll(filepath.Join(wt, ".pytest_cache"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(wt, ".pytest_cache", "dummy"), []byte("cache"), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(wt, "cmd", "armature"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(wt, "cmd", "armature", "task_01.go"), []byte("package main\n"), 0o644))
	run(t, wt, "git", "add", "cmd/armature/task_01.go")
	run(t, wt, "git", "commit", "-m", "feat(task-01): add task file")

	out, stderr, err := runTrlsWithStderr(t, wt, "transition", "--issue", "task-01", "--to", "done",
		"--outcome", "Implemented the scoped task file and verified the delivery gate")
	require.NoError(t, err, "stdout=%s stderr=%s", out, stderr)
	assert.Contains(t, stderr, "done on its branch")
	assert.Contains(t, stderr, "arm merged --issue task-01")

	_, err = runTrls(t, repo, "materialize")
	require.NoError(t, err)

	doctorOut, doctorErr := runTrls(t, repo, "doctor", "--format", "agent")
	if doctorErr != nil {
		t.Logf("doctor after done: %v", doctorErr)
	}
	assert.Contains(t, doctorOut, `"check":"D15"`)
	assert.Contains(t, doctorOut, `"severity":"warning"`)
	assert.Contains(t, doctorOut, "task-01")

	listOut, err := runTrls(t, repo, "--format", "human", "list")
	require.NoError(t, err)
	assert.Contains(t, listOut, "task-01")
	assert.Contains(t, listOut, "done is not merged")

	_, err = runTrls(t, repo, "merged", "--issue", "task-01")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "not on the integration branch")

	run(t, repo, "git", "checkout", "main")
	run(t, repo, "git", "-c", "core.hooksPath=/dev/null", "merge", "--no-ff", "-m", "merge task-01", "task/task-01")

	_, err = runTrls(t, repo, "merged", "--issue", "task-01")
	require.NoError(t, err)

	status, err := runTrls(t, repo, "show", "--issue", "task-01", "--field", "status")
	require.NoError(t, err)
	assert.Equal(t, "merged\n", status)

	doctorOut, doctorErr = runTrls(t, repo, "doctor", "--format", "agent")
	if doctorErr != nil {
		t.Logf("doctor after merged: %v", doctorErr)
	}
	assert.Contains(t, doctorOut, `"check":"D15","severity":"ok"`)
}

func TestGateRunRejectsExitFiveAndVacuousZeroTests(t *testing.T) {
	t.Parallel()
	repo := setupRepoWithTask(t)

	writeGatesConfig(t, repo, map[string][]string{
		"full": {"sh", "-c", "exit 5"},
	})
	_, err := runTrls(t, repo, "gate", "run", "full")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "exited 5")

	wrapper := filepath.Join(repo, "zero-tests.sh")
	testexec.Write(t, wrapper, []byte("#!/bin/sh\necho 'collected 0 items'\necho 'no tests ran'\nexit 0\n"))
	run(t, repo, "git", "add", "zero-tests.sh")
	run(t, repo, "git", "commit", "-m", "test: add vacuous gate wrapper")
	writeGatesConfig(t, repo, map[string][]string{
		"full": {wrapper},
	})
	_, err = runTrls(t, repo, "gate", "run", "full")
	require.Error(t, err)
	assert.True(t, strings.Contains(err.Error(), "vacuous gate") || strings.Contains(err.Error(), "zero tests"),
		"vacuous wrapper must fail: %v", err)
}
