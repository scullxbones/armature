package bootstrap

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPrepareHarness_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	_, err := PrepareHarness([]string{"nope"}, false, false)
	require.EqualError(t, err, "build harness setup plan: unknown platform: nope")
	_, err = PrepareHarness([]string{"codex"}, false, false)
	require.EqualError(t, err, "platform codex has no supported requested artifacts")
	plan, err := PrepareHarness([]string{"codex"}, true, true)
	require.NoError(t, err)
	require.Equal(t, targetGlobal, plan.Target)
	plan, err = PrepareHarness(nil, false, false)
	require.NoError(t, err)
	require.NotEmpty(t, plan.Rows)
}

func TestGuardAndContext_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	err := Guard(opsBranchName, true, "/repo", false, false)
	require.EqualError(t, err, "refusing to bootstrap a checkout of the _armature ops branch (path /repo): run bootstrap from the main repository instead")
	require.NoError(t, Guard(opsBranchName, false, "/repo", false, false))
	require.NoError(t, Guard("main", true, "/repo", false, true))
	err = Guard("main", true, "/repo", true, true)
	require.EqualError(t, err, "working tree is dirty (contains uncommitted changes): please commit or stash your changes before running bootstrap")
	require.NoError(t, Guard("main", true, "/repo", true, false))

	custom, err := Context(false, "/x", "custom", true)
	require.NoError(t, err)
	require.Empty(t, custom)
	_, err = Context(true, "/repo/custom-ops", "custom-ops", true)
	require.Error(t, err)
	require.Contains(t, err.Error(), "pre-collapse custom ops worktree")
	custom, err = Context(true, "/repo/custom-ops", "custom-ops", false)
	require.NoError(t, err)
	require.Equal(t, "/repo/custom-ops", custom)
	custom, err = Context(true, "/repo/.armature", ".armature", false)
	require.NoError(t, err)
	require.Empty(t, custom)
}

func TestLegacyFacade_REQ_SB_T9(t *testing.T) {
	t.Parallel()
	proceed, touch, line, err := Legacy(false, false, false, 2, "", "", true)
	require.NoError(t, err)
	require.True(t, proceed)
	require.True(t, touch)
	require.Contains(t, line, "%s")
	proceed, touch, _, err = Legacy(true, false, false, 2, "", "", false)
	require.NoError(t, err)
	require.False(t, proceed)
	require.False(t, touch)
	_, _, _, err = Legacy(false, false, false, 0, "boom", "", false)
	require.EqualError(t, err, "check for legacy layout: boom")
}

func TestCollapseFacade_REQ_LNGHZN_S1(t *testing.T) {
	t.Parallel()
	need, skip, _, _, _, _, _, _, _, err := Collapse(true, 1, "", "", nil, nil, nil, true)
	require.NoError(t, err)
	require.True(t, need)
	require.False(t, skip)
	need, _, _, _, _, _, _, _, _, err = Collapse(true, 0, "", "", nil, nil, nil, true)
	require.NoError(t, err)
	require.False(t, need)
	need, _, _, _, _, _, _, _, _, err = Collapse(false, 1, "", "", nil, nil, nil, true)
	require.NoError(t, err)
	require.False(t, need)

	_, skip, _, _, _, _, _, _, _, err = Collapse(false, 1, "", "", nil, nil, nil, false)
	require.NoError(t, err)
	require.True(t, skip)
	_, _, _, _, _, _, _, _, _, err = Collapse(true, 2, "denied", "", nil, nil, nil, false)
	require.EqualError(t, err, "check for inner .armature/ directory: denied")
	_, skip, debris, commit, dual, guide, add, remove, warn, err := Collapse(
		true, 1, "", "",
		[]string{"notes.txt", ".armature/sources/a.cache"},
		[]bool{true, false}, []bool{false, false}, false,
	)
	require.NoError(t, err)
	require.False(t, skip)
	require.Equal(t, []string{".armature/sources/a.cache"}, debris)
	require.Contains(t, commit, "pre-LNGHZN-B1")
	require.Contains(t, dual, "%s")
	require.Contains(t, guide, "safety snapshot")
	require.Equal(t, ".armature/", add)
	require.Equal(t, ".arm/", remove)
	require.Contains(t, warn, "exclude")

	active, copy, _, _ := Flatten(false, true)
	require.False(t, active)
	require.False(t, copy)
	active, copy, flatCommit, roots := Flatten(true, true)
	require.True(t, active)
	require.True(t, copy)
	require.Contains(t, flatCommit, "collapse")
	require.Contains(t, roots, "ops")
	require.ErrorIs(t, ConfigError(os.ErrNotExist, "/wt", "/bak"), os.ErrNotExist)
}

func TestLayoutAndScaffoldFacade_REQ_SB_T9(t *testing.T) {
	t.Parallel()
	wt, issues, collapsed, excludes := Layout("/repo", "", "", false, false, false, false)
	require.Equal(t, "/repo/.armature", wt)
	require.Equal(t, issues, wt)
	require.True(t, collapsed)
	require.Equal(t, 2, excludes.Len())
	_, add, _, _, stage := excludes.At(0)
	require.Equal(t, ".armature/", add)
	require.NotEmpty(t, stage)

	wt, _, collapsed, _ = Layout("/repo", "/repo/custom-ops", "custom-ops", false, false, false, false)
	require.Equal(t, "/repo/custom-ops", wt)
	require.True(t, collapsed)

	drive := Scaffold(true, true, true, false, true, 0, true, 1)
	require.Positive(t, drive.Len())
	status, format := drive.Status(true)
	require.Equal(t, "initialized", status)
	require.Contains(t, format, "collapsed layout")
	status, format = drive.Status(false)
	require.Equal(t, "initialized", status)
	require.Contains(t, format, "dual-branch")
	var sawLegacy, sawCopy, sawNote, sawDirs bool
	for i := 0; i < drive.Len(); i++ {
		kind, _, msg, source, paths := drive.At(i)
		switch kind {
		case "write-config":
			require.Equal(t, "legacy", source)
			sawLegacy = true
		case "copy-legacy":
			require.Contains(t, msg, "%d")
			sawCopy = true
		case "note-backups":
			require.Contains(t, msg, "%s")
			sawNote = true
		case "prepare-dirs":
			require.Contains(t, paths, "ops")
			sawDirs = true
		}
	}
	require.True(t, sawLegacy && sawCopy && sawNote && sawDirs)

	invalid := Scaffold(true, true, true, false, true, 0, true, 3)
	kind, _, _, _, _ := invalid.At(1)
	require.Equal(t, "warn-legacy-config", kind)
	missing := Scaffold(true, true, true, false, true, 0, true, 2)
	kind, _, _, _, _ = missing.At(1)
	require.Equal(t, "copy-legacy", kind)
	unused := Scaffold(true, false, false, false, false, 4, true, 0)
	status, _ = unused.Status(true)
	require.Equal(t, "initialized", status)
	kept := Scaffold(true, false, false, false, true, 2, false, 0)
	status, _ = kept.Status(true)
	require.Equal(t, "already_initialized", status)

	line, ok := HumanLine(HarnessArtifactResult{Platform: "codex", Artifact: "skills", Status: StatusUnsupported})
	require.True(t, ok)
	require.Contains(t, line, "unsupported")
	_, ok = HumanLine(HarnessArtifactResult{Status: StatusOK})
	require.False(t, ok)
	line, ok = HumanLine(HarnessArtifactResult{Platform: "claude", Artifact: "skills", Status: StatusSkipped, Note: "kept"})
	require.True(t, ok)
	require.Contains(t, line, "kept")
}
