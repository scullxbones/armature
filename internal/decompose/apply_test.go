package decompose

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scullxbones/armature/internal/clock"
	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/portfake"
	"github.com/scullxbones/armature/internal/sources"
	"github.com/scullxbones/armature/internal/validate"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParsePlan_ExamplesCompletedStory_REQ_TOPTIER_S8_T2(t *testing.T) {
	t.Parallel()

	path := filepath.Join("..", "..", "examples", "completed-story", "plan.json")
	plan, err := parsePlanFile(t, path)
	require.NoError(t, err, "examples/completed-story/plan.json must decode as arm dag apply --plan input")
	require.Len(t, plan.Issues, 2)

	assert.Equal(t, "", plan.Issues[0].Scope, "story with no paths uses an empty scope string, not []")
	assert.Equal(t,
		"README.md, docs/getting-started.md, scripts/quickstart_check.sh (new), .github/workflows/ci.yml",
		plan.Issues[1].Scope,
		"multi-path scope is a comma-space-separated string per PlanIssue.Scope")
	assert.Equal(t, []string{
		"README.md",
		"docs/getting-started.md",
		"scripts/quickstart_check.sh (new)",
		".github/workflows/ci.yml",
	}, strings.Split(plan.Issues[1].Scope, ", "))
}

func TestApplyPlan_SplitsCommaSeparatedScope(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	workerID := "worker-test"

	plan := &Plan{
		Version: 1,
		Title:   "Test Plan",
		Issues: []PlanIssue{
			{
				ID:         "PLAN-001",
				Title:      "Multi-scope issue",
				Type:       "task",
				Scope:      "internal/foo/bar.go, internal/baz/qux.go",
				DoD:        "Multi-scope issue is complete and tested",
				Acceptance: []byte(`[{"type":"test_passes"}]`),
				Source:     "src-test",
			},
		},
	}

	state := materialize.NewState()

	created, err := ApplyPlan(portfake.IO(), plan, dir, workerID, state, ApplyOptions{}, clock.System)
	require.NoError(t, err)
	assert.Len(t, created, 1)

	logPath := filepath.Join(dir, workerID+".log")
	readOps, err := ops.ReadLog(portfake.IO(), logPath)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(readOps), 1)
	assert.Equal(t, ops.OpCreate, readOps[0].Type)
	assert.Equal(t, []string{"internal/foo/bar.go", "internal/baz/qux.go"}, readOps[0].Payload.Scope,
		"comma-separated scope should be split into individual entries")
	assert.Equal(t, ops.OpSourceLink, readOps[1].Type)
	assert.Equal(t, "src-test", readOps[1].Payload.SourceID)
}

func TestApplyPlan_SingleScopeUnchanged(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	workerID := "worker-test"

	plan := &Plan{
		Version: 1,
		Title:   "Test Plan",
		Issues: []PlanIssue{
			{
				ID:         "PLAN-001",
				Title:      "Single-scope issue",
				Type:       "task",
				Scope:      "internal/foo/bar.go",
				DoD:        "Single-scope issue is complete and tested",
				Acceptance: []byte(`[{"type":"test_passes"}]`),
				Source:     "src-test",
			},
		},
	}

	state := materialize.NewState()

	created, err := ApplyPlan(portfake.IO(), plan, dir, workerID, state, ApplyOptions{}, clock.System)
	require.NoError(t, err)
	assert.Len(t, created, 1)

	logPath := filepath.Join(dir, workerID+".log")
	readOps, err := ops.ReadLog(portfake.IO(), logPath)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(readOps), 1)
	assert.Equal(t, []string{"internal/foo/bar.go"}, readOps[0].Payload.Scope,
		"single scope entry should remain as a single-element slice")
}

func TestApplyPlan_InjectsClockTimestamp(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	workerID := "worker-test"
	fixedTimestamp := int64(1234567890)

	plan := &Plan{
		Version: 1,
		Title:   "Test Plan",
		Issues: []PlanIssue{
			taskPlanIssue("PLAN-001", "Issue with injected clock"),
		},
	}

	state := materialize.NewState()
	fixedClock := func() int64 { return fixedTimestamp }

	created, err := ApplyPlan(portfake.IO(), plan, dir, workerID, state, ApplyOptions{}, fixedClock)
	require.NoError(t, err)
	assert.Len(t, created, 1)

	logPath := filepath.Join(dir, workerID+".log")
	readOps, err := ops.ReadLog(portfake.IO(), logPath)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(readOps), 1)
	assert.Equal(t, fixedTimestamp, readOps[0].Timestamp,
		"injected clock timestamp should appear in written op")
}

