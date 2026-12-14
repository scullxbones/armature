package gittest

import (
	"testing"

	"github.com/scullxbones/armature/internal/gitoid"
	"github.com/stretchr/testify/require"
)

func TestResolveRevision_AbsentFullSHA(t *testing.T) {
	t.Parallel()
	repo := InitRepo(t)
	Git(t, repo, "commit", "--allow-empty", "-m", "init")
	r := Open(repo)

	absent := gitoid.PadSHA1("a")
	if _, err := gitCombined(repo, "cat-file", "-e", absent); err == nil {
		t.Fatal("fixture sha must be absent")
	}
	if _, err := r.ResolveRevision(absent); err == nil {
		t.Fatal("absent full sha must not resolve")
	}

	Git(t, repo, "commit", "--allow-empty", "-m", "second")
	parent := GitOutput(t, repo, "rev-parse", "HEAD^")
	got, err := r.ResolveRevision("HEAD^")
	require.NoError(t, err)
	require.Equal(t, parent, got)

	Git(t, repo, "tag", "-a", "ann", "-m", "note")
	tagID := GitOutput(t, repo, "rev-parse", "ann")
	got, err = r.ResolveRevision("ann")
	require.NoError(t, err)
	require.Equal(t, tagID, got)
	require.NotEqual(t, GitOutput(t, repo, "rev-parse", "HEAD"), got)

	tree := GitOutput(t, repo, "rev-parse", "HEAD^{tree}")
	got, err = r.ResolveRevision(tree)
	require.NoError(t, err)
	require.Equal(t, tree, got)
}
