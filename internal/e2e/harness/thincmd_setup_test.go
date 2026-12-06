package harness_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scullxbones/armature/internal/e2e/harness"
	"github.com/stretchr/testify/require"
)

// Black-box helpers drive only the built arm binary plus git and the filesystem.
// They do not import package main.

func armHuman(h *harness.Harness, dir string, args ...string) RunResult {
	return armFormat(h, dir, "human", args...)
}

func armFormat(h *harness.Harness, dir, format string, args ...string) RunResult {
	full := make([]string, 0, len(args)+4)
	full = append(full, "--format", format, "--repo", dir)
	full = append(full, args...)
	return execArm(dir, h.ArmBinPath, full...)
}

// RunResult is one arm invocation as a user sees it.
type RunResult struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

func (r RunResult) Combined() string {
	return r.Stdout + r.Stderr
}

func execArm(dir, binPath string, args ...string) RunResult {
	cmd := exec.CommandContext(context.Background(), binPath, args...)
	cmd.Dir = dir
	cmd.Env = envWithoutLogSlot()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			code = exitErr.ExitCode()
		} else {
			code = -1
			stderr.WriteString(err.Error())
		}
	}
	return RunResult{Stdout: stdout.String(), Stderr: stderr.String(), ExitCode: code}
}

func envWithoutLogSlot() []string {
	env := os.Environ()
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if strings.HasPrefix(kv, "ARM_LOG_SLOT=") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func requireExit(t *testing.T, res RunResult, code int) {
	t.Helper()
	if res.ExitCode != code {
		t.Fatalf("exit %d, want %d\nstdout:\n%s\nstderr:\n%s", res.ExitCode, code, res.Stdout, res.Stderr)
	}
}

func requireOK(t *testing.T, res RunResult) {
	t.Helper()
	requireExit(t, res, 0)
}

func requireFail(t *testing.T, res RunResult) {
	t.Helper()
	if res.ExitCode == 0 {
		t.Fatalf("expected non-zero exit\nstdout:\n%s\nstderr:\n%s", res.Stdout, res.Stderr)
	}
}

func requireText(t *testing.T, res RunResult, substr string) {
	t.Helper()
	if !strings.Contains(res.Combined(), substr) {
		t.Fatalf("output missing %q\nstdout:\n%s\nstderr:\n%s", substr, res.Stdout, res.Stderr)
	}
}

func gitOK(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "git %v failed in %s: %s", args, dir, out)
	return string(out)
}

func gitHead(t *testing.T, dir string) string {
	t.Helper()
	return strings.TrimSpace(gitOK(t, dir, "rev-parse", "HEAD"))
}

func gitBranch(t *testing.T, dir string) string {
	t.Helper()
	return strings.TrimSpace(gitOK(t, dir, "rev-parse", "--abbrev-ref", "HEAD"))
}

func openProject(t *testing.T) *harness.Harness {
	t.Helper()
	h := harness.New(t, buildArmBinary(t))
	requireOK(t, armHuman(h, h.WorkDir, "bootstrap"))
	requireOK(t, armHuman(h, h.WorkDir, "worker-init"))
	return h
}

func freshRepo(t *testing.T) *harness.Harness {
	t.Helper()
	return harness.New(t, buildArmBinary(t))
}

func taskIssue(id, scope string) map[string]any {
	return map[string]any{
		"id":         id,
		"title":      id + " task",
		"type":       "task",
		"source":     "src-e2e",
		"dod":        "scenario complete",
		"scope":      scope,
		"acceptance": []map[string]any{{"type": "test_passes"}},
	}
}

func writePlan(t *testing.T, dir string, issues []map[string]any) string {
	t.Helper()
	plan, err := json.Marshal(map[string]any{
		"version": 1,
		"title":   "thincmd scenarios",
		"issues":  issues,
	})
	require.NoError(t, err)
	path := filepath.Join(dir, "plan.json")
	require.NoError(t, os.WriteFile(path, plan, 0o600))
	return path
}

func applyPlan(t *testing.T, h *harness.Harness, issues []map[string]any) {
	t.Helper()
	path := writePlan(t, h.TempDir, issues)
	res := armHuman(h, h.WorkDir, "dag", "apply", "--plan", path)
	requireOK(t, res)
	requireText(t, res, "Applied")
}

func verifyIssues(t *testing.T, h *harness.Harness, ids ...string) {
	t.Helper()
	for _, id := range ids {
		res := armHuman(h, h.WorkDir, "dag", "transition", "--issue", id)
		requireOK(t, res)
		requireText(t, res, "verified")
	}
}

