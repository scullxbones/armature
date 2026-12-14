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

	got := PlanList(index, ListQuery{})
	require.Equal(t, []string{"a", "b", "c"}, got.IDs)
	require.False(t, got.Filtered)

	require.Empty(t, PlanList(nil, ListQuery{}).IDs)
	require.False(t, PlanList(nil, ListQuery{}).Filtered)
	require.Empty(t, PlanList(Index{}, ListQuery{Parent: "story"}).IDs)
	require.True(t, PlanList(Index{}, ListQuery{Parent: "story"}).Filtered)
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

	require.Equal(t, []string{"child", "other"}, PlanList(index, ListQuery{Type: "task"}).IDs)
	require.Equal(t, []string{"story"}, PlanList(index, ListQuery{Type: "story"}).IDs)
	require.Empty(t, PlanList(index, ListQuery{Type: "feature"}).IDs)

	require.Equal(t, []string{"bug", "child"}, PlanList(index, ListQuery{Parent: "story"}).IDs)
	require.Empty(t, PlanList(index, ListQuery{Parent: "missing"}).IDs)
	require.Empty(t, PlanList(index, ListQuery{Parent: "story-extra"}).IDs)

	require.Equal(t, []string{"child", "other", "story"}, PlanList(index, ListQuery{Status: ops.StatusOpen}).IDs)
	require.Equal(t, []string{"bug"}, PlanList(index, ListQuery{Status: ops.StatusBlocked}).IDs)
	require.Empty(t, PlanList(index, ListQuery{Status: ops.StatusDone}).IDs)

	require.Equal(t, []string{"child"}, PlanList(index, ListQuery{HostURL: hostA}).IDs)
	require.Equal(t, []string{"child"}, PlanList(index, ListQuery{HostURL: hostB}).IDs)
	require.Empty(t, PlanList(index, ListQuery{HostURL: "https://github.com/scullxbones/armature/issues/9"}).IDs)

	kept := PlanList(index, ListQuery{
		Parent: "story", Type: "task", Status: ops.StatusOpen, HostURL: hostA,
	})
	require.Equal(t, []string{"child"}, kept.IDs)
	require.True(t, kept.Filtered)
	require.Empty(t, PlanList(index, ListQuery{
		Parent: "story", Type: "task", Status: ops.StatusBlocked, HostURL: hostA,
	}).IDs)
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

	require.Equal(t, []string{
		"blocked", "cancelled", "claimed", "done", "merged", "open", "progress", "unspecified",
	}, PlanList(index, ListQuery{}).IDs)

	got := PlanList(index, ListQuery{Terminal: true})
	require.Equal(t, []string{"cancelled", "done", "merged"}, got.IDs)
	require.True(t, got.Filtered)

	require.Equal(t, []string{"done"}, PlanList(index, ListQuery{
		Terminal: true, Status: ops.StatusDone,
	}).IDs)
	require.Empty(t, PlanList(index, ListQuery{
		Terminal: true, Status: ops.StatusOpen,
	}).IDs)
}

func TestPlanListFilteredFlag_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	index := Index{"a": {Status: ops.StatusOpen, Type: "task"}}
	require.False(t, PlanList(index, ListQuery{}).Filtered)
	require.True(t, PlanList(index, ListQuery{Parent: "story"}).Filtered)
	require.True(t, PlanList(index, ListQuery{Type: "task"}).Filtered)
	require.True(t, PlanList(index, ListQuery{Status: ops.StatusOpen}).Filtered)
	require.True(t, PlanList(index, ListQuery{Terminal: true}).Filtered)
	require.True(t, PlanList(index, ListQuery{HostURL: "https://github.com/scullxbones/armature/issues/1"}).Filtered)
}
