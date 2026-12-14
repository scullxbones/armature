package worktree

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestListLinesEmptyAndSections_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	assert.Equal(t, []string{"No worktrees found or all are in order."}, ListLines(ReconcileResult{}))

	got := ListLines(ReconcileResult{
		BoundWorktrees: []string{"bound"},
		Orphans:        []string{"orphan-a", "orphan-b"},
		Ghosts:         []string{"ghost"},
		GCRemovalSet:   []string{"gc"},
		Unrecognized:   []string{"/tmp/stray"},
		GCAmbiguous:    []string{"ambig"},
	})
	assert.Equal(t, []string{
		"BOUND WORKTREES:",
		"  bound",
		"ORPHANS (no live claim):",
		"  orphan-a",
		"  orphan-b",
		"GHOSTS (recorded but missing on disk):",
		"  ghost",
		"GC-READY (merged/cancelled with worktree):",
		"  gc",
		"UNRECOGNIZED (worktree maps to no known issue):",
		"  /tmp/stray",
		"AMBIGUOUS GC CANDIDATES (nothing removed):",
		"  ambig",
	}, got)

	onlyBound := ListLines(ReconcileResult{BoundWorktrees: []string{"bound"}})
	assert.Equal(t, []string{"BOUND WORKTREES:", "  bound"}, onlyBound)
}

func TestGCAttemptsDropsMissingBindings_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	removals := []Meta{
		{Path: "/wt/missing", Binding: "missing"},
		{Path: "/wt/keep", Binding: "keep"},
		{Path: "/wt/also-missing", Binding: "other"},
	}
	got := gcAttempts(removals, map[string]bool{"keep": true})
	require.Equal(t, []Meta{{Path: "/wt/keep", Binding: "keep"}}, got)

	assert.Empty(t, gcAttempts(nil, map[string]bool{"keep": true}))
	assert.Empty(t, gcAttempts(removals, nil))
}

func TestPartitionGCClassifiesRemoval_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	removed, skipped, failed := partitionGC(
		[]string{"err-and-removed", "removed", "skipped"},
		[]bool{true, false, false},
		[]bool{true, true, false},
	)
	assert.Equal(t, []string{"removed"}, removed)
	assert.Equal(t, []string{"skipped"}, skipped)
	assert.Equal(t, []string{"err-and-removed"}, failed)

	removed, skipped, failed = partitionGC(nil, nil, nil)
	assert.NotNil(t, removed)
	assert.NotNil(t, skipped)
	assert.NotNil(t, failed)
	assert.Empty(t, removed)
	assert.Empty(t, skipped)
	assert.Empty(t, failed)
}

func TestGCExitFailuresOutrankAmbiguous_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	assert.NoError(t, gcExit(nil, nil))

	ambiguous := gcExit(nil, []string{"task-13"})
	require.Error(t, ambiguous)
	assert.EqualError(t, ambiguous, "1 ambiguous GC candidate(s) not removed; resolve manually")

	failed := gcExit([]string{"task-1"}, nil)
	require.Error(t, failed)
	assert.EqualError(t, failed, "failed to remove 1 worktree(s)")

	both := gcExit([]string{"task-1"}, []string{"task-13"})
	require.Error(t, both)
	assert.EqualError(t, both, "failed to remove 1 worktree(s)")

	two := gcExit(nil, []string{"a", "b"})
	assert.EqualError(t, two, "2 ambiguous GC candidate(s) not removed; resolve manually")
}

