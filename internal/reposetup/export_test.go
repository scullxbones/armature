package reposetup

import (
	"os"
	"testing"

	"github.com/scullxbones/armature/internal/bootstrap"
	"github.com/stretchr/testify/require"
)

func TestFacadeAdmitAndLegacy_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	err := AdmitRepo(OpsBranch(), true, "/repo", false)
	require.EqualError(t, err, "refusing to bootstrap a checkout of the _armature ops branch (path /repo): run bootstrap from the main repository instead")
	require.NoError(t, AdmitRepo(OpsBranch(), false, "/repo", false))
	err = AdmitRepo("main", true, "/repo", true)
	require.EqualError(t, err, "working tree is dirty (contains uncommitted changes): please commit or stash your changes before running bootstrap")
	require.NoError(t, AdmitRepo("main", true, "/repo", false))

	custom, err := AdmitContext(false, "/x", "custom", true)
	require.NoError(t, err)
	require.Empty(t, custom)
	_, err = AdmitContext(true, "/repo/custom-ops", "custom-ops", true)
	require.Error(t, err)
	require.Contains(t, err.Error(), "pre-collapse custom ops worktree at /repo/custom-ops")
	custom, err = AdmitContext(true, "/repo/custom-ops", "custom-ops", false)
	require.NoError(t, err)
	require.Equal(t, "/repo/custom-ops", custom)
	custom, err = AdmitContext(true, "/repo/.armature", ".armature", false)
	require.NoError(t, err)
	require.Empty(t, custom)

	proceed, err := Legacy(false, false, false, 2, "", "")
	require.NoError(t, err)
	require.True(t, proceed)
	proceed, err = Legacy(true, false, false, 2, "", "")
	require.NoError(t, err)
	require.False(t, proceed)
	_, err = Legacy(false, false, false, 0, "boom", "")
	require.EqualError(t, err, "check for legacy layout: boom")
	require.True(t, TouchIndex(true))
	require.False(t, TouchIndex(false))
}

func TestFacadeCollapseAndLayout_REQ_LNGHZN_S1(t *testing.T) {
	t.Parallel()
	require.True(t, NeedDirt(true, 1))
	require.False(t, NeedDirt(true, 0))
	require.False(t, NeedDirt(true, 2))
	require.False(t, NeedDirt(false, 1))

	skip, debris, err := Collapse(false, 1, "", "", nil, nil, nil)
	require.NoError(t, err)
	require.True(t, skip)
	require.Empty(t, debris)
	_, _, err = Collapse(true, 2, "denied", "", nil, nil, nil)
	require.EqualError(t, err, "check for inner .armature/ directory: denied")
	skip, debris, err = Collapse(true, 1, "", "", []string{"notes.txt", ".armature/sources/a.cache"}, []bool{true, false}, []bool{false, false})
	require.NoError(t, err)
	require.False(t, skip)
	require.Equal(t, []string{".armature/sources/a.cache"}, debris)
	require.True(t, Stage(debris))
	require.False(t, Stage(nil))

	active, copy := Flatten(false, true)
	require.False(t, active)
	require.False(t, copy)
	active, copy = Flatten(true, true)
	require.True(t, active)
	require.True(t, copy)
	require.True(t, Rollback(false))
	require.False(t, Rollback(true))
	require.ErrorIs(t, ConfigError(os.ErrNotExist, "/wt", "/bak"), os.ErrNotExist)
	require.Equal(t, []string{"ops", "templates", "hooks", "review", "sources", "config.json"}, Roots())

	wt, issues, collapsed, add, remove, warn := Layout("/repo", "", "", false, false, false, false)
	require.Equal(t, "/repo/.armature", wt)
	require.Equal(t, "/repo/.armature", issues)
	require.True(t, collapsed)
	require.Equal(t, []string{".armature/", ".worktrees/"}, add)
	require.Equal(t, []string{"", ""}, remove)
	require.Contains(t, warn[1], ".worktrees/")

	addOne, removeOne, warnOne := DualSwap()
	require.Equal(t, ".armature/", addOne)
	require.Equal(t, ".arm/", removeOne)
	require.Contains(t, warnOne, ".git/info/exclude")
	require.Contains(t, Notice("legacy", "/bak"), "single-branch")
	require.Contains(t, Notice("dual", "/bak"), "dual-branch")
	require.Contains(t, Notice("guidance", "/bak"), "safety snapshot")
	require.Contains(t, DebrisCommit(), "pre-LNGHZN-B1")
	require.Contains(t, FlattenCommit(), "collapse")
}

func TestFacadeScaffoldAndHarness_REQ_SB_T9(t *testing.T) {
	t.Parallel()
	script := Scaffold(true, true, true, false, true, 0, true, 1)
	require.True(t, script.Fresh())
	require.Positive(t, script.Len())
	var sawLegacy bool
	for i := 0; i < script.Len(); i++ {
		kind, _, _, source, _ := script.At(i)
		if kind == "write-config" {
			require.Equal(t, "legacy", source)
			sawLegacy = true
		}
	}
	require.True(t, sawLegacy)

	invalid := Scaffold(true, true, true, false, true, 0, true, 3)
	require.Equal(t, "warn-legacy-config", mustKind(t, invalid, 1))
	missing := Scaffold(true, true, true, false, true, 0, true, 2)
	require.NotEqual(t, "warn-legacy-config", mustKind(t, missing, 1))
	unused := Scaffold(true, false, false, false, true, 0, true, 0)
	require.Equal(t, "prepare-dirs", mustKind(t, unused, 0))

	msg, ok := SkipNote(0)
	require.False(t, ok)
	require.Empty(t, msg)
	msg, ok = SkipNote(2)
	require.True(t, ok)
	require.Contains(t, msg, "2 legacy")
	_, ok = BackupNote(nil)
	require.False(t, ok)
	msg, ok = BackupNote([]string{"a"})
	require.True(t, ok)
	require.Contains(t, msg, "a")

	status, format := Status(true, true)
	require.Equal(t, "initialized", status)
	require.Contains(t, format, "collapsed layout")
	require.Equal(t, []string{"ops", "state", "state/issues", "templates", "hooks", "review"}, Dirs())
	require.True(t, InitWorker(false))
	require.False(t, InitWorker(true))

	_, err := Harness([]string{"nope"}, false, false)
	require.EqualError(t, err, "build harness setup plan: unknown platform: nope")
	_, err = Harness([]string{"codex"}, false, false)
	require.EqualError(t, err, "platform codex has no supported requested artifacts")
	plan, err := Harness([]string{"codex"}, true, true)
	require.NoError(t, err)
	require.Equal(t, bootstrap.TargetGlobal, plan.Target)

	line, ok := HumanLine(bootstrap.HarnessArtifactResult{
		Platform: "codex", Artifact: "skills", Status: bootstrap.StatusUnsupported,
	})
	require.True(t, ok)
	require.Equal(t, "  skills (codex): unsupported\n", line)
	_, ok = HumanLine(bootstrap.HarnessArtifactResult{Status: bootstrap.StatusOK})
	require.False(t, ok)
}

func mustKind(t *testing.T, script Script, i int) string {
	t.Helper()
	kind, _, _, _, _ := script.At(i)
	return kind
}
