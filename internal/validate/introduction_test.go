package validate_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/scullxbones/armature/internal/decompose"
	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/sources"
	"github.com/scullxbones/armature/internal/validate"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Graph introduction is projected by decompose. This file is an external
// test so it can call that projector without an import cycle.

func makeState(issues ...*materialize.Issue) *materialize.State {
	s := materialize.NewState()
	for _, issue := range issues {
		s.Issues[issue.ID] = issue
	}
	return s
}

func validateState(state *materialize.State, opts validate.Options) validate.Result {
	if state == nil {
		return validate.Validate(nil, opts)
	}
	return validate.Validate(decompose.IssueFacts(state.Issues, opts.Now), opts)
}

func sourceSetFromJSON(t *testing.T, data []byte) validate.SourceSet {
	t.Helper()
	if len(data) == 0 {
		return validate.SourceSet{}
	}
	var m sources.Manifest
	if err := m.Unmarshal(data); err != nil {
		return validate.UnreadableSources(err)
	}
	ids := make(map[string]struct{}, len(m.Entries))
	for id := range m.Entries {
		ids[id] = struct{}{}
	}
	return validate.KnownSources(ids)
}

func containsWarning(r validate.Result, substr string) bool {
	for _, w := range r.Warnings {
		if strings.Contains(strings.ToLower(w), strings.ToLower(substr)) {
			return true
		}
	}
	return false
}

func containsError(r validate.Result, substr string) bool {
	for _, e := range r.Errors {
		if strings.Contains(strings.ToLower(e), strings.ToLower(substr)) {
			return true
		}
	}
	return false
}

func wellFormedTask(id, scope string) *materialize.Issue {
	return &materialize.Issue{
		ID:               id,
		Type:             "task",
		Status:           ops.StatusOpen,
		Title:            id,
		Scope:            []string{scope},
		DefinitionOfDone: "Task " + id + " is complete and tested",
		Acceptance:       json.RawMessage(`[{"type":"test_passes"}]`),
		BlockedBy:        []string{},
		Children:         []string{},
		Provenance:       materialize.Provenance{Confidence: "draft"},
	}
}

func TestIntroductionRefusesDirtyWrite_REQ_LNGHZN_S10_T12(t *testing.T) {
	t.Parallel()
	state := makeState(wellFormedTask("EXISTING", "internal/ops/*.go"))
	proposed := []ops.Op{{
		Type:     ops.OpCreate,
		TargetID: "NEW-DIRTY",
		Payload: ops.Payload{
			Title:            "Overlapping write",
			NodeType:         "task",
			Scope:            []string{"internal/ops/*.go"},
			DefinitionOfDone: "New overlapping task is complete and tested",
			Acceptance:       json.RawMessage(`[{"type":"test_passes"}]`),
			Confidence:       "draft",
		},
	}}
	err := decompose.CheckGraphIntroduction(state, proposed, validate.Options{Strict: true})
	require.Error(t, err, "a write that introduces a Graph Finding on a targeted issue must be refused")
	assert.Contains(t, err.Error(), "scope overlap")
	assert.Contains(t, err.Error(), "NEW-DIRTY")
	assert.NotContains(t, err.Error(), "override-release")
	assert.NotContains(t, err.Error(), "skip-validate-gate")
	assert.Regexp(t, `revert|cancel`, err.Error())
}

func TestIntroductionIgnoresForeignFindings_REQ_LNGHZN_S10_T12(t *testing.T) {
	t.Parallel()
	foreign := wellFormedTask("FOREIGN", "docs/foreign.md")
	foreign.DefinitionOfDone = "Do this properly so it works correctly"
	state := makeState(foreign)
	proposed := []ops.Op{{
		Type:     ops.OpCreate,
		TargetID: "CLEAN-NEW",
		Payload: ops.Payload{
			Title:            "Unrelated clean task",
			NodeType:         "task",
			Scope:            []string{"cmd/armature/clean.go"},
			DefinitionOfDone: "Clean new task is complete and tested",
			Acceptance:       json.RawMessage(`[{"type":"test_passes"}]`),
			Confidence:       "draft",
		},
	}}
	err := decompose.CheckGraphIntroduction(state, proposed, validate.Options{Strict: true})
	require.NoError(t, err, "pre-existing findings on foreign IDs must not block an unrelated write")
}