func TestGCReportLinesDryRunAndApply_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	stdout, stderr := gcReportLines(true, nil, []string{"ignored"}, []string{"ignored"}, nil)
	assert.Equal(t, []string{"dry-run: no worktrees to remove"}, stdout)
	assert.Empty(t, stderr)

	stdout, stderr = gcReportLines(true, []string{"task-gc"}, nil, nil, []string{"task-ambig"})
	assert.Equal(t, []string{
		"dry-run: would remove 1 worktree(s):",
		"  task-gc",
	}, stdout)
	assert.Equal(t, []string{
		"AMBIGUOUS GC CANDIDATES (nothing would be removed):",
		"  task-ambig",
	}, stderr)

	stdout, stderr = gcReportLines(true, []string{"a", "b"}, nil, nil, nil)
	assert.Equal(t, []string{
		"dry-run: would remove 2 worktree(s):",
		"  a",
		"  b",
	}, stdout)
	assert.Empty(t, stderr)

	stdout, stderr = gcReportLines(false, nil, nil, nil, nil)
	assert.Empty(t, stdout)
	assert.Empty(t, stderr)

	stdout, stderr = gcReportLines(false,
		[]string{"removed"},
		[]string{"skipped"},
		[]string{"failed-a", "failed-b"},
		[]string{"ambig"},
	)
	assert.Equal(t, []string{
		"Removed 1 worktree(s):",
		"  removed",
	}, stdout)
	assert.Equal(t, []string{
		"Skipped 1 worktree(s) (not found or binding mismatch):",
		"  skipped",
		"Failed to remove 2 worktree(s):",
		"  failed-a",
		"  failed-b",
		"AMBIGUOUS GC CANDIDATES (nothing removed):",
		"  ambig",
	}, stderr)
}

func TestDecideGCDryRunSkipsRemoval_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	called := 0
	stdout, stderr, removed, skipped, failed, ambiguous, err := DecideGC(ReconcileResult{
		GCRemovalSet: []string{"task-gc"},
		GCRemovals:   []Meta{{Binding: "task-gc", Path: "/wt"}},
		GCAmbiguous:  []string{"task-ambig"},
	}, map[string]bool{"task-gc": true}, true, func(Meta) (bool, bool) {
		called++
		return true, false
	})
	assert.Equal(t, 0, called)
	assert.Equal(t, []string{"dry-run: would remove 1 worktree(s):", "  task-gc"}, stdout)
	assert.Equal(t, []string{"AMBIGUOUS GC CANDIDATES (nothing would be removed):", "  task-ambig"}, stderr)
	assert.Equal(t, []string{"task-gc"}, removed)
	assert.Nil(t, skipped)
	assert.Nil(t, failed)
	assert.Equal(t, []string{"task-ambig"}, ambiguous)
	assert.EqualError(t, err, "1 ambiguous GC candidate(s) not removed; resolve manually")

	stdout, stderr, removed, skipped, failed, ambiguous, err = DecideGC(ReconcileResult{}, nil, true, nil)
	assert.Equal(t, []string{"dry-run: no worktrees to remove"}, stdout)
	assert.Empty(t, stderr)
	assert.Nil(t, removed)
	assert.Nil(t, skipped)
	assert.Nil(t, failed)
	assert.Nil(t, ambiguous)
	assert.NoError(t, err)
}

func TestDecideGCAppliesAndBuckets_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	stdout, stderr, removed, skipped, failed, ambiguous, err := DecideGC(ReconcileResult{
		GCRemovals: []Meta{
			{Binding: "gone", Path: "/gone"},
			{Binding: "kept", Path: "/kept"},
			{Binding: "missing", Path: "/missing"},
			{Binding: "bad", Path: "/bad"},
		},
		GCAmbiguous: []string{"ambig"},
	}, map[string]bool{"gone": true, "kept": true, "bad": true}, false, func(m Meta) (bool, bool) {
		switch m.Binding {
		case "gone":
			return true, false
		case "kept":
			return false, false
		default:
			return false, true
		}
	})
	assert.Equal(t, []string{"gone"}, removed)
	assert.Equal(t, []string{"kept"}, skipped)
	assert.Equal(t, []string{"bad"}, failed)
	assert.Equal(t, []string{"ambig"}, ambiguous)
	assert.EqualError(t, err, "failed to remove 1 worktree(s)")
	assert.Equal(t, []string{"Removed 1 worktree(s):", "  gone"}, stdout)
	assert.Equal(t, []string{
		"Skipped 1 worktree(s) (not found or binding mismatch):",
		"  kept",
		"Failed to remove 1 worktree(s):",
		"  bad",
		"AMBIGUOUS GC CANDIDATES (nothing removed):",
		"  ambig",
	}, stderr)
}
