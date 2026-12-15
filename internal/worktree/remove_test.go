package worktree

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

type removalRig struct {
	items        []Meta
	same         func(a, b string) bool
	dir          string
	dirErr       error
	bound        string
	boundErr     error
	pass         bool
	passErr      error
	branch       string
	recorded     bool
	branchErr    error
	pattern      string
	hasExclusion bool
	exclusionErr error
	lockErr      error
	removeErr    error
	unsetErr     error
	unsetBranch  string
	cleanupErr   error
	cleanupPath  string
	cleanupPat   string
	fallback     string
	trace        []string
}

func (r *removalRig) note(step string) { r.trace = append(r.trace, step) }

func (r *removalRig) run(selected string) (bool, string, error) {
	same := r.same
	if same == nil {
		same = func(a, b string) bool { return a == b }
	}
	fallback := r.fallback
	if fallback == "" {
		fallback = "task/T"
	}
	return RemoveAtPath(
		"T", fallback, selected,
		func() ([]Meta, error) {
			r.note("list")
			if len(r.items) == 1 && r.items[0].Path == "list-error" {
				return nil, errors.New("inventory down")
			}
			return r.items, nil
		},
		func(a, b string) bool {
			r.note("same")
			return same(a, b)
		},
		func(path string) (string, error) {
			r.note("git-dir:" + path)
			return r.dir, r.dirErr
		},
		func(dir string) (string, error) {
			r.note("binding:" + dir)
			return r.bound, r.boundErr
		},
		func(dir string) (bool, error) {
			r.note("pass:" + dir)
			return r.pass, r.passErr
		},
		func(path string) (string, bool, error) {
			r.note("branch:" + path)
			return r.branch, r.recorded, r.branchErr
		},
		func(path string) (string, bool, error) {
			r.note("exclusion:" + path)
			return r.pattern, r.hasExclusion, r.exclusionErr
		},
		func() (func(), error) {
			r.note("lock")
			if r.lockErr != nil {
				return nil, r.lockErr
			}
			return func() { r.note("release") }, nil
		},
		func(path string) error {
			r.note("remove:" + path)
			return r.removeErr
		},
		func(branch string) error {
			r.note("unset:" + branch)
			r.unsetBranch = branch
			return r.unsetErr
		},
		func(path, pattern string) error {
			r.note("cleanup:" + path + ":" + pattern)
			r.cleanupPath = path
			r.cleanupPat = pattern
			return r.cleanupErr
		},
	)
}

func TestRemoveAtPathRemovesBoundWorktree_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	rig := &removalRig{
		items: []Meta{
			{Path: "other", Binding: "T"},
			{Path: "inv-path", Binding: "T"},
			{Path: "also", Binding: "T"},
		},
		dir:          "gitdir",
		bound:        "T",
		pass:         true,
		branch:       "recorded-branch",
		recorded:     true,
		pattern:      "/.worktrees/T/",
		hasExclusion: true,
		// inv-path and also both match the query. The first match is removed.
		same: func(a, b string) bool {
			return (a == "inv-path" || a == "also") && b == "query"
		},
	}
	removed, warning, err := rig.run("query")
	require.NoError(t, err)
	require.True(t, removed)
	require.Equal(t, "Warning: T has pass-through entries in armature-hook.log\n", warning)
	require.Equal(t, []string{
		"list", "same", "same", "git-dir:inv-path", "binding:gitdir", "pass:gitdir",
		"branch:inv-path", "exclusion:inv-path", "lock", "remove:inv-path",
		"unset:recorded-branch", "cleanup:inv-path:/.worktrees/T/", "release",
	}, rig.trace)
	require.Equal(t, "inv-path", rig.cleanupPath)
	require.Equal(t, "/.worktrees/T/", rig.cleanupPat)
}

func TestRemoveAtPathSkipsAndWarns_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	t.Run("missing from inventory", func(t *testing.T) {
		t.Parallel()
		rig := &removalRig{items: []Meta{{Path: "elsewhere", Binding: "T"}}}
		removed, warning, err := rig.run("gone")
		require.NoError(t, err)
		require.False(t, removed)
		require.Empty(t, warning)
		require.Equal(t, []string{"list", "same"}, rig.trace)
	})

	t.Run("inventory binding changed", func(t *testing.T) {
		t.Parallel()
		rig := &removalRig{items: []Meta{{Path: "inv-path", Binding: "other"}}}
		removed, warning, err := rig.run("inv-path")
		require.NoError(t, err)
		require.False(t, removed)
		require.Equal(t, "Warning: worktree at inv-path is now bound to other, not T; skipping removal\n", warning)
		require.NotContains(t, rig.trace, "git-dir:inv-path")
	})

	t.Run("binding file changed", func(t *testing.T) {
		t.Parallel()
		rig := &removalRig{
			items: []Meta{{Path: "inv-path", Binding: "T"}},
			dir:   "gitdir",
			bound: "other",
		}
		removed, warning, err := rig.run("inv-path")
		require.NoError(t, err)
		require.False(t, removed)
		require.Equal(t, "Warning: worktree at inv-path is bound to other, not T; skipping removal\n", warning)
		require.NotContains(t, rig.trace, "pass:gitdir")
	})

	t.Run("no pass-through", func(t *testing.T) {
		t.Parallel()
		rig := &removalRig{
			items:    []Meta{{Path: "inv-path", Binding: "T"}},
			dir:      "gitdir",
			bound:    "T",
			recorded: true,
			branch:   "recorded-branch",
		}
		removed, warning, err := rig.run("inv-path")
		require.NoError(t, err)
		require.True(t, removed)
		require.Empty(t, warning)
		require.Equal(t, "recorded-branch", rig.unsetBranch)
		require.NotContains(t, rig.trace, "lock")
		require.NotContains(t, rig.trace, "cleanup:inv-path:")
	})
}

