package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scullxbones/armature/internal/gittest"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testAcceptance = `[{"type":"test_passes","cmd":"go test"}]`

func createOverlappingTask(t *testing.T, repo, id, dod string) {
	t.Helper()
	ctx := getTestContext(t, repo)
	workerID, logPath, err := resolveWorkerAndLog(ctx)
	require.NoError(t, err)
	err = appendRawCreate(logPath, workerID, id, dod, "internal/ops/*.go")
	require.NoError(t, err)
}

func TestValidateStrictDefault_REQ_LNGHZN_S10_T4(t *testing.T) {
	t.Parallel()
	repo := gittest.InitWithOrigin(t).Dir
	run(t, repo, "git", "commit", "--allow-empty", "-m", "init")
	_, err := runTrls(t, repo, "bootstrap")
	require.NoError(t, err)
	_, err = runTrls(t, repo, "worker-init")
	require.NoError(t, err)

	createOverlappingTask(t, repo, "tsk-a", "Implement ops overlap case")
	createOverlappingTask(t, repo, "tsk-b", "Implement sibling ops overlap")

	out, err := runTrls(t, repo, "validate", "--format", "human")
	require.Error(t, err, "default validate must fail closed when warnings exist")
	assert.Contains(t, err.Error(), "validation failed")
	assert.Contains(t, err.Error(), "warning(s)", "strict failure must distinguish promoted W-codes from E-codes")
	assert.Contains(t, out, "WARNING: scope overlap")
	assert.NotContains(t, out, "ERROR: scope overlap")

	_, err = runTrls(t, repo, "link", "--source", "tsk-b", "--dep", "tsk-a")
	require.NoError(t, err)

	out, err = runTrls(t, repo, "validate", "--format", "human")
	require.NoError(t, err, "serialized overlap must be green")
	lines := nonEmptyLines(out)
	require.Len(t, lines, 1, "green output must be a single summary line, got %q", out)
	assert.True(t, strings.HasPrefix(lines[0], "OK:"), "summary must start with OK:, got %q", lines[0])
	assert.NotContains(t, out, "WARNING:")
	assert.NotContains(t, out, "INFO:")
	assert.NotContains(t, out, "ERROR:")
}

func TestValidateRejectsScopedFlags_REQ_LNGHZN_S10_T4(t *testing.T) {
	t.Parallel()
	repo := gittest.InitWithOrigin(t).Dir
	run(t, repo, "git", "commit", "--allow-empty", "-m", "init")
	_, err := runTrls(t, repo, "bootstrap")
	require.NoError(t, err)
	_, err = runTrls(t, repo, "worker-init")
	require.NoError(t, err)

	_, err = runTrls(t, repo, "validate", "--scope", "EPIC-001")
	require.Error(t, err, "D7: --scope is a rejected partial-validation escape hatch")
	assert.Contains(t, err.Error(), "unknown flag: --scope")

	_, err = runTrls(t, repo, "validate", "--parent", "EPIC-001")
	require.Error(t, err, "D7: --parent is a rejected partial-validation escape hatch")
	assert.Contains(t, err.Error(), "unknown flag: --parent")
}

func TestValidateStrictFalseShowsWarnings_REQ_LNGHZN_S10_T4(t *testing.T) {
	t.Parallel()
	repo := gittest.InitWithOrigin(t).Dir
	run(t, repo, "git", "commit", "--allow-empty", "-m", "init")
	_, err := runTrls(t, repo, "bootstrap")
	require.NoError(t, err)
	_, err = runTrls(t, repo, "worker-init")
	require.NoError(t, err)

	createOverlappingTask(t, repo, "tsk-a", "Implement ops overlap case")
	createOverlappingTask(t, repo, "tsk-b", "Implement sibling ops overlap")

	out, err := runTrls(t, repo, "validate", "--strict=false", "--format", "human")
	require.NoError(t, err, "--strict=false must keep warnings as warnings (exit 0)")
	assert.Contains(t, out, "WARNING: scope overlap", "--strict=false human output must list warning-level findings")
	assert.NotContains(t, out, "ERROR: scope overlap")
}

func TestValidateJSONKeepsWarningBuckets_REQ_LNGHZN_S10_T4(t *testing.T) {
	t.Parallel()
	repo := gittest.InitWithOrigin(t).Dir
	run(t, repo, "git", "commit", "--allow-empty", "-m", "init")
	_, err := runTrls(t, repo, "bootstrap")
	require.NoError(t, err)
	_, err = runTrls(t, repo, "worker-init")
	require.NoError(t, err)

	createOverlappingTask(t, repo, "tsk-a", "Implement ops overlap case")
	createOverlappingTask(t, repo, "tsk-b", "Implement sibling ops overlap")

	out, err := runTrls(t, repo, "validate", "--format", "json")
	require.Error(t, err, "default-strict JSON must fail closed on warnings")
	assert.Contains(t, out, `"warnings"`)
	assert.Contains(t, out, "scope overlap")
	assert.NotContains(t, out, `"errors": [
    "scope overlap`)
}

