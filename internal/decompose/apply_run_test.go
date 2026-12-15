package decompose_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"testing"

	"github.com/scullxbones/armature/internal/decompose"
	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/output"
	"github.com/scullxbones/armature/internal/validate"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestApplySchemaExampleAndMissingPlan_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	commit := func(*decompose.Plan, *materialize.State, decompose.ApplyOptions) ([]decompose.DryRunEntry, error) {
		t.Fatal("schema, example, and a missing plan must not write")
		return nil, nil
	}

	schema, err := decompose.Apply(true, true, "", nil, nil, validate.SourceSet{}, false, "", true, true, commit)
	require.NoError(t, err)
	wantSchema, err := os.ReadFile("testdata/apply_schema.json")
	require.NoError(t, err)
	assert.Equal(t, string(wantSchema), schema)

	example, err := decompose.Apply(false, true, "", nil, nil, validate.SourceSet{}, false, "", false, false, commit)
	require.NoError(t, err)
	wantExample, err := os.ReadFile("testdata/apply_example.json")
	require.NoError(t, err)
	assert.Equal(t, string(wantExample), example)

	_, err = decompose.Apply(false, false, "", nil, nil, validate.SourceSet{}, false, "", false, false, commit)
	require.EqualError(t, err, `required flag "plan" not set`)
}

func TestApplyDryRunAndCreateText_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	plan := twoIssuePlan()
	state := materialize.NewState()

	t.Run("human dry-run keeps plan order and skips the write", func(t *testing.T) {
		t.Parallel()
		text, err := decompose.Apply(false, false, "plan.json", plan, state, validate.SourceSet{}, false, "", true, false, boomCommit(t))
		require.NoError(t, err)
		assert.Equal(t, "would create: PLAN-A (Alpha)\nwould create: PLAN-B (Beta)\ndry-run: 2 issues would be created\n", text)
	})

	t.Run("structured dry-run envelope", func(t *testing.T) {
		t.Parallel()
		text, err := decompose.Apply(false, false, "plan.json", plan, state, validate.SourceSet{}, false, "", true, true, boomCommit(t))
		require.NoError(t, err)
		assert.Equal(t, wantEnvelope(t, []issueRow{
			{ID: "PLAN-A", Type: "task", Status: "open", Title: "Alpha", Action: "would_create"},
			{ID: "PLAN-B", Type: "task", Status: "open", Title: "Beta", Action: "would_create"},
		}, []string{"dry-run: no ops were written", "arm dag apply --plan <file> writes the creates"}), text)
	})

	t.Run("angle brackets stay literal", func(t *testing.T) {
		t.Parallel()
		angled := oneIssue("PLAN-ANG", "use <id> & co")
		text, err := decompose.Apply(false, false, "plan.json", angled, state, validate.SourceSet{}, false, "", true, true, boomCommit(t))
		require.NoError(t, err)
		assert.Equal(t, wantEnvelope(t, []issueRow{
			{ID: "PLAN-ANG", Type: "task", Status: "open", Title: "use <id> & co", Action: "would_create"},
		}, []string{"dry-run: no ops were written", "arm dag apply --plan <file> writes the creates"}), text)
		assert.NotContains(t, text, `\u003c`)
	})

	t.Run("human and structured create", func(t *testing.T) {
		t.Parallel()
		commit := func(*decompose.Plan, *materialize.State, decompose.ApplyOptions) ([]decompose.DryRunEntry, error) {
			return []decompose.DryRunEntry{{ID: "NEW", Title: "Made", Type: "task", Status: "open"}}, nil
		}
		human, err := decompose.Apply(false, false, "plan.json", plan, state, validate.SourceSet{}, false, "", false, false, commit)
		require.NoError(t, err)
		assert.Equal(t, "Applied 1 issues from plan\n", human)

		structured, err := decompose.Apply(false, false, "plan.json", plan, state, validate.SourceSet{}, false, "", false, true, commit)
		require.NoError(t, err)
		assert.Equal(t, wantEnvelope(t, []issueRow{
			{ID: "NEW", Type: "task", Status: "open", Title: "Made", Action: "created"},
		}, []string{"arm list shows created issues", "arm dag transition --issue <id> promotes draft nodes"}), structured)
	})

	t.Run("empty dry-run and empty create", func(t *testing.T) {
		t.Parallel()
		kept := materialize.NewState()
		kept.Issues["PLAN-A"] = &materialize.Issue{ID: "PLAN-A"}
		kept.Issues["PLAN-B"] = &materialize.Issue{ID: "PLAN-B"}
		human, err := decompose.Apply(false, false, "plan.json", plan, kept, validate.SourceSet{}, false, "", true, false, boomCommit(t))
		require.NoError(t, err)
		assert.Equal(t, "dry-run: 0 issues would be created\n", human)

		structured, err := decompose.Apply(false, false, "plan.json", plan, kept, validate.SourceSet{}, false, "", true, true, boomCommit(t))
		require.NoError(t, err)
		assert.Equal(t, wantEnvelope(t, []issueRow{}, []string{
			"dry-run: no issues would be created",
			"arm dag apply --plan <file> writes the creates",
		}), structured)

		none := func(*decompose.Plan, *materialize.State, decompose.ApplyOptions) ([]decompose.DryRunEntry, error) {
			return nil, nil
		}
		empty, err := decompose.Apply(false, false, "plan.json", plan, kept, validate.SourceSet{}, false, "", false, true, none)
		require.NoError(t, err)
		assert.Equal(t, wantEnvelope(t, []issueRow{}, []string{
			"no issues were created",
			"arm list shows created issues",
		}), empty)
		humanEmpty, err := decompose.Apply(false, false, "plan.json", plan, kept, validate.SourceSet{}, false, "", false, false, none)
		require.NoError(t, err)
		assert.Equal(t, "Applied 0 issues from plan\n", humanEmpty)
	})
}