func TestIntroductionRefusesE6W8W11_REQ_LNGHZN_S10_T12(t *testing.T) {
	t.Parallel()

	t.Run("E6 missing required field on create", func(t *testing.T) {
		t.Parallel()
		state := makeState(wellFormedTask("EXISTING", "internal/foo.go"))
		proposed := []ops.Op{{
			Type:     ops.OpCreate,
			TargetID: "NEW-INCOMPLETE",
			Payload: ops.Payload{
				Title:      "Missing required fields",
				NodeType:   "task",
				Confidence: "draft",
			},
		}}
		err := decompose.CheckGraphIntroduction(state, proposed, validate.Options{Strict: true})
		require.Error(t, err, "Introduction must refuse a write that introduces E6 on a targeted issue")
		assert.Contains(t, err.Error(), "missing required field")
		assert.Contains(t, err.Error(), "NEW-INCOMPLETE")
	})

	t.Run("W8 conflicting decision", func(t *testing.T) {
		t.Parallel()
		existing := wellFormedTask("DECIDE", "internal/decide.go")
		existing.Decisions = []materialize.Decision{
			{Topic: "storage", Choice: "postgres"},
		}
		state := makeState(existing)
		proposed := []ops.Op{{
			Type:     ops.OpDecision,
			TargetID: "DECIDE",
			Payload: ops.Payload{
				Topic:  "storage",
				Choice: "sqlite",
			},
		}}
		err := decompose.CheckGraphIntroduction(state, proposed, validate.Options{Strict: true})
		require.Error(t, err, "Introduction must refuse a write that introduces W8 on a targeted issue")
		assert.Contains(t, err.Error(), "conflicting decisions")
		assert.Contains(t, err.Error(), "DECIDE")
	})

	t.Run("W11 vague outcome on transition", func(t *testing.T) {
		t.Parallel()
		state := makeState(wellFormedTask("SHIP", "internal/ship.go"))
		proposed := []ops.Op{{
			Type:     ops.OpTransition,
			TargetID: "SHIP",
			Payload: ops.Payload{
				To:      ops.StatusDone,
				Outcome: "done",
			},
		}}
		err := decompose.CheckGraphIntroduction(state, proposed, validate.Options{Strict: true})
		require.Error(t, err, "Introduction must refuse a write that introduces W11 on a targeted issue")
		assert.Contains(t, err.Error(), "vague outcome")
		assert.Contains(t, err.Error(), "SHIP")
	})
}

func TestIntroductionAllowsCiteAfterE7_REQ_LNGHZN_S10_T12(t *testing.T) {
	t.Parallel()
	existing := wellFormedTask("EXISTING", "internal/foo.go")
	existing.CitationAcceptances = []materialize.CitationAcceptance{{WorkerID: "w", Timestamp: 1}}
	state := makeState(existing)
	proposed := []ops.Op{{
		Type:     ops.OpCreate,
		TargetID: "NEW-UNCITED",
		Payload: ops.Payload{
			Title:            "Uncited draft",
			NodeType:         "task",
			Scope:            []string{"internal/new.go"},
			DefinitionOfDone: "New uncited task is complete and tested",
			Acceptance:       json.RawMessage(`[{"type":"test_passes"}]`),
			Confidence:       "draft",
		},
	}}
	manifest, err := json.Marshal(map[string]any{
		"entries": map[string]map[string]string{"src-1": {"id": "src-1"}},
	})
	require.NoError(t, err)
	err = decompose.CheckGraphIntroduction(state, proposed, validate.Options{Strict: true, Sources: sourceSetFromJSON(t, manifest)})
	require.NoError(t, err, "cite-after remains legal: E7/E8 must not refuse Introduction")
}

func TestIntroductionRefusesAliasedW8Finding(t *testing.T) {
	t.Parallel()
	existing := wellFormedTask("DECIDE", "internal/decide.go")
	existing.Decisions = []materialize.Decision{
		{Topic: "storage", Choice: "postgres"},
		{Topic: "storage", Choice: "sqlite"},
		{Topic: "cache", Choice: "redis"},
	}
	state := makeState(existing)
	proposed := []ops.Op{{
		Type:     ops.OpDecision,
		TargetID: "DECIDE",
		Payload: ops.Payload{
			Topic:  "cache",
			Choice: "memcached",
		},
	}}
	err := decompose.CheckGraphIntroduction(state, proposed, validate.Options{Strict: true})
	require.Error(t, err, "a new W8 on a different topic must not alias an existing W8 on the same issue")
	assert.Contains(t, err.Error(), "cache")
}