func TestValidate_MalformedGlobYieldsE10Envelope_REQ_NOCOMMENTS(t *testing.T) {
	t.Parallel()
	repo := gittest.InitWithOrigin(t).Dir
	run(t, repo, "git", "commit", "--allow-empty", "-m", "init")
	_, err := runTrls(t, repo, "bootstrap")
	require.NoError(t, err)
	_, err = runTrls(t, repo, "worker-init")
	require.NoError(t, err)

	ctx := getTestContext(t, repo)
	workerID, logPath, err := resolveWorkerAndLog(ctx)
	require.NoError(t, err)
	require.NoError(t, appendRawCreate(logPath, workerID, "tsk-bad-glob", "Bad glob task", "["))
	longDoD := strings.Repeat("x", 501)
	require.NoError(t, appendRawCreate(logPath, workerID, "tsk-e9", longDoD, "internal/ops/*.go"))

	stdout := new(bytes.Buffer)
	code := executeThenHandleRootError(t, stdout, new(bytes.Buffer), "validate", "--repo", repo, "--format", "json")
	assert.Equal(t, 1, code, "graph findings still fail closed")
	payload := assertSingleJSONObject(t, stdout.String())
	_, hasCommandFailure := payload["error"]
	assert.False(t, hasCommandFailure, "ExpandGlobs must not turn graph findings into a Command Failure")

	decoded := decodeContractEnvelope(t, stdout.String(), "findings")
	var findings []validateFindingRow
	require.NoError(t, json.Unmarshal(decoded["findings"], &findings))
	var sawE10, sawE9 bool
	for _, f := range findings {
		if f.Rule == "E10" && strings.Contains(f.Message, "invalid glob") && strings.Contains(f.Message, "tsk-bad-glob") {
			sawE10 = true
		}
		if f.Rule == "E9" && strings.Contains(f.Message, "definition_of_done exceeds") {
			sawE9 = true
		}
	}
	assert.True(t, sawE10, "malformed glob must emit E10, got %#v", findings)
	assert.True(t, sawE9, "unrelated graph findings must still be reported, got %#v", findings)

	agentOut := new(bytes.Buffer)
	code = executeThenHandleRootError(t, agentOut, new(bytes.Buffer), "validate", "--repo", repo, "--format", "agent")
	assert.Equal(t, 1, code)
	assert.NotContains(t, agentOut.String(), `"code":"GENERAL-1"`)
	assert.NotContains(t, agentOut.String(), "Error [GENERAL-1]")
	agentDecoded := decodeContractEnvelope(t, agentOut.String(), "findings")
	var agentFindings []validateFindingRow
	require.NoError(t, json.Unmarshal(agentDecoded["findings"], &agentFindings))
	sawE10, sawE9 = false, false
	for _, f := range agentFindings {
		if f.Rule == "E10" {
			sawE10 = true
		}
		if f.Rule == "E9" {
			sawE9 = true
		}
	}
	assert.True(t, sawE10 && sawE9, "agent envelope must include E10 and E9, got %#v", agentFindings)
}

func TestValidateJSONIncludesSnapshotWarnings_REQ_AOC_S2_T4(t *testing.T) {
	t.Parallel()
	repo := gittest.InitWithOrigin(t).Dir
	run(t, repo, "git", "commit", "--allow-empty", "-m", "init")
	_, err := runTrls(t, repo, "bootstrap")
	require.NoError(t, err)
	_, err = runTrls(t, repo, "worker-init")
	require.NoError(t, err)

	ctx := getTestContext(t, repo)
	logPath := filepath.Join(ctx.IssuesDir, "ops", "alice.log")
	opLine := `["create","excluded-1",1000,"bob",{"title":"Excluded","type":"task","scope":[],"context_files":[]}]` + "\n"
	require.NoError(t, os.WriteFile(logPath, []byte(opLine), 0644))

	out, err := runTrls(t, repo, "validate", "--format", "json", "--strict=false")
	require.NoError(t, err, "--strict=false keeps snapshot warnings as warnings")
	decoded := decodeContractEnvelope(t, out, "findings")
	var count int
	require.NoError(t, json.Unmarshal(decoded["count"], &count))
	assert.Greater(t, count, 0, "excluded ops must not produce a falsely clean count:0")

	var findings []validateFindingRow
	require.NoError(t, json.Unmarshal(decoded["findings"], &findings))
	found := false
	for _, f := range findings {
		if strings.Contains(strings.ToLower(f.Message), "mismatch") {
			found = true
			assert.Equal(t, "warning", f.Severity)
			assert.Equal(t, snapshotFindingRule, f.Rule)
		}
	}
	assert.True(t, found, "envelope findings must include the snapshot warning, got %#v", findings)

	var warnings []string
	require.NoError(t, json.Unmarshal(decoded["warnings"], &warnings))
	assert.NotEmpty(t, warnings)

	out, err = runTrls(t, repo, "validate", "--format", "json")
	require.Error(t, err, "default-strict validate must fail when materialization excluded ops")
	decoded = decodeContractEnvelope(t, out, "findings")
	require.NoError(t, json.Unmarshal(decoded["count"], &count))
	assert.Greater(t, count, 0)
}

