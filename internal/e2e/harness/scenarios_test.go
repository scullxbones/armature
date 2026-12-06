package harness_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/scullxbones/armature/internal/e2e/harness"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/portfake"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClaimRaceAndStaleReclaim_REQ_TOPTIER_S3_T2(t *testing.T) {
	t.Parallel()

	h := scenarioHarness(t, "RACE-001", "STALE-001")
	seedExpiredClaim(t, h, "STALE-001")
	workerA, workerB := scenarioWorkers(t, h)
	workers := []string{workerA, workerB}

	var raceResults [2]struct {
		out string
		err error
	}
	var wg sync.WaitGroup
	for i, worker := range workers {
		wg.Add(1)
		go func(i int, worker string) {
			defer wg.Done()
			raceResults[i].out, raceResults[i].err = h.RunArmIn(worker,
				"claim", "--repo", worker, "--issue", "RACE-001", "--worktree")
		}(i, worker)
	}
	wg.Wait()

	for _, result := range raceResults {
		require.NoError(t, result.err, "concurrent claim must fail only by losing the race: %s", result.out)
	}
	workerIDs := []string{
		gitConfigValue(t, workerA, "armature.worker-id"),
		gitConfigValue(t, workerB, "armature.worker-id"),
	}
	require.NotEqual(t, workerIDs[0], workerIDs[1], "the race needs two distinct workers")

	recoveryDir := bootstrapClone(t, h, "race-recovery")
	authoritativeOwner := replayClaimedBy(t, h, recoveryDir, "RACE-001")
	require.Contains(t, workerIDs, authoritativeOwner, "replay must choose exactly one race participant as owner")

	secondRecoveryDir := bootstrapClone(t, h, "race-recovery-second")
	assert.Equal(t, authoritativeOwner, replayClaimedBy(t, h, secondRecoveryDir, "RACE-001"), "independent replays must retain one authoritative winner")

	out, err := h.RunArmIn(workerB, "claim", "--repo", workerB, "--issue", "STALE-001", "--worktree")
	require.NoError(t, err, "reclaim after TTL expiry failed: %s", out)
	assert.Contains(t, out, "STALE-001")
}

func TestCoordinatorRecoveryResumesPartialWave_REQ_TOPTIER_S3_T2(t *testing.T) {
	t.Parallel()

	h := scenarioHarness(t, "WAVE-001", "WAVE-002")
	out, err := h.RunArm("worker-init", "--repo", h.WorkDir)
	require.NoError(t, err, "initial coordinator worker-init failed: %s", out)

	out, err = h.RunArm("claim", "--repo", h.WorkDir, "--issue", "WAVE-001", "--worktree")
	require.NoError(t, err, "initial wave dispatch failed: %s", out)
	assertScenarioStatus(t, h, h.WorkDir, "WAVE-001", "claimed")
	assertScenarioStatus(t, h, h.WorkDir, "WAVE-002", "open")

	recoveryDir := bootstrapClone(t, h, "recovery-coordinator")
	out, err = h.RunArmIn(recoveryDir, "worker-init", "--repo", recoveryDir)
	require.NoError(t, err, "recovery worker-init failed: %s", out)
	assertScenarioStatus(t, h, recoveryDir, "WAVE-001", "claimed")
	assertScenarioStatus(t, h, recoveryDir, "WAVE-002", "open")

	out, err = h.RunArmIn(recoveryDir, "claim", "--repo", recoveryDir, "--issue", "WAVE-002", "--worktree")
	require.NoError(t, err, "recovered coordinator must dispatch remaining wave item: %s", out)
	assertScenarioStatus(t, h, recoveryDir, "WAVE-002", "claimed")
	assertScenarioStatus(t, h, recoveryDir, "WAVE-001", "claimed")
}

func assertScenarioStatus(t *testing.T, h *harness.Harness, repo, issueID, want string) {
	t.Helper()
	out, err := h.RunArmIn(repo, "materialize", "--repo", repo)
	require.NoError(t, err, "materialize %s failed: %s", issueID, out)
	out, err = h.RunArmIn(repo, "show", "--repo", repo, "--issue", issueID, "--field", "status")
	require.NoError(t, err, "show status for %s failed: %s", issueID, out)
	assert.Equal(t, want, strings.TrimSpace(out), "materialized status for %s", issueID)
}