func TestIntroductionProjectsLinkBeforeSameTimestampCreate(t *testing.T) {
	t.Parallel()
	state := makeState(wellFormedTask("EXISTING", "internal/existing.go"))
	proposed := []ops.Op{
		{
			Type:      ops.OpLink,
			TargetID:  "NEW",
			Timestamp: 100,
			Payload: ops.Payload{
				Dep: "EXISTING",
				Rel: "blocked_by",
			},
		},
		{
			Type:      ops.OpCreate,
			TargetID:  "NEW",
			Timestamp: 100,
			Payload: ops.Payload{
				Title:            "Forward-referenced create",
				NodeType:         "task",
				Scope:            []string{"internal/new.go"},
				DefinitionOfDone: "Forward-referenced create is complete and tested",
				Acceptance:       json.RawMessage(`[{"type":"test_passes"}]`),
				Confidence:       "draft",
			},
		},
	}
	err := decompose.CheckGraphIntroduction(state, proposed, validate.Options{Strict: true})
	require.NoError(t, err, "same-timestamp link-before-create must project via create-first sort, not fail ApplyOp")
}

func TestIntroductionRollsUpProposedOps(t *testing.T) {
	t.Parallel()
	proposed := []ops.Op{
		{
			Type:      ops.OpCreate,
			TargetID:  "STORY",
			Timestamp: 100,
			Payload: ops.Payload{
				Title:    "Rolled-up story",
				NodeType: "story",
				Scope:    []string{"**/*"},
			},
		},
		{
			Type:      ops.OpCreate,
			TargetID:  "CHILD",
			Timestamp: 100,
			Payload: ops.Payload{
				Title:            "Sole child",
				NodeType:         "task",
				Parent:           "STORY",
				Scope:            []string{"internal/child.go"},
				DefinitionOfDone: "Sole child is complete and tested",
				Acceptance:       json.RawMessage(`[{"type":"test_passes"}]`),
				Confidence:       "draft",
			},
		},
		{
			Type:      ops.OpTransition,
			TargetID:  "CHILD",
			Timestamp: 101,
			Payload: ops.Payload{
				To:      ops.StatusMerged,
				Outcome: "Child delivered with tests and a review",
			},
		},
	}
	err := decompose.CheckGraphIntroduction(materialize.NewState(), proposed, validate.Options{Strict: true})
	require.NoError(t, err, "rollup must run on the projected state so a now-terminal story does not introduce W4")
}
func TestIntroductionAllowsW1NarrowingResidualOverlap_REQ_LNGHZN_S10_T12(t *testing.T) {
	t.Parallel()
	x := wellFormedTask("X", "a.go")
	x.Scope = []string{"a.go", "b.go"}
	y := wellFormedTask("Y", "a.go")
	y.Scope = []string{"a.go", "b.go"}
	state := makeState(x, y)

	before := validateState(state, validate.Options{})
	require.True(t, containsWarning(before, "scope overlap"))

	proposed := []ops.Op{{
		Type:     ops.OpAmend,
		TargetID: "X",
		Payload: ops.Payload{
			Scope: []string{"a.go"},
		},
	}}
	err := decompose.CheckGraphIntroduction(state, proposed, validate.Options{Strict: true})
	require.NoError(t, err, "narrowing a foreign overlap down (still overlapping on a.go) must not read as newly introduced")
}
func TestIntroductionE4PartialCycleBreakNotIntroduced_REQ_LNGHZN_S10_T12(t *testing.T) {
	t.Parallel()

	a := &materialize.Issue{ID: "A", Type: "task", Status: ops.StatusOpen, BlockedBy: []string{"B"}}
	b := &materialize.Issue{ID: "B", Type: "task", Status: ops.StatusOpen, BlockedBy: []string{"A", "C"}}
	c := &materialize.Issue{ID: "C", Type: "task", Status: ops.StatusOpen, BlockedBy: []string{"B"}}
	state := makeState(a, b, c)

	before := validateState(state, validate.Options{})
	require.True(t, containsError(before, "cycle detected"))

	proposed := []ops.Op{{
		Type:     ops.OpUnlink,
		TargetID: "C",
		Payload: ops.Payload{
			Dep: "B",
			Rel: "blocked_by",
		},
	}}
	err := decompose.CheckGraphIntroduction(state, proposed, validate.Options{Strict: true})
	require.NoError(t, err, "a cycle that shrinks (residual CitedIDs subset of a pre-existing cycle) must not be reported as introduced")
}

