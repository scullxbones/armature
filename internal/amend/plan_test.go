package amend_test

import (
	"errors"
	"testing"

	"github.com/scullxbones/armature/internal/amend"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPlanDecidesAmend_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	t.Run("rejects an unknown type before load", func(t *testing.T) {
		t.Parallel()
		loaded := 0
		_, err := amend.Plan("T-1", "nonsense", "", "", nil, false, nil, false, false, func() (int64, string, error) {
			loaded++
			return 1, "w", nil
		})
		require.EqualError(t, err, `invalid type "nonsense": valid types are epic, story, feature, task, bug`)
		assert.Equal(t, 0, loaded)
	})

	t.Run("returns the load error before later checks", func(t *testing.T) {
		t.Parallel()
		loadErr := errors.New("worker not initialized: WORKER-ID-MISSING")
		_, err := amend.Plan("T-1", "", "dod", "{", nil, false, []string{"a"}, true, true, func() (int64, string, error) {
			return 0, "", loadErr
		})
		require.ErrorIs(t, err, loadErr)
	})

	t.Run("rejects both context flags", func(t *testing.T) {
		t.Parallel()
		_, err := amend.Plan("T-1", "task", "dod", "", nil, false, []string{"a"}, true, true, loaded(9, "w"))
		require.EqualError(t, err, "cannot use --clear-context-files and --context-file together")
	})

	t.Run("rejects acceptance that is not JSON", func(t *testing.T) {
		t.Parallel()
		_, err := amend.Plan("T-1", "", "dod", "{", nil, false, nil, false, false, loaded(9, "w"))
		require.EqualError(t, err, "invalid --acceptance JSON: unexpected end of JSON input")
	})

	t.Run("rejects an empty amend", func(t *testing.T) {
		t.Parallel()
		_, err := amend.Plan("T-1", "", "", "", []string{"ignored.go"}, false, []string{"ignored.md"}, false, false, loaded(9, "w"))
		require.EqualError(t, err, "at least one of --type, --scope, --context-file, --clear-context-files, --acceptance, --dod must be provided")
	})

	t.Run("writes each field on its own", func(t *testing.T) {
		t.Parallel()
		cases := []struct {
			name       string
			nodeType   string
			dod        string
			acceptance string
			scope      []string
			scopeSet   bool
			files      []string
			filesSet   bool
			clear      bool
			want       ops.Payload
		}{
			{
				name:     "type",
				nodeType: "bug",
				want:     ops.Payload{NodeType: "bug"},
			},
			{
				name: "definition of done",
				dod:  "ship it",
				want: ops.Payload{DefinitionOfDone: "ship it"},
			},
			{
				name:       "acceptance",
				acceptance: `[{"type":"manual"}]`,
				want:       ops.Payload{Acceptance: []byte(`[{"type":"manual"}]`)},
			},
			{
				name:       "null acceptance counts",
				acceptance: "null",
				want:       ops.Payload{Acceptance: []byte("null")},
			},
			{
				name:     "scope",
				scope:    []string{"only.go"},
				scopeSet: true,
				want:     ops.Payload{Scope: []string{"only.go"}},
			},
			{
				name:     "empty scope still counts",
				scope:    []string{},
				scopeSet: true,
				want:     ops.Payload{Scope: []string{}},
			},
			{
				name:     "context files",
				files:    []string{"docs/a.md", "docs/b.md"},
				filesSet: true,
				want:     ops.Payload{ContextFiles: []string{"docs/a.md", "docs/b.md"}},
			},
			{
				name:  "clear context files",
				clear: true,
				want:  ops.Payload{ClearContextFiles: true},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				op, err := amend.Plan("THIN-AMEND", tc.nodeType, tc.dod, tc.acceptance, tc.scope, tc.scopeSet, tc.files, tc.filesSet, tc.clear, loaded(42, "worker-a"))
				require.NoError(t, err)
				assert.Equal(t, ops.Op{
					Type:      ops.OpAmend,
					TargetID:  "THIN-AMEND",
					Timestamp: 42,
					WorkerID:  "worker-a",
					Payload:   tc.want,
				}, op)
			})
		}
	})

	t.Run("combines the fields that were set", func(t *testing.T) {
		t.Parallel()
		op, err := amend.Plan(
			"T-9", "epic", "done", `[]`,
			[]string{"a.go"}, true,
			nil, false, false,
			loaded(3, "w9"),
		)
		require.NoError(t, err)
		assert.Equal(t, ops.Payload{
			NodeType:         "epic",
			DefinitionOfDone: "done",
			Acceptance:       []byte(`[]`),
			Scope:            []string{"a.go"},
		}, op.Payload)
		assert.Nil(t, op.Payload.ContextFiles)
		assert.False(t, op.Payload.ClearContextFiles)
	})
}

func loaded(now int64, workerID string) func() (int64, string, error) {
	return func() (int64, string, error) {
		return now, workerID, nil
	}
}
