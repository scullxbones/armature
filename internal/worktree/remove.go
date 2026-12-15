package worktree

import "fmt"

// RemoveAtPath revalidates the worktree at selectedPath and removes it when
// that worktree is still bound to issueID. fallbackBranch is the branch name
// to use when no claimed branch is recorded.
//
// The function arguments are the effects, and RemoveAtPath calls them in
// order. It does not call git, the filesystem, exec, the clock, or the
// network. removed is true once remove has deleted the worktree, including
// when exclusion cleanup then fails. warning is the stderr line, with its
// trailing newline, or empty.
func RemoveAtPath(
	issueID, fallbackBranch, selectedPath string,
	list func() ([]Meta, error),
	same func(a, b string) bool,
	gitDir func(path string) (string, error),
	binding func(dir string) (string, error),
	passThrough func(dir string) (bool, error),
	recordedBranch func(path string) (branch string, recorded bool, err error),
	exclusion func(path string) (pattern string, present bool, err error),
	lock func() (release func(), err error),
	remove func(path string) error,
	unset func(branch string) error,
	cleanup func(path, pattern string) error,
) (bool, string, error) {
	bound, warning, ok, err := confirmBound(issueID, selectedPath, list, same, gitDir, binding)
	if err != nil {
		return false, warning, err
	}
	if !ok {
		return false, warning, nil
	}
	warning, err = passThroughWarning(bound.gitDir, issueID, passThrough)
	if err != nil {
		return false, "", err
	}
	removed, err := deleteBound(
		issueID, fallbackBranch, bound.meta.Path,
		recordedBranch, exclusion, lock, remove, unset, cleanup,
	)
	return removed, warning, err
}

type boundWorktree struct {
	meta   Meta
	gitDir string
}

func confirmBound(
	issueID, selectedPath string,
	list func() ([]Meta, error),
	same func(a, b string) bool,
	gitDir func(path string) (string, error),
	binding func(dir string) (string, error),
) (boundWorktree, string, bool, error) {
	items, err := list()
	if err != nil {
		return boundWorktree{}, "", false, fmt.Errorf("revalidate worktree inventory: %w", err)
	}
	selected, found := matchedMeta(items, selectedPath, same)
	if !found {
		return boundWorktree{}, "", false, nil
	}
	if selected.Binding != issueID {
		return boundWorktree{}, nowBoundWarning(selected.Path, selected.Binding, issueID), false, nil
	}
	dir, err := gitDir(selected.Path)
	if err != nil {
		return boundWorktree{}, "", false, fmt.Errorf("resolve selected worktree %s: %w", selected.Path, err)
	}
	boundTo, err := binding(dir)
	if err != nil {
		return boundWorktree{}, "", false, fmt.Errorf("revalidate issue binding for %s: %w", selected.Path, err)
	}
	if boundTo != issueID {
		return boundWorktree{}, boundWarning(selected.Path, boundTo, issueID), false, nil
	}
	return boundWorktree{meta: selected, gitDir: dir}, "", true, nil
}

func matchedMeta(items []Meta, selectedPath string, same func(a, b string) bool) (Meta, bool) {
	for _, item := range items {
		if same(item.Path, selectedPath) {
			return item, true
		}
	}
	return Meta{}, false
}

func nowBoundWarning(path, binding, issueID string) string {
	return fmt.Sprintf("Warning: worktree at %s is now bound to %s, not %s; skipping removal\n", path, binding, issueID)
}

func boundWarning(path, binding, issueID string) string {
	return fmt.Sprintf("Warning: worktree at %s is bound to %s, not %s; skipping removal\n", path, binding, issueID)
}

func passThroughWarning(dir, issueID string, passThrough func(string) (bool, error)) (string, error) {
	has, err := passThrough(dir)
	if err != nil {
		return "", fmt.Errorf("read hook log for %s: %w", issueID, err)
	}
	if !has {
		return "", nil
	}
	return fmt.Sprintf("Warning: %s has pass-through entries in armature-hook.log\n", issueID), nil
}

func deleteBound(
	issueID, fallbackBranch, path string,
	recordedBranch func(string) (string, bool, error),
	exclusion func(string) (string, bool, error),
	lock func() (func(), error),
	remove func(string) error,
	unset func(string) error,
	cleanup func(string, string) error,
) (bool, error) {
	branch, recorded, err := recordedBranch(path)
	if err != nil {
		return false, fmt.Errorf("read recorded claimed branch for %s: %w", issueID, err)
	}
	if !recorded {
		branch = fallbackBranch
	}
	pattern, has, err := exclusion(path)
	if err != nil {
		return false, fmt.Errorf("read claim exclusion for %s: %w", issueID, err)
	}
	if has {
		release, lockErr := lock()
		if lockErr != nil {
			return false, fmt.Errorf("acquire claim exclusion lock for %s: %w", issueID, lockErr)
		}
		defer release()
	}
	if err = remove(path); err != nil {
		return false, fmt.Errorf("remove worktree for %s: %w", issueID, err)
	}
	_ = unset(branch) //nolint:errcheck // parent config is best-effort after the worktree is gone
	if has {
		if err = cleanup(path, pattern); err != nil {
			return true, err
		}
	}
	return true, nil
}