func TestRemoveAtPathUsesFallbackBranch_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	rig := &removalRig{
		items:    []Meta{{Path: "inv-path", Binding: "T"}},
		dir:      "gitdir",
		bound:    "T",
		fallback: "fix/T",
	}
	removed, warning, err := rig.run("inv-path")
	require.NoError(t, err)
	require.True(t, removed)
	require.Empty(t, warning)
	require.Equal(t, "fix/T", rig.unsetBranch)
	require.Equal(t, "unset:fix/T", rig.trace[len(rig.trace)-1])
}

func TestRemoveAtPathErrors_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	base := func() *removalRig {
		return &removalRig{
			items: []Meta{{Path: "inv-path", Binding: "T"}},
			dir:   "gitdir",
			bound: "T",
		}
	}

	t.Run("inventory", func(t *testing.T) {
		t.Parallel()
		rig := &removalRig{items: []Meta{{Path: "list-error"}}}
		removed, warning, err := rig.run("inv-path")
		require.False(t, removed)
		require.Empty(t, warning)
		require.EqualError(t, err, "revalidate worktree inventory: inventory down")
		require.Equal(t, []string{"list"}, rig.trace)
	})

	t.Run("git dir", func(t *testing.T) {
		t.Parallel()
		rig := base()
		rig.dirErr = errors.New("missing")
		removed, _, err := rig.run("inv-path")
		require.False(t, removed)
		require.EqualError(t, err, "resolve selected worktree inv-path: missing")
		require.NotContains(t, rig.trace, "binding:")
	})

	t.Run("binding read", func(t *testing.T) {
		t.Parallel()
		rig := base()
		rig.boundErr = errors.New("unreadable")
		removed, _, err := rig.run("inv-path")
		require.False(t, removed)
		require.EqualError(t, err, "revalidate issue binding for inv-path: unreadable")
	})

	t.Run("hook log", func(t *testing.T) {
		t.Parallel()
		rig := base()
		rig.passErr = errors.New("stat")
		removed, warning, err := rig.run("inv-path")
		require.False(t, removed)
		require.Empty(t, warning)
		require.EqualError(t, err, "read hook log for T: stat")
		require.NotContains(t, rig.trace, "branch:inv-path")
	})

	t.Run("recorded branch", func(t *testing.T) {
		t.Parallel()
		rig := base()
		rig.pass = true
		rig.branchErr = errors.New("empty file")
		removed, warning, err := rig.run("inv-path")
		require.False(t, removed)
		require.Equal(t, "Warning: T has pass-through entries in armature-hook.log\n", warning)
		require.EqualError(t, err, "read recorded claimed branch for T: empty file")
		require.NotContains(t, rig.trace, "exclusion:inv-path")
	})

	t.Run("exclusion", func(t *testing.T) {
		t.Parallel()
		rig := base()
		rig.recorded = true
		rig.branch = "recorded-branch"
		rig.exclusionErr = errors.New("marker")
		removed, _, err := rig.run("inv-path")
		require.False(t, removed)
		require.EqualError(t, err, "read claim exclusion for T: marker")
		require.NotContains(t, rig.trace, "lock")
	})

	t.Run("lock", func(t *testing.T) {
		t.Parallel()
		rig := base()
		rig.recorded = true
		rig.hasExclusion = true
		rig.pattern = "/x/"
		rig.lockErr = errors.New("busy")
		removed, _, err := rig.run("inv-path")
		require.False(t, removed)
		require.EqualError(t, err, "acquire claim exclusion lock for T: busy")
		require.NotContains(t, rig.trace, "remove:inv-path")
		require.NotContains(t, rig.trace, "release")
	})

	t.Run("remove", func(t *testing.T) {
		t.Parallel()
		rig := base()
		rig.recorded = true
		rig.hasExclusion = true
		rig.removeErr = errors.New("git")
		removed, _, err := rig.run("inv-path")
		require.False(t, removed)
		require.EqualError(t, err, "remove worktree for T: git")
		require.NotContains(t, rig.trace, "unset:")
		require.Contains(t, rig.trace, "release")
	})

	t.Run("unset is ignored", func(t *testing.T) {
		t.Parallel()
		rig := base()
		rig.recorded = true
		rig.branch = "recorded-branch"
		rig.unsetErr = errors.New("config")
		removed, warning, err := rig.run("inv-path")
		require.NoError(t, err)
		require.True(t, removed)
		require.Empty(t, warning)
		require.Equal(t, "recorded-branch", rig.unsetBranch)
	})

	t.Run("cleanup after removal", func(t *testing.T) {
		t.Parallel()
		rig := base()
		rig.recorded = true
		rig.hasExclusion = true
		rig.pattern = "/x/"
		rig.cleanupErr = errors.New("worktree at inv-path still exists; retaining exclusion")
		removed, _, err := rig.run("inv-path")
		require.True(t, removed)
		require.EqualError(t, err, "worktree at inv-path still exists; retaining exclusion")
		require.Equal(t, []string{"cleanup:inv-path:/x/", "release"}, rig.trace[len(rig.trace)-2:])
	})
}
