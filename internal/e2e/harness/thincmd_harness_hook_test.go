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

func TestHarnessHookBlocksOutOfScopeAndFailOpens_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	applyVerified(t, h, []map[string]any{taskIssue("THIN-HH", "keep.txt")})
	wt := claimWorktree(t, h, "THIN-HH")
	gitDir := worktreeGitDir(t, wt)

	blocked := armHook(t, h, wt, "codex", hookEdit(filepath.Join(wt, "nope.txt")), "harness-hook")
	requireOK(t, blocked)
	requireText(t, blocked, `"decision":"block"`)
	requireText(t, blocked, "outside task scope")
	requireText(t, blocked, "nope.txt")

	allowed := armHook(t, h, wt, "codex", hookEdit(filepath.Join(wt, "keep.txt")), "harness-hook")
	requireOK(t, allowed)
	require.Contains(t, allowed.Stdout, `"decision":"approve"`)

	bad := armHook(t, h, wt, "codex", "{", "harness-hook")
	requireOK(t, bad)
	require.Contains(t, bad.Stderr, "failed to decode hook event")
	require.Empty(t, bad.Stdout)

	log, err := os.ReadFile(filepath.Join(gitDir, "armature-hook.log"))
	require.NoError(t, err)
	text := string(log)
	require.Contains(t, text, "decision:")
	require.Contains(t, text, "issue_id=THIN-HH")
	require.Contains(t, text, "event decode failed")
}

func hookEdit(path string) string {
	payload, err := json.Marshal(map[string]any{
		"hook_event_name": "PreToolUse",
		"tool_name":       "apply_patch",
		"tool_input": map[string]any{
			"changes": []any{map[string]any{"path": path}},
		},
	})
	if err != nil {
		panic(err)
	}
	return string(payload)
}

func worktreeGitDir(t *testing.T, wt string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(wt, ".git"))
	require.NoError(t, err)
	line := strings.TrimSpace(strings.TrimPrefix(string(data), "gitdir: "))
	if !filepath.IsAbs(line) {
		line = filepath.Join(wt, line)
	}
	return line
}

func armHook(t *testing.T, h *harness.Harness, dir, platform, stdin string, args ...string) RunResult {
	t.Helper()
	full := make([]string, 0, len(args)+4)
	full = append(full, "--format", "human", "--repo", dir)
	full = append(full, args...)
	cmd := exec.CommandContext(context.Background(), h.ArmBinPath, full...)
	cmd.Dir = dir
	cmd.Env = append(envWithoutLogSlot(), "ARMATURE_HOOK_PLATFORM="+platform)
	cmd.Stdin = strings.NewReader(stdin)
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
