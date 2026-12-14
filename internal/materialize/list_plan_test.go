package materialize

import (
	"testing"

	"github.com/scullxbones/armature/internal/ops"
	"github.com/stretchr/testify/require"
)

func TestPlanListSelectsSortedIDs_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	index := Index{
		"b": {Type: "task", Status: ops.StatusOpen, Parent: "story", Title: "beta"},
		"a": {Type: "story", Status: ops.StatusOpen, Title: "alpha"},
		"c": {Type: "bug", Status: ops.StatusClaimed, Parent: "story", Title: "gamma"},
	}

	ids, filtered := PlanList(index, "", "", "", "", false)
	require.Equal(t, []string{"a", "b", "c"}, ids)
	require.False(t, filtered)

	none, filtered := PlanList(nil, "", "", "", "", false)
	require.Empty(t, none)
	require.False(t, filtered)
	empty, filtered := PlanList(Index{}, "story", "", "", "", false)
	require.Empty(t, empty)
	require.True(t, filtered)
}

func TestPlanListFilters_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	const hostA = "https://github.com/scullxbones/armature/issues/1"
	const hostB = "https://github.com/scullxbones/armature/issues/2"
	index := Index{
		"child": {
			Type: "task", Status: ops.StatusOpen, Parent: "story",
			LiveHostURLs: []string{hostB, hostA},
		},
		"other": {Type: "task", Status: ops.StatusOpen, Parent: "elsewhere"},
		"story": {Type: "story", Status: ops.StatusOpen},
		"bug":   {Type: "bug", Status: ops.StatusBlocked, Parent: "story"},
	}

	ids, _ := PlanList(index, "", "task", "", "", false)
	require.Equal(t, []string{"child", "other"}, ids)
	ids, _ = PlanList(index, "", "story", "", "", false)
	require.Equal(t, []string{"story"}, ids)
	ids, _ = PlanList(index, "", "feature", "", "", false)
	require.Empty(t, ids)

	ids, _ = PlanList(index, "story", "", "", "", false)
	require.Equal(t, []string{"bug", "child"}, ids)
	ids, _ = PlanList(index, "missing", "", "", "", false)
	require.Empty(t, ids)
	ids, _ = PlanList(index, "story-extra", "", "", "", false)
	require.Empty(t, ids)

	ids, _ = PlanList(index, "", "", ops.StatusOpen, "", false)
	require.Equal(t, []string{"child", "other", "story"}, ids)
	ids, _ = PlanList(index, "", "", ops.StatusBlocked, "", false)
	require.Equal(t, []string{"bug"}, ids)
	ids, _ = PlanList(index, "", "", ops.StatusDone, "", false)
	require.Empty(t, ids)

	ids, _ = PlanList(index, "", "", "", hostA, false)
	require.Equal(t, []string{"child"}, ids)
	ids, _ = PlanList(index, "", "", "", hostB, false)
	require.Equal(t, []string{"child"}, ids)
	ids, _ = PlanList(index, "", "", "", "https://github.com/scullxbones/armature/issues/9", false)
	require.Empty(t, ids)

	ids, filtered := PlanList(index, "story", "task", ops.StatusOpen, hostA, false)
	require.Equal(t, []string{"child"}, ids)
	require.True(t, filtered)
	ids, _ = PlanList(index, "story", "task", ops.StatusBlocked, hostA, false)
	require.Empty(t, ids)
}

func TestPlanListTerminalStatuses_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	index := Index{
		"open":        {Status: ops.StatusOpen},
		"claimed":     {Status: ops.StatusClaimed},
		"progress":    {Status: ops.StatusInProgress},
		"blocked":     {Status: ops.StatusBlocked},
		"done":        {Status: ops.StatusDone},
		"merged":      {Status: ops.StatusMerged},
		"cancelled":   {Status: ops.StatusCancelled},
		"unspecified": {},
	}

	ids, _ := PlanList(index, "", "", "", "", false)
	require.Equal(t, []string{
		"blocked", "cancelled", "claimed", "done", "merged", "open", "progress", "unspecified",
	}, ids)

	ids, filtered := PlanList(index, "", "", "", "", true)
	require.Equal(t, []string{"cancelled", "done", "merged"}, ids)
	require.True(t, filtered)

	ids, _ = PlanList(index, "", "", ops.StatusDone, "", true)
	require.Equal(t, []string{"done"}, ids)
	ids, _ = PlanList(index, "", "", ops.StatusOpen, "", true)
	require.Empty(t, ids)
}

func TestPlanListFilteredFlag_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	index := Index{"a": {Status: ops.StatusOpen, Type: "task"}}
	_, filtered := PlanList(index, "", "", "", "", false)
	require.False(t, filtered)
	_, filtered = PlanList(index, "story", "", "", "", false)
	require.True(t, filtered)
	_, filtered = PlanList(index, "", "task", "", "", false)
	require.True(t, filtered)
	_, filtered = PlanList(index, "", "", ops.StatusOpen, "", false)
	require.True(t, filtered)
	_, filtered = PlanList(index, "", "", "", "", true)
	require.True(t, filtered)
	_, filtered = PlanList(index, "", "", "", "https://github.com/scullxbones/armature/issues/1", false)
	require.True(t, filtered)
}