func TestApplyStateOptionsAndRefusals_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	plan := oneIssue("PLAN-001", "One")

	t.Run("nil state is an empty map and options reach the write", func(t *testing.T) {
		t.Parallel()
		sources := validate.KnownSources(map[string]struct{}{"known": {}})
		var gotState *materialize.State
		var gotOpts decompose.ApplyOptions
		write := func(_ *decompose.Plan, state *materialize.State, opts decompose.ApplyOptions) ([]decompose.DryRunEntry, error) {
			gotState = state
			gotOpts = opts
			return []decompose.DryRunEntry{{ID: "U", Title: "One", Type: "task", Status: "open"}}, nil
		}
		text, err := decompose.Apply(false, false, "plan.json", plan, nil, sources, true, "ROOT-1", false, false, write)
		require.NoError(t, err)
		assert.Equal(t, "Applied 1 issues from plan\n", text)
		require.NotNil(t, gotState)
		require.NotNil(t, gotState.Issues)
		assert.Empty(t, gotState.Issues)
		assert.True(t, gotOpts.GenerateIDs)
		assert.Equal(t, "ROOT-1", gotOpts.Root)
		assert.True(t, gotOpts.Sources.Contains("known"))
	})

	t.Run("existing state is passed through", func(t *testing.T) {
		t.Parallel()
		state := materialize.NewState()
		state.Issues["PLAN-001"] = &materialize.Issue{ID: "PLAN-001"}
		var got *materialize.State
		write := func(_ *decompose.Plan, st *materialize.State, _ decompose.ApplyOptions) ([]decompose.DryRunEntry, error) {
			got = st
			return nil, nil
		}
		_, err := decompose.Apply(false, false, "plan.json", plan, state, validate.SourceSet{}, false, "", false, false, write)
		require.NoError(t, err)
		assert.Same(t, state, got)
	})

	t.Run("generate-ids replaces the dry-run id", func(t *testing.T) {
		t.Parallel()
		text, err := decompose.Apply(false, false, "plan.json", plan, nil, validate.SourceSet{}, true, "", true, false, boomCommit(t))
		require.NoError(t, err)
		assert.NotContains(t, text, "PLAN-001")
		assert.Contains(t, text, "would create: ")
		assert.Contains(t, text, "dry-run: 1 issues would be created")
	})

	t.Run("unknown source and invalid type refuse before the write", func(t *testing.T) {
		t.Parallel()
		sources := validate.KnownSources(map[string]struct{}{"known": {}})
		_, err := decompose.Apply(false, false, "plan.json", plan, nil, sources, false, "", true, false, boomCommit(t))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "unknown source")

		bad := oneIssue("PLAN-002", "Bad")
		bad.Issues[0].Type = "behavior"
		_, err = decompose.Apply(false, false, "plan.json", bad, nil, validate.SourceSet{}, false, "", true, true, boomCommit(t))
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid type")
	})

	t.Run("commit error is returned", func(t *testing.T) {
		t.Parallel()
		sentinel := errors.New("worker not initialized: WORKER-ID-MISSING")
		fail := func(*decompose.Plan, *materialize.State, decompose.ApplyOptions) ([]decompose.DryRunEntry, error) {
			return nil, sentinel
		}
		_, err := decompose.Apply(false, false, "plan.json", plan, nil, validate.SourceSet{}, false, "", false, false, fail)
		require.ErrorIs(t, err, sentinel)
	})
}

type issueRow struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Status string `json:"status"`
	Title  string `json:"title"`
	Action string `json:"action"`
}

func wantEnvelope(t *testing.T, rows []issueRow, help []string) string {
	t.Helper()
	env, err := output.NewEnvelope("issues", rows, help)
	require.NoError(t, err)
	var buf bytes.Buffer
	require.NoError(t, output.WriteEnvelope(&buf, env))
	return buf.String()
}

func boomCommit(t *testing.T) func(*decompose.Plan, *materialize.State, decompose.ApplyOptions) ([]decompose.DryRunEntry, error) {
	t.Helper()
	return func(*decompose.Plan, *materialize.State, decompose.ApplyOptions) ([]decompose.DryRunEntry, error) {
		t.Fatal("dry-run must not write")
		return nil, nil
	}
}

func oneIssue(id, title string) *decompose.Plan {
	return &decompose.Plan{
		Version: 1,
		Title:   "p",
		Issues: []decompose.PlanIssue{{
			ID:         id,
			Title:      title,
			Type:       "task",
			Scope:      "internal/" + id + ".go",
			DoD:        title + " is complete and tested",
			Acceptance: json.RawMessage(`[{"type":"test_passes"}]`),
			Source:     "src-test",
		}},
	}
}

func twoIssuePlan() *decompose.Plan {
	plan := oneIssue("PLAN-A", "Alpha")
	plan.Issues = append(plan.Issues, oneIssue("PLAN-B", "Beta").Issues[0])
	return plan
}
