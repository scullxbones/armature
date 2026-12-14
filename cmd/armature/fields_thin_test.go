package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestShowFieldTwoIssues_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	repo := setupRepoWithStoryAndTask(t)

	out, err := runTrls(t, repo, "show", "story-01", "task-01", "--field", "id")
	require.NoError(t, err)
	require.Equal(t, "story-01\ntask-01\n", out)
}