func applyVerified(t *testing.T, h *harness.Harness, issues []map[string]any) {
	t.Helper()
	applyPlan(t, h, issues)
	ids := make([]string, 0, len(issues))
	for _, issue := range issues {
		id, ok := issue["id"].(string)
		require.True(t, ok, "plan issue id must be a string")
		ids = append(ids, id)
	}
	verifyIssues(t, h, ids...)
}

func claimWorktree(t *testing.T, h *harness.Harness, id string) string {
	t.Helper()
	res := armHuman(h, h.WorkDir, "claim", id, "--worktree")
	requireOK(t, res)
	requireText(t, res, id)
	wt := filepath.Join(h.WorkDir, ".worktrees", id)
	require.DirExists(t, wt)
	return wt
}

func showField(t *testing.T, h *harness.Harness, dir, id, field string) string {
	t.Helper()
	requireOK(t, armHuman(h, dir, "materialize"))
	res := armHuman(h, dir, "show", "--issue", id, "--field", field)
	requireOK(t, res)
	return strings.TrimSpace(res.Stdout)
}

func recordAssessment(t *testing.T, h *harness.Harness, repo, id, base, tip, citePath string) {
	t.Helper()
	bundlePath := filepath.Join(h.TempDir, id+"-bundle.json")
	res := armHuman(h, repo, "review", "prepare", "--issue", id, "--base", base, "--head", tip, "--output", bundlePath)
	requireOK(t, res)
	bundleJSON, err := os.ReadFile(bundlePath)
	require.NoError(t, err)
	var bundle map[string]any
	require.NoError(t, json.Unmarshal(bundleJSON, &bundle))
	fps, ok := bundle["fingerprints"].(map[string]any)
	require.True(t, ok, "bundle fingerprints: %s", bundleJSON)
	assessment := map[string]any{
		"schema_version":       1,
		"bundle_id":            bundle["bundle_id"],
		"contract_fingerprint": fps["contract"],
		"delivery_fingerprint": fps["delivery"],
		"results": []map[string]any{{
			"id":        "definition_of_done",
			"status":    "satisfied",
			"rationale": "The scenario delivery satisfies the definition of done.",
			"citations": []map[string]any{{"path": citePath, "line": 1}},
		}, {
			"id":        "acceptance[0]",
			"status":    "satisfied",
			"rationale": "The declared test-passes criterion was met.",
			"citations": []map[string]any{{"path": citePath, "line": 1}},
		}},
	}
	raw, err := json.Marshal(assessment)
	require.NoError(t, err)
	assessmentPath := filepath.Join(h.TempDir, id+"-assessment.json")
	require.NoError(t, os.WriteFile(assessmentPath, raw, 0o600))
	res = armHuman(h, repo, "review", "record", "--issue", id, "--assessment", assessmentPath, "--bundle", bundlePath)
	requireOK(t, res)
	requireText(t, res, "recorded")
}

// promoteLeaf claims id, lands a commit on its worktree, records review, merges into main, and syncs.
func promoteLeaf(t *testing.T, h *harness.Harness, id, filename string) {
	t.Helper()
	base := gitHead(t, h.WorkDir)
	wt := claimWorktree(t, h, id)
	require.NoError(t, os.WriteFile(filepath.Join(wt, filename), []byte("package scenario\n"), 0o600))
	gitOK(t, wt, "add", filename)
	gitOK(t, wt, "commit", "-m", "feat: "+id)
	tip := gitHead(t, wt)
	feature := gitBranch(t, wt)
	res := armHuman(h, wt, "transition", "--issue", id, "--to", "in-progress")
	requireOK(t, res)
	res = armHuman(h, wt, "transition", "--issue", id, "--to", "done",
		"--force", "--skip-delivery-gate", "--branch", feature, "--outcome", "scenario completed for the black-box proof")
	requireOK(t, res)
	require.Equal(t, "done", showField(t, h, h.WorkDir, id, "status"))
	recordAssessment(t, h, wt, id, base, tip, filename)
	mainBranch := gitBranch(t, h.WorkDir)
	gitOK(t, h.WorkDir, "checkout", mainBranch)
	gitOK(t, h.WorkDir, "-c", "core.hooksPath=/dev/null", "merge", "--no-ff", feature, "-m", "Merge "+feature)
	gitOK(t, h.WorkDir, "push", "-u", "origin", mainBranch)
	res = armHuman(h, h.WorkDir, "sync", "--into", mainBranch)
	requireOK(t, res)
	require.Equal(t, "merged", showField(t, h, h.WorkDir, id, "status"))
}