func TestApplyPlan_AppliesRootToTopLevelIssues(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	workerID := "worker-test"

	plan := &Plan{
		Version: 1,
		Title:   "Rooted plan",
		Issues: []PlanIssue{
			taskPlanIssue("PLAN-001", "Top-level task"),
		},
	}

	state := materialize.NewState()
	state.Issues["EPIC-001"] = &materialize.Issue{ID: "EPIC-001", Type: "epic", Status: ops.StatusOpen, Title: "Root epic"}
	created, err := ApplyPlan(portfake.IO(), plan, dir, workerID, state, ApplyOptions{Root: "EPIC-001"}, func() int64 { return 42 })
	require.NoError(t, err)
	assert.Len(t, created, 1)

	logPath := filepath.Join(dir, workerID+".log")
	readOps, err := ops.ReadLog(portfake.IO(), logPath)
	require.NoError(t, err)
	require.GreaterOrEqual(t, len(readOps), 1)
	assert.Equal(t, "EPIC-001", readOps[0].Payload.Parent)
}

func TestDryRunApplyPlan_ReturnsWouldCreate(t *testing.T) {
	t.Parallel()

	plan := &Plan{
		Version: 1,
		Title:   "Dry Run Plan",
		Issues: []PlanIssue{
			taskPlanIssue("PLAN-001", "New issue"),
			taskPlanIssue("PLAN-002", "Another issue"),
		},
	}
	state := materialize.NewState()

	result, err := DryRunApplyPlan(plan, state, ApplyOptions{})
	require.NoError(t, err)
	assert.Len(t, result, 2)
}

func TestDryRunApplyPlan_SkipsExisting(t *testing.T) {
	t.Parallel()

	plan := &Plan{
		Version: 1,
		Title:   "Plan with existing",
		Issues: []PlanIssue{
			taskPlanIssue("PLAN-001", "New issue"),
			taskPlanIssue("PLAN-EXISTING", "Already exists"),
		},
	}
	state := materialize.NewState()
	state.Issues["PLAN-EXISTING"] = &materialize.Issue{ID: "PLAN-EXISTING"}

	result, err := DryRunApplyPlan(plan, state, ApplyOptions{})
	require.NoError(t, err)
	assert.Len(t, result, 1)
	assert.Equal(t, "PLAN-001", result[0].ID)
}