func TestValidateJSONSnapshotWarningsStayOffStderr_REQ_AOC_S2_T4(t *testing.T) {
	t.Parallel()
	repo := gittest.InitWithOrigin(t).Dir
	run(t, repo, "git", "commit", "--allow-empty", "-m", "init")
	_, err := runTrls(t, repo, "bootstrap")
	require.NoError(t, err)
	_, err = runTrls(t, repo, "worker-init")
	require.NoError(t, err)

	ctx := getTestContext(t, repo)
	logPath := filepath.Join(ctx.IssuesDir, "ops", "alice.log")
	opLine := `["create","excluded-1",1000,"bob",{"title":"Excluded","type":"task","scope":[],"context_files":[]}]` + "\n"
	require.NoError(t, os.WriteFile(logPath, []byte(opLine), 0644))

	out, stderr, err := runTrlsWithStderr(t, repo, "validate", "--format", "json", "--strict=false")
	require.NoError(t, err)
	decodeContractEnvelope(t, out, "findings")
	assert.NotContains(t, stderr, "warning:", "structured validate must not duplicate snapshot findings on stderr")

	_, humanErr, err := runTrlsWithStderr(t, repo, "validate", "--format", "human", "--strict=false")
	require.NoError(t, err)
	assert.Contains(t, humanErr, "warning:", "human validate still reports snapshot warnings on stderr")
}

func TestValidateStrictFalsePrintsInfos_REQ_LNGHZN_S10_T4(t *testing.T) {
	t.Parallel()
	repo := setupRepoWithTask(t)
	_, err := runTrls(t, repo, "amend", "--issue", "task-01",
		"--scope", "nonexistent/file.go",
		"--acceptance", testAcceptance,
	)
	require.NoError(t, err)

	out, err := runTrls(t, repo, "validate", "--strict=false", "--format", "human")
	require.NoError(t, err)
	assert.Contains(t, out, "INFO: phantom scope", "--strict=false human output must list INFO findings")
}

func TestValidateNonStrictStillFailsOnErrors_REQ_LNGHZN_S10_T4(t *testing.T) {
	t.Parallel()
	repo := gittest.InitWithOrigin(t).Dir
	run(t, repo, "git", "commit", "--allow-empty", "-m", "init")
	_, err := runTrls(t, repo, "bootstrap")
	require.NoError(t, err)
	_, err = runTrls(t, repo, "worker-init")
	require.NoError(t, err)

	longDoD := strings.Repeat("x", 501)
	ctx := getTestContext(t, repo)
	workerID, logPath, err := resolveWorkerAndLog(ctx)
	require.NoError(t, err)
	require.NoError(t, appendRawCreate(logPath, workerID, "tsk-e9", longDoD, "internal/ops/*.go"))

	out, err := runTrls(t, repo, "validate", "--strict=false", "--format", "human")
	require.Error(t, err, "--strict=false must still fail closed on E-codes")
	assert.Contains(t, err.Error(), "validation failed")
	assert.Contains(t, out, "ERROR:")
	assert.Contains(t, out, "definition_of_done exceeds")
}

func TestValidateCiRejectsStrictFalse_REQ_LNGHZN_S10_T4(t *testing.T) {
	t.Parallel()
	repo := setupRepoWithTask(t)
	_, err := runTrls(t, repo, "validate", "--ci", "--strict=false")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "--ci")
	assert.Contains(t, err.Error(), "--strict=false")
}

