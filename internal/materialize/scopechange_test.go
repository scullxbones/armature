package materialize

import (
	"slices"
	"strings"
	"testing"

	"github.com/scullxbones/armature/internal/ops"
	"github.com/stretchr/testify/require"
)

func TestScopeChangesRenameAndDelete_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	index := Index{
		"ISSUE": {Scope: []string{"keep.go", "pkg/old.go", "gone.go"}},
	}
	diff := "R100\told.go\tnew.go\nD\tgone.go\n"

	got := ScopeChanges(diff, index, 42, "worker-a")

	require.Equal(t, []ops.Op{
		scopeOp(ops.OpScopeRename, "ISSUE", 42, "worker-a", ops.Payload{OldPath: "old.go", NewPath: "new.go"}),
		scopeOp(ops.OpScopeDelete, "ISSUE", 42, "worker-a", ops.Payload{DeletedPath: "gone.go"}),
	}, got)
}

func TestScopeChangesLineOrder_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	index := Index{
		"ISSUE": {Scope: []string{"old.go", "gone.go"}},
	}

	got := ScopeChanges("D\tgone.go\nR\told.go\tnew.go", index, 1, "w")

	require.Equal(t, []string{ops.OpScopeDelete, ops.OpScopeRename}, []string{got[0].Type, got[1].Type})
	require.Equal(t, "gone.go", got[0].Payload.DeletedPath)
	require.Equal(t, "old.go", got[1].Payload.OldPath)
	require.Equal(t, "new.go", got[1].Payload.NewPath)
}

func TestScopeChangesFirstMatchingScope_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	index := Index{
		"ISSUE": {Scope: []string{"nope.go", "dir/old.go", "also/old.go"}},
	}

	got := ScopeChanges("R095\told.go\trenamed.go", index, 9, "w")

	require.Equal(t, []ops.Op{
		scopeOp(ops.OpScopeRename, "ISSUE", 9, "w", ops.Payload{OldPath: "old.go", NewPath: "renamed.go"}),
	}, got)
}

func TestScopeChangesEveryMatchingEntry_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	index := Index{
		"ISSUE": {Scope: []string{"old.go", "pkg/old.go"}},
	}

	got := ScopeChanges("R100\told.go\tnew.go", index, 3, "w")

	require.Len(t, got, 1)
	require.Equal(t, ops.OpScopeRename, got[0].Type)
}

func TestScopeChangesDeleteIsExact_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	index := Index{
		"ISSUE": {Scope: []string{"pkg/old.go", "old.go"}},
	}

	substring := ScopeChanges("D\told.go", Index{"ISSUE": {Scope: []string{"pkg/old.go"}}}, 1, "w")
	require.Empty(t, substring)

	exact := ScopeChanges("D\told.go", index, 5, "w")
	require.Equal(t, []ops.Op{
		scopeOp(ops.OpScopeDelete, "ISSUE", 5, "w", ops.Payload{DeletedPath: "old.go"}),
	}, exact)

	padded := ScopeChanges(" D\told.go", index, 5, "w")
	require.Equal(t, exact, padded)
}

func TestScopeChangesSkipsUnmatched_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	index := Index{
		"ISSUE": {Scope: []string{"keep.go"}},
	}
	diff := strings.Join([]string{
		"D",
		"R100\tonly-old",
		"M\told.go\tnew.go",
		"D100\tkeep.go",
		"C100\tkeep.go\tcopied.go",
		"D\tother.go",
		"R100\tmissing.go\tnew.go",
	}, "\n")

	require.Empty(t, ScopeChanges(diff, index, 1, "w"))
	require.Empty(t, ScopeChanges("", nil, 1, "w"))
	require.Empty(t, ScopeChanges("  \n", Index{}, 1, "w"))
	require.Empty(t, ScopeChanges("\nD\tkeep.go\n", nil, 1, "w"))
}

func TestScopeChangesTwoIssues_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	index := Index{
		"b": {Scope: []string{"old.go"}},
		"a": {Scope: []string{"dir/old.go"}},
	}

	got := ScopeChanges("R100\told.go\tnew.go", index, 7, "w")

	require.Len(t, got, 2)
	ids := []string{got[0].TargetID, got[1].TargetID}
	slices.Sort(ids)
	require.Equal(t, []string{"a", "b"}, ids)
	for _, op := range got {
		require.Equal(t, ops.OpScopeRename, op.Type)
		require.Equal(t, int64(7), op.Timestamp)
		require.Equal(t, "w", op.WorkerID)
		require.Equal(t, "old.go", op.Payload.OldPath)
		require.Equal(t, "new.go", op.Payload.NewPath)
	}
}

func TestScopeChangesLeavesIndexAlone_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	index := Index{
		"ISSUE": {Scope: []string{"old.go"}},
	}
	before := slices.Clone(index["ISSUE"].Scope)

	_ = ScopeChanges("R100\told.go\tnew.go\nD\told.go", index, 1, "w")

	require.Equal(t, before, index["ISSUE"].Scope)
}