func TestApplyRefusesUncitedPlan_REQ_LNGHZN_S10_T12(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	plan := &Plan{
		Version: 1,
		Title:   "Uncited plan",
		Issues: []PlanIssue{
			{ID: "PLAN-001", Title: "Task without source", Type: "task", DoD: "done"},
		},
	}
	state := materialize.NewState()

	created, err := ApplyPlan(portfake.IO(), plan, dir, "worker-test", state, ApplyOptions{}, clock.System)
	require.Error(t, err, "plans without per-issue source must fail apply")
	assert.Empty(t, created)
	assert.Contains(t, err.Error(), "source")
	assert.Contains(t, err.Error(), "PLAN-001")

	_, err = DryRunApplyPlan(plan, state, ApplyOptions{})
	require.Error(t, err, "dry-run must also refuse an uncited plan")
	assert.Contains(t, err.Error(), "source")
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

func TestValidateSourcesAndDryRun_RejectMalformedManifestEntries(t *testing.T) {
	t.Parallel()
	plan := &Plan{
		Version: 1,
		Title:   "Malformed manifest",
		Issues:  []PlanIssue{taskPlanIssue("PLAN-001", "Cited against a malformed source")},
	}
	cases := []struct {
		name     string
		manifest []byte
	}{
		{name: "non_object_entry", manifest: []byte(`{"entries":{"src":42}}`)},
		{name: "bad_last_synced", manifest: []byte(`{"entries":{"src":{"last_synced":"not-a-time"}}}`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			src := sourceSetFromJSON(t, tc.manifest)
			var decoded sources.Manifest
			require.Error(t, decoded.Unmarshal(tc.manifest), "sources.Manifest.Unmarshal must reject a malformed source entry")

			err := validateSources(plan, src)
			require.Error(t, err, "validateSources must reject a malformed source entry")
			assert.Contains(t, err.Error(), "parse source manifest")

			_, dryErr := DryRunApplyPlan(plan, materialize.NewState(), ApplyOptions{Sources: src})
			require.Error(t, dryErr, "DryRunApplyPlan must reject a malformed source entry")
			assert.Contains(t, dryErr.Error(), "parse source manifest")

			dir := t.TempDir()
			created, applyErr := ApplyPlan(portfake.IO(), plan, dir, "worker-test", materialize.NewState(), ApplyOptions{Sources: src}, clock.System)
			require.Error(t, applyErr, "ApplyPlan must reject a malformed source entry")
			assert.Contains(t, applyErr.Error(), "parse source manifest")
			assert.Empty(t, created)
			_, statErr := os.Stat(filepath.Join(dir, "worker-test.log"))
			assert.True(t, os.IsNotExist(statErr), "a refused apply must not write ops")
		})
	}
}

func TestApplyPlan_RefusesUnknownSourceWhenManifestProvided(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	plan := &Plan{
		Version: 1,
		Title:   "Fabricated source",
		Issues: []PlanIssue{{
			ID:         "PLAN-001",
			Title:      "Cited against a missing source",
			Type:       "task",
			Scope:      "internal/PLAN-001.go",
			DoD:        "Cited against a missing source is complete and tested",
			Acceptance: []byte(`[{"type":"test_passes"}]`),
			Source:     "00000000-0000-0000-0000-000000000001",
		}},
	}
	opts := ApplyOptions{Sources: sourceSetFromJSON(t, []byte(`{"entries":{"src-real":{"id":"src-real"}}}`))}
	created, err := ApplyPlan(portfake.IO(), plan, dir, "worker-test", materialize.NewState(), opts, clock.System)
	require.Error(t, err, "apply must refuse a source ID that is not in the manifest")
	assert.Empty(t, created)
	assert.Contains(t, err.Error(), "00000000-0000-0000-0000-000000000001")
	_, statErr := os.Stat(filepath.Join(dir, "worker-test.log"))
	assert.True(t, os.IsNotExist(statErr), "a refused apply must not land an uncited create")

	_, err = DryRunApplyPlan(plan, materialize.NewState(), opts)
	require.Error(t, err, "dry-run must also refuse an unknown source")
	assert.Contains(t, err.Error(), "00000000-0000-0000-0000-000000000001")
}

func TestApplyPlan_WritesCreateAndSourceLinkAtomically(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	plan := &Plan{
		Version: 1,
		Title:   "Atomic plan",
		Issues: []PlanIssue{
			taskPlanIssue("PLAN-001", "First"),
			taskPlanIssue("PLAN-002", "Second"),
		},
	}
	created, err := ApplyPlan(portfake.IO(), plan, dir, "worker-test", materialize.NewState(), ApplyOptions{}, clock.System)
	require.NoError(t, err)
	assert.Len(t, created, 2)

	readOps, err := ops.ReadLog(portfake.IO(), filepath.Join(dir, "worker-test.log"))
	require.NoError(t, err)
	types := make([]string, 0, len(readOps))
	for _, op := range readOps {
		types = append(types, op.Type)
	}
	assert.Equal(t, []string{ops.OpCreate, ops.OpSourceLink, ops.OpCreate, ops.OpSourceLink}, types,
		"create + source_link for every issue must land together in the worker log")
}

func TestApplyPlan_UsesRealAppenderWhenUnset(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	plan := &Plan{
		Version: 1,
		Title:   "Default appender",
		Issues:  []PlanIssue{taskPlanIssue("PLAN-001", "Only")},
	}
	created, err := ApplyPlan(portfake.IO(), plan, dir, "worker-test", materialize.NewState(), ApplyOptions{}, clock.System)
	require.NoError(t, err)
	assert.Len(t, created, 1)
	data, readErr := os.ReadFile(filepath.Join(dir, "worker-test.log"))
	require.NoError(t, readErr, "ApplyPlan must write the worker log through ops.AppendOps")
	assert.Contains(t, string(data), ops.OpCreate)
}

func TestApplyPlan_FailedAppendLeavesNoPartialLog(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "worker-test.log")
	require.NoError(t, os.Mkdir(logPath, 0755))

	plan := &Plan{
		Version: 1,
		Title:   "Failing plan",
		Issues:  []PlanIssue{taskPlanIssue("PLAN-001", "Only")},
	}
	created, err := ApplyPlan(portfake.IO(), plan, dir, "worker-test", materialize.NewState(), ApplyOptions{}, clock.System)
	require.Error(t, err)
	assert.Empty(t, created)
	assert.Contains(t, err.Error(), "append plan ops")
	entries, readErr := os.ReadDir(logPath)
	require.NoError(t, readErr)
	assert.Empty(t, entries, "a failed atomic append must not leave an uncited create")
}