func nonEmptyLines(s string) []string {
	var lines []string
	for _, line := range strings.Split(s, "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func TestIntroductionReplaysSortedOps_REQ_LNGHZN_S10_T12(t *testing.T) {
	t.Parallel()
	repo := gittest.InitWithOrigin(t).Dir
	run(t, repo, "git", "commit", "--allow-empty", "-m", "init")
	_, err := runTrls(t, repo, "bootstrap")
	require.NoError(t, err)
	_, err = runTrls(t, repo, "worker-init")
	require.NoError(t, err)

	ctx := getTestContext(t, repo)
	opsDir := filepath.Join(ctx.IssuesDir, "ops")
	ts := nowEpoch()

	plantSortedReplayCreate := func(logPath, workerID, id, scope string) {
		t.Helper()
		require.NoError(t, ops.AppendOp(armIO(), logPath, ops.Op{
			Type:      ops.OpCreate,
			TargetID:  id,
			Timestamp: ts,
			WorkerID:  workerID,
			Payload: ops.Payload{
				Title:            id,
				NodeType:         "task",
				Scope:            []string{scope},
				DefinitionOfDone: "Task " + id + " is complete and tested",
				Acceptance:       json.RawMessage(testAcceptance),
				Confidence:       "draft",
			},
		}))
	}

	bLog := filepath.Join(opsDir, "aaa-worker.log")
	plantSortedReplayCreate(bLog, "aaa-worker", "cycle-b", "cmd/armature/cycle_b.go")
	require.NoError(t, ops.AppendOp(armIO(), bLog, ops.Op{
		Type:      ops.OpLink,
		TargetID:  "cycle-a",
		Timestamp: ts,
		WorkerID:  "aaa-worker",
		Payload:   ops.Payload{Dep: "cycle-b", Rel: "blocked_by"},
	}))

	aLog := filepath.Join(opsDir, "zzz-worker.log")
	plantSortedReplayCreate(aLog, "zzz-worker", "cycle-a", "cmd/armature/cycle_a.go")

	_, err = runTrls(t, repo, "link", "--source", "cycle-b", "--dep", "cycle-a")
	require.Error(t, err, "Introduction must refuse a cycle that sorted+rolled-up validate would report")
	assert.Contains(t, err.Error(), "cycle")
}

func TestCLIRejectsMalformedSourceManifestEntries(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		raw  string
	}{
		{name: "non_object_entry", raw: `{"entries":{"src":42}}`},
		{name: "garbage_last_synced", raw: `{"entries":{"src":{"last_synced":"garbage"}}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo := gittest.InitWithOrigin(t).Dir
			run(t, repo, "git", "commit", "--allow-empty", "-m", "init")
			_, err := runTrls(t, repo, "bootstrap")
			require.NoError(t, err)
			_, err = runTrls(t, repo, "worker-init")
			require.NoError(t, err)

			ctx := getTestContext(t, repo)
			srcDir := filepath.Join(ctx.IssuesDir, "sources")
			require.NoError(t, os.MkdirAll(srcDir, 0o750))
			require.NoError(t, os.WriteFile(filepath.Join(srcDir, "manifest.json"), []byte(tc.raw), 0o600))

			out, err := runTrls(t, repo, "validate", "--format", "human")
			require.Error(t, err)
			combined := out + err.Error()
			assert.Contains(t, combined, "citation check skipped: cannot parse source manifest:")
			assert.NotContains(t, combined, "uncited node")

			planFile := filepath.Join(t.TempDir(), "plan.json")
			plan := `{"version":1,"title":"Malformed manifest","issues":[{` +
				`"id":"PLAN-001","title":"Cited against a malformed source","type":"task",` +
				`"source":"src","scope":"internal/PLAN-001.go",` +
				`"dod":"Cited against a malformed source is complete and tested",` +
				`"acceptance":[{"type":"test_passes"}]}]}`
			require.NoError(t, os.WriteFile(planFile, []byte(plan), 0o644))

			_, dryErr := runTrls(t, repo, "dag", "apply", "--plan", planFile, "--dry-run")
			require.Error(t, dryErr)
			assert.Contains(t, dryErr.Error(), "parse source manifest")

			_, applyErr := runTrls(t, repo, "dag", "apply", "--plan", planFile)
			require.Error(t, applyErr)
			assert.Contains(t, applyErr.Error(), "parse source manifest")

			entries, readErr := os.ReadDir(filepath.Join(ctx.IssuesDir, "ops"))
			require.NoError(t, readErr)
			for _, e := range entries {
				if strings.HasSuffix(e.Name(), ".log") {
					data, fileErr := os.ReadFile(filepath.Join(ctx.IssuesDir, "ops", e.Name()))
					require.NoError(t, fileErr)
					assert.NotContains(t, string(data), "source_link")
					assert.NotContains(t, string(data), "PLAN-001")
				}
			}
		})
	}
}
