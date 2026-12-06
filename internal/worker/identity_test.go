package worker

import (
	"context"
	"os/exec"
	"testing"

	"github.com/scullxbones/armature/internal/gittest"
	"github.com/scullxbones/armature/internal/portfake"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func initTempRepo(t *testing.T) string {
	t.Helper()
	return gittest.InitRepo(t)
}

func run(t *testing.T, dir string, name string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), name, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "command %s %v failed: %s", name, args, out)
}

func TestGenerateAndStoreWorkerID(t *testing.T) {
	t.Parallel()
	repo := initTempRepo(t)

	ident, err := Init(portfake.IO(), InitWorkerInput{RepoPath: repo})
	require.NoError(t, err)
	assert.Len(t, ident.ID, 36)

	got, err := GetWorkerID(portfake.IO(), repo)
	require.NoError(t, err)
	assert.Equal(t, ident.ID, got)
}

func TestGetWorkerID_NotSet(t *testing.T) {
	t.Parallel()
	repo := initTempRepo(t)

	_, err := GetWorkerID(portfake.IO(), repo)
	assert.Error(t, err)
}

func TestCheckWorkerID(t *testing.T) {
	t.Parallel()
	repo := initTempRepo(t)

	ok, _ := CheckWorkerID(portfake.IO(), repo)
	assert.False(t, ok)

	_, err := Init(portfake.IO(), InitWorkerInput{RepoPath: repo})
	require.NoError(t, err)

	ok, id := CheckWorkerID(portfake.IO(), repo)
	assert.True(t, ok)
	assert.Len(t, id, 36)
}