func TestValidatePlan_DoesNotWarnOnInvalidType_REQ_NXTTN_S2_T2(t *testing.T) {
	t.Parallel()

	plan := &Plan{
		Version: 1,
		Title:   "Plan with invalid type",
		Issues: []PlanIssue{
			{ID: "PLAN-001", Title: "Valid task", Type: "task", DoD: "definition"},
			{ID: "PLAN-002", Title: "Invalid behavior type", Type: "behavior", DoD: "definition"},
		},
	}

	warnings := validatePlan(plan)
	assert.Empty(t, warnings, "invalid type should not be reported as an advisory warning")
}

func TestApplyPlan_InvalidType_AlwaysFatal(t *testing.T) {
	t.Parallel()

	plan := &Plan{
		Version: 1,
		Title:   "Plan with invalid type",
		Issues: []PlanIssue{
			{ID: "PLAN-002", Title: "Invalid behavior type", Type: "behavior", DoD: "definition", Source: "src-test"},
		},
	}
	state := materialize.NewState()
	dir := t.TempDir()

	created, err := ApplyPlan(portfake.IO(), plan, dir, "worker-1", state, ApplyOptions{}, clock.System)
	require.Error(t, err)
	assert.Empty(t, created)
	assert.Contains(t, err.Error(), "invalid type")
	assert.Contains(t, err.Error(), "PLAN-002")
}

func TestDryRunApplyPlan_InvalidType_AlwaysFatal(t *testing.T) {
	t.Parallel()

	plan := &Plan{
		Version: 1,
		Title:   "Plan with invalid type",
		Issues: []PlanIssue{
			{ID: "PLAN-002", Title: "Invalid behavior type", Type: "behavior", DoD: "definition"},
		},
	}
	state := materialize.NewState()

	_, err := DryRunApplyPlan(plan, state, ApplyOptions{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid type")
}

func TestApplyPlan_ReturnsAppendedCreateIDs_REQ_AOC_S2_T4(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	state := materialize.NewState()
	state.Issues["FOREIGN-001"] = &materialize.Issue{
		ID:     "FOREIGN-001",
		Title:  "Other worker",
		Type:   "task",
		Status: ops.StatusOpen,
	}
	plan := &Plan{
		Version: 1,
		Title:   "This apply",
		Issues: []PlanIssue{
			taskPlanIssue("PLAN-001", "Mine"),
			taskPlanIssue("FOREIGN-001", "Already exists"),
		},
	}
	created, err := ApplyPlan(portfake.IO(), plan, dir, "worker-test", state, ApplyOptions{}, clock.System)
	require.NoError(t, err)
	require.Len(t, created, 1)
	assert.Equal(t, "PLAN-001", created[0].ID)
	assert.Equal(t, "Mine", created[0].Title)
	assert.Equal(t, "task", created[0].Type)
	assert.Equal(t, ops.StatusOpen, created[0].Status)

	state.Issues["RACE-001"] = &materialize.Issue{ID: "RACE-001", Title: "Parallel create"}
	assert.Equal(t, []string{"PLAN-001"}, []string{created[0].ID})
}
