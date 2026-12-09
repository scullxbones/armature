package claim

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseSourceTriple(t *testing.T) {
	t.Parallel()
	path, branch, tip, err := ParseSourceTriple(nil)
	require.NoError(t, err)
	assert.Equal(t, "", path+branch+tip)

	_, _, _, err = ParseSourceTriple([]string{"only"})
	require.EqualError(t, err, "validated claim source requires path, branch, and tip")
	_, _, _, err = ParseSourceTriple([]string{"a", "b", "c", "d"})
	require.EqualError(t, err, "validated claim source requires path, branch, and tip")

	_, _, _, err = ParseSourceTriple([]string{"", "b", "c"})
	require.EqualError(t, err, "validated claim source is incomplete")
	_, _, _, err = ParseSourceTriple([]string{"a", "", "c"})
	require.EqualError(t, err, "validated claim source is incomplete")
	_, _, _, err = ParseSourceTriple([]string{"a", "b", ""})
	require.EqualError(t, err, "validated claim source is incomplete")

	path, branch, tip, err = ParseSourceTriple([]string{"/wt", "main", "abc"})
	require.NoError(t, err)
	assert.Equal(t, "/wt", path)
	assert.Equal(t, "main", branch)
	assert.Equal(t, "abc", tip)
}

func TestSourceRevalidation(t *testing.T) {
	t.Parallel()
	require.NoError(t, RejectSourceWorktree(true, "/wt"))
	errHas(t, RejectSourceWorktree(false, "/wt"), "no longer an existing worktree")
	require.NoError(t, RejectSourceBranch("main", "main"))
	require.EqualError(t, RejectSourceBranch("main", "other"), "claim source branch changed from main to other")
	require.NoError(t, RejectSourceTip("aaa", "aaa", false))
	require.NoError(t, RejectSourceTip("aaa", "bbb", true))
	require.EqualError(t, RejectSourceTip("aaa", "bbb", false), "claim source tip changed from aaa to bbb")
}

func TestDiffTouchesOnlyArmature(t *testing.T) {
	t.Parallel()
	assert.False(t, DiffTouchesOnlyArmature(false, nil))
	assert.False(t, DiffTouchesOnlyArmature(false, []string{".armature/ops/a"}))
	assert.True(t, DiffTouchesOnlyArmature(true, nil))
	assert.True(t, DiffTouchesOnlyArmature(true, []string{"", ".armature/ops/a.log"}))
	assert.False(t, DiffTouchesOnlyArmature(true, []string{".armature/ops/a", "src/main.go"}))
	assert.False(t, DiffTouchesOnlyArmature(true, []string{"src/main.go"}))
	assert.True(t, DiffTouchesOnlyArmature(true, []string{".armature/state/index.json"}))
}

func TestDetachRef(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "abc", DetachRef(true, "abc"))
	assert.Equal(t, "HEAD", DetachRef(true, ""))
	assert.Equal(t, "HEAD", DetachRef(false, "abc"))
	assert.Equal(t, "HEAD", DetachRef(false, ""))
}

func TestRejectForeignBranchCheckout_REQ_LNGHZN_S5_T4(t *testing.T) {
	t.Parallel()
	bindings := []string{"task-01", "task-02"}
	branches := []string{"refs/heads/task/task-01", "refs/heads/other"}
	paths := []string{"/a", "/b"}
	require.NoError(t, RejectForeignBranchCheckout("task-01", "task/task-01", bindings, branches, paths))
	require.NoError(t, RejectForeignBranchCheckout("task-09", "task/task-09", bindings, branches, paths))
	err := RejectForeignBranchCheckout("task-09", "task/task-01", bindings, branches, paths)
	require.EqualError(t, err, "branch task/task-01 is already checked out at /a; bind that worktree to task-09 before claiming")
	require.NoError(t, RejectForeignBranchCheckout("task-01", "task/task-01", nil, nil, nil))
}

func TestPlanPartialCleanup_REQ_LNGHZN_S5_T9(t *testing.T) {
	t.Parallel()
	assert.Equal(t, PartialLeaveSuperseded, PlanPartialCleanup(false, "/old", false))
	assert.Equal(t, PartialLeaveSuperseded, PlanPartialCleanup(false, "/old", true))
	assert.Equal(t, PartialLeaveSuperseded, PlanPartialCleanup(false, "", true))
	assert.Equal(t, PartialRestoreAdopted, PlanPartialCleanup(true, "/old", false))
	assert.Equal(t, PartialRestoreAdopted, PlanPartialCleanup(true, "/old", true))
	assert.Equal(t, PartialKeepExisting, PlanPartialCleanup(true, "", true))
	assert.Equal(t, PartialRemove, PlanPartialCleanup(true, "", false))
}

func TestPlanAdoptPlacement(t *testing.T) {
	t.Parallel()
	assert.Equal(t, AdoptDestOccupied, PlanAdoptPlacement(true, false))
	assert.Equal(t, AdoptDestOccupied, PlanAdoptPlacement(true, true))
	assert.Equal(t, AdoptStatFailed, PlanAdoptPlacement(false, false))
	assert.Equal(t, AdoptMove, PlanAdoptPlacement(false, true))
}

func TestBranchMetadataAndCheckout(t *testing.T) {
	t.Parallel()
	assert.Equal(t, MetadataClaimedBranch, BranchMetadataMode(true, false))
	assert.Equal(t, MetadataClaimedBranch, BranchMetadataMode(true, true))
	assert.Equal(t, MetadataClaimedIfTrusted, BranchMetadataMode(false, true))
	assert.Equal(t, MetadataFullPoint, BranchMetadataMode(false, false))
	assert.False(t, NeedsFreshCheckout(true, false))
	assert.False(t, NeedsFreshCheckout(false, true))
	assert.False(t, NeedsFreshCheckout(true, true))
	assert.True(t, NeedsFreshCheckout(false, false))
}

func TestExclusionStillNeeded_REQ_LNGHZN_S5(t *testing.T) {
	t.Parallel()
	assert.True(t, ExclusionStillNeeded(true, false, true))
	assert.False(t, ExclusionStillNeeded(true, true, false))
	assert.True(t, ExclusionStillNeeded(false, true, false))
	assert.False(t, ExclusionStillNeeded(false, false, true))
}

func TestExclusionMarker_REQ_LNGHZN_S5(t *testing.T) {
	t.Parallel()
	assert.False(t, WantsExclusionMarker(""))
	assert.True(t, WantsExclusionMarker(".worktrees/"))
	write, err := PlanRecordedExclusion(".worktrees/", ".worktrees/", true)
	require.NoError(t, err)
	assert.False(t, write)
	write, err = PlanRecordedExclusion(".worktrees/", "other", true)
	require.EqualError(t, err, "claim exclusion marker already records a different pattern")
	assert.False(t, write)
	write, err = PlanRecordedExclusion(".worktrees/", "", false)
	require.NoError(t, err)
	assert.True(t, write)
	write, err = PlanRecordedExclusion(".worktrees/", ".worktrees/", false)
	require.NoError(t, err)
	assert.True(t, write)
}