func TestIntroductionE4GrowingCycleStillIntroduced_REQ_LNGHZN_S10_T12(t *testing.T) {
	t.Parallel()
	a := &materialize.Issue{ID: "A", Type: "task", Status: ops.StatusOpen, BlockedBy: []string{"B"}}
	b := &materialize.Issue{ID: "B", Type: "task", Status: ops.StatusOpen, BlockedBy: []string{"A"}}
	c := &materialize.Issue{ID: "C", Type: "task", Status: ops.StatusOpen, BlockedBy: []string{}}
	state := makeState(a, b, c)

	before := validateState(state, validate.Options{})
	require.True(t, containsError(before, "cycle detected"))

	proposed := []ops.Op{
		{
			Type:     ops.OpLink,
			TargetID: "B",
			Payload:  ops.Payload{Dep: "C", Rel: "blocked_by"},
		},
		{
			Type:     ops.OpLink,
			TargetID: "C",
			Payload:  ops.Payload{Dep: "B", Rel: "blocked_by"},
		},
	}
	err := decompose.CheckGraphIntroduction(state, proposed, validate.Options{Strict: true})
	require.Error(t, err, "a cycle that grows to include a new node must still be refused as introduced")
	assert.Contains(t, err.Error(), "cycle detected")
}
func TestIntroductionRefusesSecondE10OnDifferentGlob_REQ_LNGHZN_S10_T12(t *testing.T) {
	t.Parallel()
	existing := wellFormedTask("GLOB", "internal/glob.go")
	existing.Scope = []string{"[invalid"}
	state := makeState(existing)

	before := validateState(state, validate.Options{})
	require.True(t, containsError(before, "invalid glob"))

	proposed := []ops.Op{{
		Type:     ops.OpAmend,
		TargetID: "GLOB",
		Payload: ops.Payload{
			Scope: []string{"[invalid", "[alsoinvalid"},
		},
	}}
	err := decompose.CheckGraphIntroduction(state, proposed, validate.Options{Strict: true})
	require.Error(t, err, "a second E10 finding on the same issue for a different glob must still be introduced")
	assert.Contains(t, err.Error(), "[alsoinvalid")
}

func TestIntroductionRefusesSecondW8OnDifferentTopic_REQ_LNGHZN_S10_T12(t *testing.T) {
	t.Parallel()
	existing := wellFormedTask("DECIDE2", "internal/decide2.go")
	existing.Decisions = []materialize.Decision{
		{Topic: "storage", Choice: "postgres"},
		{Topic: "storage", Choice: "sqlite"},
	}
	state := makeState(existing)

	before := validateState(state, validate.Options{})
	require.True(t, containsWarning(before, "conflicting decisions"))

	proposed := []ops.Op{
		{
			Type:     ops.OpDecision,
			TargetID: "DECIDE2",
			Payload:  ops.Payload{Topic: "cache", Choice: "redis"},
		},
		{
			Type:     ops.OpDecision,
			TargetID: "DECIDE2",
			Payload:  ops.Payload{Topic: "cache", Choice: "memcached"},
		},
	}
	err := decompose.CheckGraphIntroduction(state, proposed, validate.Options{Strict: true})
	require.Error(t, err, "a second W8 finding on the same issue for a different topic must still be introduced")
	assert.Contains(t, err.Error(), "cache")
}

func TestIntroductionAllowsReopenOfLegacyDoneIssueMissingRequiredFields_REQ_LNGHZN_S10_T12(t *testing.T) {
	t.Parallel()
	legacy := &materialize.Issue{
		ID:         "LEGACY",
		Type:       "task",
		Status:     ops.StatusDone,
		Title:      "LEGACY",
		Outcome:    "Delivered with tests and a full review of the change",
		Provenance: materialize.Provenance{Confidence: "draft"},
	}
	state := makeState(legacy)

	proposed := []ops.Op{{
		Type:     ops.OpTransition,
		TargetID: "LEGACY",
		Payload: ops.Payload{
			To: ops.StatusOpen,
		},
	}}
	err := decompose.CheckGraphIntroduction(state, proposed, validate.Options{Strict: true})
	require.NoError(t, err, "reopening a legacy issue must not be blocked by E6 findings that only exist because terminal suppression was lifted")

	afterState, perr := decompose.ProjectState(state, proposed)
	require.NoError(t, perr)
	after := validateState(afterState, validate.Options{})
	assert.True(t, containsError(after, "missing required field"), "arm validate must still surface E6 on the reopened issue")
}

