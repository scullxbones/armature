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
	run, err := PrepareHarness([]string{"codex"}, true, true)
	require.NoError(t, err)
	require.NotNil(t, run)
	plan, err := prepareHarness([]string{"codex"}, true, true)
	require.NoError(t, err)
	require.Equal(t, targetGlobal, plan.Target)
	plan, err = prepareHarness(nil, false, false)
	require.NoError(t, err)
	require.NotEmpty(t, plan.Rows)

	var opened []string
	results, err := run("/repo", true, "/home", nil,
		func(string) error { return nil },
		func(string) error { return nil },
		func(string, string) error { return nil },
		func() (string, error) { return "armature", nil },
		func(string) error { return nil },
		func(platform string) (func(string) (bool, error), func(string) error, error) {
			opened = append(opened, platform)
			return func(string) (bool, error) { return true, nil }, func(string) error { return nil }, nil
		},
		func(string, ...any) {},
	)
	require.NoError(t, err)
	require.Equal(t, []string{"codex"}, opened)
	require.NotEmpty(t, results)
}

func TestGuardAndContext_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	clean := func() (bool, error) { return false, nil }
	noContext := func() (bool, string, string, bool) { return false, "", "", false }
	_, err := Guard(opsBranchName, true, "/repo", func() (bool, error) {
		t.Fatal("dirty check")
		return false, nil
	}, func() (bool, string, string, bool) {
		t.Fatal("context")
		return false, "", "", false
	})
	require.EqualError(t, err, "refusing to bootstrap a checkout of the _armature ops branch (path /repo): run bootstrap from the main repository instead")
	custom, err := Guard(opsBranchName, false, "/repo", clean, noContext)
	require.NoError(t, err)
	require.Empty(t, custom)
	_, err = Guard("main", true, "/repo", func() (bool, error) { return true, nil }, func() (bool, string, string, bool) {
		t.Fatal("context")
		return false, "", "", false
	})
	require.EqualError(t, err, "working tree is dirty (contains uncommitted changes): please commit or stash your changes before running bootstrap")
	custom, err = Guard("main", true, "/repo", clean, noContext)
	require.NoError(t, err)
	require.Empty(t, custom)
	_, err = Guard("main", true, "/repo", func() (bool, error) { return false, os.ErrPermission }, noContext)
	require.ErrorIs(t, err, os.ErrPermission)

	custom, err = Guard("main", true, "/repo", clean, func() (bool, string, string, bool) {
		return false, "/x", "custom", true
	})
	require.NoError(t, err)
	require.Empty(t, custom)
	_, err = Guard("main", true, "/repo", clean, func() (bool, string, string, bool) {
		return true, "/repo/custom-ops", "custom-ops", true
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "pre-collapse custom ops worktree")
	custom, err = Guard("main", true, "/repo", clean, func() (bool, string, string, bool) {
		return true, "/repo/custom-ops", "custom-ops", false
	})
	require.NoError(t, err)
	require.Equal(t, "/repo/custom-ops", custom)
	custom, err = Guard("main", true, "/repo", clean, func() (bool, string, string, bool) {
		return true, "/repo/.armature", ".armature", false
	})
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
	reads := 0
	skip, _, _, _, _, _, _, _, err := Collapse(true, 1, "", func() ([]string, []bool, []bool, error) {
		reads++
		return nil, nil, nil, nil
	})
	require.NoError(t, err)
	require.False(t, skip)
	require.Equal(t, 1, reads)
	skip, _, _, _, _, _, _, _, err = Collapse(true, 0, "", func() ([]string, []bool, []bool, error) {
		reads++
		return nil, nil, nil, os.ErrInvalid
	})
	require.NoError(t, err)
	require.True(t, skip)
	require.Equal(t, 1, reads)
	skip, _, _, _, _, _, _, _, err = Collapse(false, 1, "", func() ([]string, []bool, []bool, error) {
		reads++
		return nil, nil, nil, os.ErrInvalid
	})
	require.NoError(t, err)
	require.True(t, skip)
	require.Equal(t, 1, reads)

	_, _, _, _, _, _, _, _, err = Collapse(true, 2, "denied", func() ([]string, []bool, []bool, error) {
		t.Fatal("dirty read")
		return nil, nil, nil, nil
	})
	require.EqualError(t, err, "check for inner .armature/ directory: denied")
	_, _, _, _, _, _, _, _, err = Collapse(true, 1, "", func() ([]string, []bool, []bool, error) {
		return nil, nil, nil, os.ErrPermission
	})
	require.EqualError(t, err, "check _armature worktree for uncommitted changes: permission denied")
	skip, debris, commit, dual, guide, add, remove, warn, err := Collapse(
		true, 1, "",
		func() ([]string, []bool, []bool, error) {
			return []string{"notes.txt", ".armature/sources/a.cache"}, []bool{true, false}, []bool{false, false}, nil
		},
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

type scaffoldSeen struct {
	kinds   []string
	sources []string
	copy    string
	note    string
	paths   []string
	status  string
	format  string
}

func (s *scaffoldSeen) run(collapsedNow, migrated, backup, opsOK bool, entries int, configMissing bool, load int) error {
	return Scaffold(true, migrated, backup, false, opsOK, entries, configMissing, load,
		func() bool { return collapsedNow },
		func(stage []string) error {
			s.kinds = append(s.kinds, "prepare-dirs")
			s.paths = append([]string(nil), stage...)
			return nil
		},
		func() { s.kinds = append(s.kinds, "warn-legacy-config") },
		func(msg string) {
			s.kinds = append(s.kinds, "note-backups")
			s.note = msg
		},
		func(status, format string) {
			s.kinds = append(s.kinds, "print-status")
			s.status = status
			s.format = format
		},
		func(msg string) error {
			s.kinds = append(s.kinds, "copy-legacy")
			s.copy = msg
			return nil
		},
		func(source string) error {
			s.kinds = append(s.kinds, "write-config")
			s.sources = append(s.sources, source)
			return nil
		},
		func(string, string, string, []string) error { return nil },
		func() error { return nil },
		func() error { return nil },
		func() error { return nil },
		func() error { return nil },
		func() error { return nil },
		func() error { return nil },
		func() error { return nil },
		func() error { return nil },
	)
}

func TestLayoutAndScaffoldFacade_REQ_SB_T9(t *testing.T) {
	t.Parallel()
	wt, issues, collapsed, exclude := Layout("/repo", "", "", false, false, false, false)
	require.Equal(t, "/repo/.armature", wt)
	require.Equal(t, issues, wt)
	require.True(t, collapsed)
	var adds []string
	var warns []string
	exclude(func(add, _, warn string) {
		adds = append(adds, add)
		warns = append(warns, warn)
	})
	require.Equal(t, 2, len(adds))
	require.Equal(t, ".armature/", adds[0])
	require.NotEmpty(t, warns)

	wt, _, collapsed, _ = Layout("/repo", "/repo/custom-ops", "custom-ops", false, false, false, false)
	require.Equal(t, "/repo/custom-ops", wt)
	require.True(t, collapsed)

	seen := &scaffoldSeen{}
	require.NoError(t, seen.run(true, true, true, true, 0, true, 1))
	require.NotEmpty(t, seen.kinds)
	require.Equal(t, "initialized", seen.status)
	require.Contains(t, seen.format, "collapsed layout")
	dual := &scaffoldSeen{}
	require.NoError(t, dual.run(false, true, true, true, 0, true, 1))
	require.Equal(t, "initialized", dual.status)
	require.Contains(t, dual.format, "dual-branch")
	require.Contains(t, seen.sources, "legacy")
	require.Contains(t, seen.copy, "%d")
	require.Contains(t, seen.note, "%s")
	require.Contains(t, seen.paths, "ops")

	invalid := &scaffoldSeen{}
	require.NoError(t, invalid.run(true, true, true, true, 0, true, 3))
	require.Equal(t, "warn-legacy-config", invalid.kinds[1])
	missing := &scaffoldSeen{}
	require.NoError(t, missing.run(true, true, true, true, 0, true, 2))
	require.Equal(t, "copy-legacy", missing.kinds[1])
	unused := &scaffoldSeen{}
	require.NoError(t, unused.run(true, false, false, false, 4, true, 0))
	require.Equal(t, "initialized", unused.status)
	kept := &scaffoldSeen{}
	require.NoError(t, kept.run(true, false, false, true, 2, false, 0))
	require.Equal(t, "already_initialized", kept.status)

	line, ok := HumanLine(HarnessArtifactResult{platform: "codex", artifact: "skills", status: statusUnsupported})
	require.True(t, ok)
	require.Contains(t, line, "unsupported")
	_, ok = HumanLine(HarnessArtifactResult{status: statusOK})
	require.False(t, ok)
	line, ok = HumanLine(HarnessArtifactResult{platform: "claude", artifact: "skills", status: statusSkipped, note: "kept"})
	require.True(t, ok)
	require.Contains(t, line, "kept")
}
