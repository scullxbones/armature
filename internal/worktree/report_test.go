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
	got := GCAttempts(removals, map[string]bool{"keep": true})
	require.Equal(t, []Meta{{Path: "/wt/keep", Binding: "keep"}}, got)

	assert.Empty(t, GCAttempts(nil, map[string]bool{"keep": true}))
	assert.Empty(t, GCAttempts(removals, nil))
}

func TestPartitionGCClassifiesRemoval_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	removed, skipped, failed := PartitionGC(
		[]string{"err-and-removed", "removed", "skipped"},
		[]bool{true, false, false},
		[]bool{true, true, false},
	)
	assert.Equal(t, []string{"removed"}, removed)
	assert.Equal(t, []string{"skipped"}, skipped)
	assert.Equal(t, []string{"err-and-removed"}, failed)

	removed, skipped, failed = PartitionGC(nil, nil, nil)
	assert.NotNil(t, removed)
	assert.NotNil(t, skipped)
	assert.NotNil(t, failed)
	assert.Empty(t, removed)
	assert.Empty(t, skipped)
	assert.Empty(t, failed)
}

func TestGCExitFailuresOutrankAmbiguous_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	assert.NoError(t, GCExit(nil, nil))

	ambiguous := GCExit(nil, []string{"task-13"})
	require.Error(t, ambiguous)
	assert.EqualError(t, ambiguous, "1 ambiguous GC candidate(s) not removed; resolve manually")

	failed := GCExit([]string{"task-1"}, nil)
	require.Error(t, failed)
	assert.EqualError(t, failed, "failed to remove 1 worktree(s)")

	both := GCExit([]string{"task-1"}, []string{"task-13"})
	require.Error(t, both)
	assert.EqualError(t, both, "failed to remove 1 worktree(s)")

	two := GCExit(nil, []string{"a", "b"})
	assert.EqualError(t, two, "2 ambiguous GC candidate(s) not removed; resolve manually")
}

func TestGCReportLinesDryRunAndApply_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	stdout, stderr := GCReportLines(true, nil, []string{"ignored"}, []string{"ignored"}, nil)
	assert.Equal(t, []string{"dry-run: no worktrees to remove"}, stdout)
	assert.Empty(t, stderr)

	stdout, stderr = GCReportLines(true, []string{"task-gc"}, nil, nil, []string{"task-ambig"})
	assert.Equal(t, []string{
		"dry-run: would remove 1 worktree(s):",
		"  task-gc",
	}, stdout)
	assert.Equal(t, []string{
		"AMBIGUOUS GC CANDIDATES (nothing would be removed):",
		"  task-ambig",
	}, stderr)

	stdout, stderr = GCReportLines(true, []string{"a", "b"}, nil, nil, nil)
	assert.Equal(t, []string{
		"dry-run: would remove 2 worktree(s):",
		"  a",
		"  b",
	}, stdout)
	assert.Empty(t, stderr)

	stdout, stderr = GCReportLines(false, nil, nil, nil, nil)
	assert.Empty(t, stdout)
	assert.Empty(t, stderr)

	stdout, stderr = GCReportLines(false,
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
