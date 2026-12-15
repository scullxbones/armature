package bootstrap

import (
	"errors"
	"fmt"
	"strings"
)

// opsIndex is the ops-worktree git index. The shell passes its git client.
// UntrackLocalOnly does not import a git implementation.
type opsIndex interface {
	IsTracked(path string) bool
	StagedPaths() ([]string, error)
	RemoveFromIndex(path string) error
	CommitIndexNoVerify(message string) error
	RestoreIndexFromHEAD(paths []string) error
}

const untrackCommitMessage = "chore: untrack local-only ops scaffolding"

type untrackChoice struct {
	refuse  string
	noop    bool
	tracked bool
	pending []string
}

// UntrackLocalOnly drops tracked gates, review, and hook-template sidecars
// from the ops index and commits that index-only change. prefix is empty in
// a collapsed worktree and ".armature/" otherwise. A staged path outside
// those sidecars refuses the commit. The shell's git client performs every
// index read and write.
func UntrackLocalOnly(idx opsIndex, prefix string) error {
	tracked := anySidecarTracked(idx, prefix)
	staged, err := idx.StagedPaths()
	if err != nil {
		return fmt.Errorf("inspect ops index before untracking sidecars: %w", err)
	}
	choice := decideUntrack(prefix, tracked, staged)
	if choice.refuse != "" {
		return errors.New(choice.refuse)
	}
	if choice.noop {
		return nil
	}
	removed, err := applyUntrack(idx, prefix, choice)
	if err != nil {
		return err
	}
	if len(removed) == 0 {
		return nil
	}
	if err := idx.CommitIndexNoVerify(untrackCommitMessage); err != nil {
		return restoreIndex(idx, removed, fmt.Errorf("commit local-only untracking: %w", err))
	}
	return nil
}

func anySidecarTracked(idx opsIndex, prefix string) bool {
	sidecars := localOnlySidecars(prefix)
	return idx.IsTracked(sidecars[0]) || idx.IsTracked(sidecars[1]) || idx.IsTracked(sidecars[2])
}

func localOnlySidecars(prefix string) []string {
	return []string{prefix + "gates", prefix + "review", prefix + "hooks/*.sh.template"}
}

func decideUntrack(prefix string, tracked bool, staged []string) untrackChoice {
	pending, unrelated := partitionLocalOnly(staged, prefix)
	if len(unrelated) > 0 && (tracked || len(pending) > 0) {
		return untrackChoice{refuse: fmt.Sprintf(
			"refusing to untrack local-only ops paths: unrelated staged changes in the ops worktree would be swept into the cleanup commit: %s",
			strings.Join(unrelated, ", "),
		)}
	}
	if !tracked && len(pending) == 0 {
		return untrackChoice{noop: true}
	}
	return untrackChoice{tracked: tracked, pending: pending}
}

func partitionLocalOnly(staged []string, prefix string) (pending, unrelated []string) {
	for _, path := range staged {
		if localOnlyPath(path, prefix) {
			pending = append(pending, path)
			continue
		}
		unrelated = append(unrelated, path)
	}
	return pending, unrelated
}

func localOnlyPath(path, prefix string) bool {
	switch {
	case path == prefix+"gates" || strings.HasPrefix(path, prefix+"gates/"):
		return true
	case path == prefix+"review" || strings.HasPrefix(path, prefix+"review/"):
		return true
	case strings.HasPrefix(path, prefix+"hooks/") && strings.HasSuffix(path, ".sh.template"):
		return true
	default:
		return false
	}
}

func applyUntrack(idx opsIndex, prefix string, choice untrackChoice) ([]string, error) {
	removed := append([]string(nil), choice.pending...)
	if !choice.tracked {
		return removed, nil
	}
	for _, sidecar := range localOnlySidecars(prefix) {
		if !idx.IsTracked(sidecar) {
			continue
		}
		if err := idx.RemoveFromIndex(sidecar); err != nil {
			return nil, restoreIndex(idx, removed, fmt.Errorf("untrack sidecar %s: %w", sidecar, err))
		}
	}
	stagedAfter, err := idx.StagedPaths()
	if err != nil {
		return nil, restoreIndex(idx, removed, fmt.Errorf("inspect ops index after untracking sidecars: %w", err))
	}
	return stagedAfter, nil
}

func restoreIndex(idx opsIndex, paths []string, primary error) error {
	if restoreErr := idx.RestoreIndexFromHEAD(paths); restoreErr != nil {
		return fmt.Errorf("%w (also restore staged removals: %v)", primary, restoreErr)
	}
	return primary
}