func TestIntroductionAllowsReopenReenteringW1Overlap_REQ_LNGHZN_S10_T12(t *testing.T) {
	t.Parallel()
	reopened := wellFormedTask("REENTER", "shared.go")
	reopened.Status = ops.StatusDone
	foreign := wellFormedTask("INFLIGHT", "shared.go")
	state := makeState(reopened, foreign)

	proposed := []ops.Op{{
		Type:     ops.OpTransition,
		TargetID: "REENTER",
		Payload: ops.Payload{
			To: ops.StatusOpen,
		},
	}}
	err := decompose.CheckGraphIntroduction(state, proposed, validate.Options{Strict: true})
	require.NoError(t, err, "reopening a task back into a scope overlap with a foreign in-flight task must not be blocked")
}

func TestIntroductionTransitionIntoTerminalDoesNotWidenBaseline_REQ_LNGHZN_S10_T12(t *testing.T) {
	t.Parallel()
	incomplete := &materialize.Issue{
		ID:         "INCOMPLETE",
		Type:       "task",
		Status:     ops.StatusOpen,
		Title:      "INCOMPLETE",
		Provenance: materialize.Provenance{Confidence: "draft"},
	}
	state := makeState(incomplete)

	proposed := []ops.Op{{
		Type:     ops.OpTransition,
		TargetID: "INCOMPLETE",
		Payload: ops.Payload{
			To:      ops.StatusDone,
			Outcome: "Delivered with tests and a full review of the change",
		},
	}}

	err := decompose.CheckGraphIntroduction(state, proposed, validate.Options{Strict: true})
	require.NoError(t, err)
}

func TestIntroductionRefusesReopenBatchWithGenuinelyNewFinding_REQ_LNGHZN_S10_T12(t *testing.T) {
	t.Parallel()
	legacy := wellFormedTask("BATCH", "internal/batch.go")
	legacy.Status = ops.StatusDone
	state := makeState(legacy)

	proposed := []ops.Op{
		{
			Type:     ops.OpTransition,
			TargetID: "BATCH",
			Payload:  ops.Payload{To: ops.StatusOpen},
		},
		{
			Type:     ops.OpAmend,
			TargetID: "BATCH",
			Payload:  ops.Payload{Scope: []string{"[invalid"}},
		},
	}
	err := decompose.CheckGraphIntroduction(state, proposed, validate.Options{Strict: true})
	require.Error(t, err, "a batch that reopens AND introduces a genuinely new finding on the target must still be refused")
	assert.Contains(t, err.Error(), "invalid glob")
}

func TestCheckIntroductionDoesNotBlockOnE13_REQ_LNGHZN_S10_T5(t *testing.T) {
	t.Parallel()
	current := makeState(
		&materialize.Issue{
			ID:               "STORY-1",
			Type:             "story",
			DefinitionOfDone: "Deliver the vertical slice end to end, covering implementation and documentation.",
		},
		&materialize.Issue{
			ID:               "TSK-CODE",
			Type:             "task",
			Parent:           "STORY-1",
			Scope:            []string{"cmd/armature/flag.go (new)"},
			DefinitionOfDone: "The new flag is implemented and wired up.",
			Acceptance:       json.RawMessage(`["flag works as documented"]`),
		},
	)
	proposed := []ops.Op{{
		Type:     ops.OpCreate,
		TargetID: "TSK-DOCS",
		Payload: ops.Payload{
			NodeType:         "task",
			Parent:           "STORY-1",
			Scope:            []string{"docs/commands.md"},
			DefinitionOfDone: "docs/commands.md documents the new flag.",
			Acceptance:       json.RawMessage(`["docs/commands.md mentions the new flag"]`),
		},
	}}

	err := decompose.CheckGraphIntroduction(current, proposed, validate.Options{Strict: true})
	assert.NoError(t, err, "E13 is a plan-release gate, not a write-time refusal")
}