func bootstrapClone(t *testing.T, h *harness.Harness, name string) string {
	t.Helper()
	dir := filepath.Join(h.TempDir, name)
	require.NoError(t, h.Clone(name, dir))
	out, err := h.RunArmIn(dir, "bootstrap", "--repo", dir)
	require.NoError(t, err, "%s bootstrap failed: %s", name, out)
	return dir
}

func replayClaimedBy(t *testing.T, h *harness.Harness, repo, issueID string) string {
	t.Helper()
	out, err := h.RunArmIn(repo, "materialize", "--repo", repo)
	require.NoError(t, err, "materialize %s failed: %s", issueID, out)
	out, err = h.RunArmIn(repo, "show", "--repo", repo, "--issue", issueID, "--field", "claimed_by")
	require.NoError(t, err, "show claimed_by for %s failed: %s", issueID, out)
	return strings.TrimSpace(out)
}

func scenarioHarness(t *testing.T, issueIDs ...string) *harness.Harness {
	t.Helper()
	h := harness.New(t, buildArmBinary(t))
	out, err := h.RunArm("bootstrap", "--repo", h.WorkDir)
	require.NoError(t, err, "bootstrap failed: %s", out)

	issues := make([]map[string]any, 0, len(issueIDs))
	for _, issueID := range issueIDs {
		issues = append(issues, map[string]any{
			"id":         issueID,
			"title":      issueID + " scenario task",
			"type":       "task",
			"source":     "src-e2e",
			"dod":        "scenario complete",
			"scope":      "cmd/armature/" + issueID + ".go",
			"acceptance": []map[string]any{{"type": "test_passes"}},
		})
	}
	planData, err := json.Marshal(map[string]any{"version": 1, "title": "failure scenarios", "issues": issues})
	require.NoError(t, err)
	planPath := filepath.Join(h.TempDir, "scenario-plan.json")
	require.NoError(t, os.WriteFile(planPath, planData, 0o600))
	out, err = h.RunArm("dag", "apply", "--repo", h.WorkDir, "--plan", planPath)
	require.NoError(t, err, "dag apply failed: %s", out)
	for _, issueID := range issueIDs {
		out, err = h.RunArm("dag", "transition", "--repo", h.WorkDir, "--issue", issueID)
		require.NoError(t, err, "dag transition for %s failed: %s", issueID, out)
	}
	out, err = h.RunArm("push-ops", "--repo", h.WorkDir)
	require.NoError(t, err, "initial ops push failed: %s", out)
	return h
}

func scenarioWorkers(t *testing.T, h *harness.Harness) (string, string) {
	t.Helper()
	workerA := filepath.Join(h.TempDir, "worker-a")
	workerB := filepath.Join(h.TempDir, "worker-b")
	require.NoError(t, h.Clone("worker-a", workerA))
	require.NoError(t, h.Clone("worker-b", workerB))
	for _, worker := range []string{workerA, workerB} {
		out, err := h.RunArmIn(worker, "bootstrap", "--repo", worker)
		require.NoError(t, err, "worker bootstrap failed: %s", out)
		out, err = h.RunArmIn(worker, "worker-init", "--repo", worker)
		require.NoError(t, err, "worker-init failed: %s", out)
	}
	return workerA, workerB
}

func seedExpiredClaim(t *testing.T, h *harness.Harness, issueID string) {
	t.Helper()
	opsWorktree := filepath.Join(h.WorkDir, ".armature")
	logPath := filepath.Join(opsWorktree, "ops", "abandoned-worker.log")
	require.NoError(t, ops.AppendOp(portfake.IO(), logPath, ops.Op{
		Type:      ops.OpCreate,
		TargetID:  issueID,
		Timestamp: 1,
		WorkerID:  "abandoned-worker",
		Payload:   ops.Payload{NodeType: "task", Title: issueID + " expired-claim fixture"},
	}))
	require.NoError(t, ops.AppendOp(portfake.IO(), logPath, ops.Op{
		Type:      ops.OpClaim,
		TargetID:  issueID,
		Timestamp: 2,
		WorkerID:  "abandoned-worker",
		Payload:   ops.Payload{TTL: 1},
	}))
	gitRunInDir(t, opsWorktree, "add", "ops/abandoned-worker.log")
	gitRunInDir(t, opsWorktree, "commit", "-m", "test: seed expired claim")
	gitRunInDir(t, opsWorktree, "push", "origin", "_armature")
}
