package harnesshook

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/scullxbones/armature/internal/gitoid"
	"github.com/scullxbones/armature/internal/gittest"
	"github.com/scullxbones/armature/internal/portfake"

	"github.com/scullxbones/armature/internal/clock"
	"github.com/scullxbones/armature/internal/testexec"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestActivityTruncateOutputShort_REQ_EXECEV_T1(t *testing.T) {
	t.Parallel()
	output := []byte("short output")
	result := truncateOutput(output)

	assert.Equal(t, "short output", result.Head)
	assert.Equal(t, "", result.Tail)
	assert.NotEmpty(t, result.Hash)
}

func TestActivityTruncateOutputExactBoundary_REQ_EXECEV_T1(t *testing.T) {
	t.Parallel()
	output := make([]byte, maxOutputChunkSize*2)
	for i := range output {
		output[i] = 'a'
	}

	result := truncateOutput(output)

	assert.Equal(t, string(output), result.Head)
	assert.Equal(t, "", result.Tail)
}

func TestActivityTruncateOutputLong_REQ_EXECEV_T1(t *testing.T) {
	t.Parallel()
	totalSize := maxOutputChunkSize * 3
	output := make([]byte, totalSize)

	for i := range maxOutputChunkSize {
		output[i] = 'H'
	}
	for i := maxOutputChunkSize; i < totalSize-maxOutputChunkSize; i++ {
		output[i] = 'M'
	}
	for i := totalSize - maxOutputChunkSize; i < totalSize; i++ {
		output[i] = 'T'
	}

	result := truncateOutput(output)

	assert.Len(t, result.Head, maxOutputChunkSize)
	assert.True(t, strings.Contains(result.Head, "H"))

	assert.Len(t, result.Tail, maxOutputChunkSize)
	assert.True(t, strings.Contains(result.Tail, "T"))

	expectedHash := fmt.Sprintf("%x", sha256.Sum256(output))
	assert.Equal(t, expectedHash, result.Hash)
}

func TestActivityGetWorktreeHEAD_REQ_EXECEV_T1(t *testing.T) {
	t.Parallel()
	gitDir := initTestGitRepo(t)

	revParseCmd := exec.CommandContext(context.Background(), "git", "--git-dir="+gitDir, "rev-parse", "HEAD")
	expectedOut, err := revParseCmd.Output()
	require.NoError(t, err)
	expected := strings.TrimSpace(string(expectedOut))

	sha, err := getWorktreeHEAD(portfake.IO(), gitDir)
	require.NoError(t, err)
	assert.Equal(t, expected, sha)
}

func TestActivityGetWorktreeHEADDetached_REQ_EXECEV_T1(t *testing.T) {
	t.Parallel()
	gitDir := t.TempDir()

	shaValue := gitoid.PadSHA1("abcdef1234567890")
	headPath := filepath.Join(gitDir, "HEAD")
	require.NoError(t, os.WriteFile(headPath, []byte(shaValue+"\n"), 0o600))

	sha, err := getWorktreeHEAD(portfake.IO(), gitDir)

	require.NoError(t, err)
	assert.Equal(t, shaValue, sha)
}

func TestActivityAppendActivityCreatesLog_REQ_EXECEV_T1(t *testing.T) {
	t.Parallel()
	gitDir := t.TempDir()

	shaValue := gitoid.PadSHA1("1234567890abcdef")
	headPath := filepath.Join(gitDir, "HEAD")
	require.NoError(t, os.WriteFile(headPath, []byte(shaValue+"\n"), 0o600))

	command := "echo hello"
	exitCode := 0
	output := []byte("hello\n")

	err := AppendActivity(portfake.IO(), gitDir, command, exitCode, true, output)

	require.NoError(t, err)

	logPath := filepath.Join(gitDir, "armature-activity.log")
	content, err := os.ReadFile(logPath)
	require.NoError(t, err)

	logContent := string(content)
	assert.Contains(t, logContent, `"command"`)
	assert.Contains(t, logContent, `"exit_code":0`)
	assert.Contains(t, logContent, shaValue)

	var decoded map[string]any
	require.NoError(t, json.Unmarshal(bytes.TrimSpace(content), &decoded), "activity log line must be valid JSON (JSONL format)")
}

func TestActivityAppendActivityMultipleEntries_REQ_EXECEV_T1(t *testing.T) {
	t.Parallel()
	gitDir := t.TempDir()

	shaValue := gitoid.PadSHA1("1234567890abcdef")
	headPath := filepath.Join(gitDir, "HEAD")
	require.NoError(t, os.WriteFile(headPath, []byte(shaValue+"\n"), 0o600))

	for i := range 3 {
		command := fmt.Sprintf("command %d", i)
		exitCode := i
		output := []byte(fmt.Sprintf("output %d", i))

		err := AppendActivity(portfake.IO(), gitDir, command, exitCode, true, output)
		require.NoError(t, err)
	}

	logPath := filepath.Join(gitDir, "armature-activity.log")
	content, err := os.ReadFile(logPath)
	require.NoError(t, err)

	lines := strings.Split(string(content), "\n")
	var nonEmptyLines []string
	for _, line := range lines {
		if strings.TrimSpace(line) != "" {
			nonEmptyLines = append(nonEmptyLines, line)
		}
	}

	assert.Len(t, nonEmptyLines, 3)
	for i := range 3 {
		assert.Contains(t, nonEmptyLines[i], fmt.Sprintf("command %d", i))
		assert.Contains(t, nonEmptyLines[i], fmt.Sprintf(`"exit_code":%d`, i))
	}
}

func TestActivityEnvVarKillSwitchHasNoEffect_REQ_EXECEV_T1(t *testing.T) {
	gitDir := t.TempDir()

	shaValue := gitoid.PadSHA1("1234567890abcdef")
	headPath := filepath.Join(gitDir, "HEAD")
	require.NoError(t, os.WriteFile(headPath, []byte(shaValue+"\n"), 0o600))

	t.Setenv("ARMATURE_DISABLE_ACTIVITY_LOGGING", "true")

	err := AppendActivity(portfake.IO(), gitDir, "echo hello", 0, true, []byte("hello\n"))
	require.NoError(t, err)

	logPath := filepath.Join(gitDir, "armature-activity.log")
	_, err = os.ReadFile(logPath)
	assert.NoError(t, err, "activity log should be created; ARMATURE_DISABLE_ACTIVITY_LOGGING must not disable capture")
}

func initTestGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	isolated := []string{
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@test.com",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@test.com",
	}
	runGit := func(args ...string) {
		t.Helper()
		fullArgs := append([]string{"-C", dir, "-c", "commit.gpgsign=false"}, args...)
		cmd := exec.CommandContext(context.Background(), "git", fullArgs...)
		cmd.Env = overlayTestEnv(os.Environ(), isolated)
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, "git %v failed: %s", args, out)
	}
	require.NoError(t, gittest.GitInitMain(dir, isolated...))
	runGit("commit", "--allow-empty", "-m", "initial")
	return filepath.Join(dir, ".git")
}

func TestInitTestGitRepoIgnoresGlobalInitTemplateDir(t *testing.T) {
	template := t.TempDir()
	hooks := filepath.Join(template, "hooks")
	require.NoError(t, os.MkdirAll(hooks, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(hooks, "pre-commit"), []byte("#!/bin/sh\necho template-hook-ran >&2\nexit 1\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(hooks, "post-commit"), []byte("#!/bin/sh\necho template-hook-ran >&2\nexit 1\n"), 0o644))

	cfg := filepath.Join(t.TempDir(), "gitconfig")
	set := exec.CommandContext(context.Background(), "git", "config", "-f", cfg, "init.templateDir", template)
	require.NoError(t, set.Run())
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)

	gitDir := initTestGitRepo(t)
	_, err := os.Stat(filepath.Join(gitDir, "hooks", "pre-commit"))
	assert.True(t, os.IsNotExist(err))
	_, err = os.Stat(filepath.Join(gitDir, "hooks", "post-commit"))
	assert.True(t, os.IsNotExist(err))
}

func overlayTestEnv(base, extra []string) []string {
	drop := make(map[string]struct{}, len(extra))
	for _, e := range extra {
		k, _, ok := strings.Cut(e, "=")
		if ok {
			drop[k] = struct{}{}
		}
	}
	out := make([]string, 0, len(base)+len(extra))
	for _, e := range base {
		k, _, ok := strings.Cut(e, "=")
		if ok {
			if _, skip := drop[k]; skip {
				continue
			}
		}
		out = append(out, e)
	}
	return append(out, extra...)
}

func TestFallbackGetHEADAndKillSwitchIgnoreInheritedGITDir(t *testing.T) {
	intended := initTestGitRepo(t)
	other := initTestGitRepo(t)
	otherWork := filepath.Dir(other)
	cmd := exec.CommandContext(context.Background(), "git", "-C", otherWork, "-c", "commit.gpgsign=false", "commit", "--allow-empty", "-m", "other")
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@test.com",
		"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@test.com")
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "git commit failed: %s", out)

	revParse := func(gitDir string) string {
		t.Helper()
		cmd := exec.CommandContext(context.Background(), "git", "--git-dir="+gitDir, "rev-parse", "HEAD")
		out, err := cmd.Output()
		require.NoError(t, err)
		return strings.TrimSpace(string(out))
	}
	intendedSHA := revParse(intended)
	otherSHA := revParse(other)
	require.NotEqual(t, intendedSHA, otherSHA)

	setGitConfigBool(t, intended, "true")
	setGitConfigBool(t, other, "false")

	t.Setenv("GIT_DIR", other)

	gotSHA, err := fallbackGetHEAD(portfake.IO(), intended)
	require.NoError(t, err)
	assert.Equal(t, intendedSHA, gotSHA)

	assert.True(t, isActivityLoggingDisabledByRepoConfig(portfake.IO(), intended))
}

func TestActivityRepoConfigKillSwitchDisablesLogging_REQ_EXECEV_T1(t *testing.T) {
	t.Parallel()
	gitDir := initTestGitRepo(t)

	setGitConfigBool(t, gitDir, "true")

	err := AppendActivity(portfake.IO(), gitDir, "echo hello", 0, true, []byte("hello\n"))
	require.NoError(t, err)

	logPath := filepath.Join(gitDir, "armature-activity.log")
	_, err = os.ReadFile(logPath)
	assert.True(t, os.IsNotExist(err), "activity log should not exist when repo-level kill-switch is set")
}

func setGitConfigBool(t *testing.T, gitDir, value string) {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), "git", "--git-dir="+gitDir,
		"config", "--local", "--bool", "armature.disable-activity-logging", value)
	require.NoError(t, cmd.Run())
}

func TestActivityRepoConfigEnabledByDefault_REQ_EXECEV_T1(t *testing.T) {
	t.Parallel()
	gitDir := initTestGitRepo(t)

	err := AppendActivity(portfake.IO(), gitDir, "echo hello", 0, true, []byte("hello\n"))
	require.NoError(t, err)

	logPath := filepath.Join(gitDir, "armature-activity.log")
	_, err = os.ReadFile(logPath)
	assert.NoError(t, err, "activity log should exist when repo config kill-switch is unset")
}

func TestActivityRepoConfigKillSwitchFalseLeavesEnabled_REQ_EXECEV_T1(t *testing.T) {
	t.Parallel()
	gitDir := initTestGitRepo(t)

	setGitConfigBool(t, gitDir, "false")

	err := AppendActivity(portfake.IO(), gitDir, "echo hello", 0, true, []byte("hello\n"))
	require.NoError(t, err)

	logPath := filepath.Join(gitDir, "armature-activity.log")
	_, err = os.ReadFile(logPath)
	assert.NoError(t, err, "activity log should exist when repo config kill-switch is explicitly false")
}

func TestActivityFailOpenOnHEADError_REQ_EXECEV_T1(t *testing.T) { //nolint:paralleltest // redirects os.Stderr
	gitDir := t.TempDir()

	oldStderr := os.Stderr
	defer func() { os.Stderr = oldStderr }()

	r, w, err := os.Pipe()
	require.NoError(t, err)
	os.Stderr = w

	command := "echo hello"
	exitCode := 0
	output := []byte("hello\n")

	err = AppendActivity(portfake.IO(), gitDir, command, exitCode, true, output)

	assert.NoError(t, err)

	require.NoError(t, w.Close())
	var buf bytes.Buffer
	_, err = buf.ReadFrom(r)
	require.NoError(t, err)

	stderrOutput := buf.String()
	assert.Contains(t, stderrOutput, "warning")
}

func TestActivityFailOpenOnLogWriteError_REQ_EXECEV_T1(t *testing.T) { //nolint:paralleltest // redirects os.Stderr
	gitDir := t.TempDir()

	shaValue := gitoid.PadSHA1("1234567890abcdef")
	headPath := filepath.Join(gitDir, "HEAD")
	require.NoError(t, os.WriteFile(headPath, []byte(shaValue+"\n"), 0o600))

	testexec.ChmodDir(t, gitDir, 0o500)
	t.Cleanup(func() {
		testexec.ChmodDir(t, gitDir, 0o755)
	})

	oldStderr := os.Stderr
	defer func() { os.Stderr = oldStderr }()

	r, w, err := os.Pipe()
	require.NoError(t, err)
	os.Stderr = w

	command := "echo hello"
	exitCode := 0
	output := []byte("hello\n")

	err = AppendActivity(portfake.IO(), gitDir, command, exitCode, true, output)

	assert.NoError(t, err)

	require.NoError(t, w.Close())
	var buf bytes.Buffer
	_, err = buf.ReadFrom(r)
	require.NoError(t, err)

	stderrOutput := buf.String()
	assert.Contains(t, stderrOutput, "warning")
}

func TestActivityFormatLogEntry_REQ_EXECEV_T1(t *testing.T) {
	t.Parallel()
	entry := activityEntry{
		Command:       "test command",
		ExitCode:      0,
		ExitCodeKnown: true,
		OutputHead:    "test output",
		OutputTail:    "",
		OutputHash:    "abc123",
		WorktreeHead:  "def456",
		Timestamp:     "2026-07-05T12:00:00Z",
	}

	logLine := formatActivityLogEntry(entry)

	var decoded map[string]any
	require.NoError(t, json.Unmarshal([]byte(logLine), &decoded))

	assert.Contains(t, logLine, "2026-07-05T12:00:00Z")
	assert.Contains(t, logLine, `"command"`)
	assert.Contains(t, logLine, `"exit_code":0`)
	assert.Contains(t, logLine, `"exit_code_known":true`)
	assert.Contains(t, logLine, `"head_sha":"def456"`)
	assert.Contains(t, logLine, `"output_hash":"abc123"`)
}

func TestActivityFormatLogEntryUnknownExitCode_REQ_EXECEV_T1(t *testing.T) {
	t.Parallel()
	entry := activityEntry{
		Command:       "test command",
		ExitCode:      0,
		ExitCodeKnown: false,
		WorktreeHead:  "def456",
		OutputHash:    "abc123",
		Timestamp:     "2026-07-05T12:00:00Z",
	}

	logLine := formatActivityLogEntry(entry)

	assert.Contains(t, logLine, `"exit_code_known":false`)
}

func TestActivityTruncateOutputRuneBoundary_REQ_EXECEV_T1(t *testing.T) {
	t.Parallel()
	filler := strings.Repeat("a", maxOutputChunkSize-1)
	middle := strings.Repeat("b", maxOutputChunkSize)
	tailFiller := strings.Repeat("c", maxOutputChunkSize-1)
	output := []byte(filler + "é" + middle + "é" + tailFiller)

	result := truncateOutput(output)

	assert.True(t, utf8.ValidString(result.Head), "head must not split a UTF-8 rune")
	assert.True(t, utf8.ValidString(result.Tail), "tail must not split a UTF-8 rune")
}

func TestActivityLogEntryWithTimestamp_REQ_EXECEV_T1(t *testing.T) {
	t.Parallel()
	gitDir := t.TempDir()

	shaValue := gitoid.PadSHA1("1234567890abcdef")
	headPath := filepath.Join(gitDir, "HEAD")
	require.NoError(t, os.WriteFile(headPath, []byte(shaValue+"\n"), 0o600))

	const unix = int64(1_704_067_200)
	want := time.Unix(unix, 0).UTC().Format(time.RFC3339)
	clk := clock.Clock(func() int64 { return unix })

	command := "test"
	exitCode := 0
	output := []byte("test output")

	err := appendActivity(portfake.IO(), clk, gitDir, command, exitCode, true, output)
	require.NoError(t, err)

	logPath := filepath.Join(gitDir, "armature-activity.log")
	content, err := os.ReadFile(logPath)
	require.NoError(t, err)

	var decoded struct {
		Timestamp string `json:"timestamp"`
	}
	require.NoError(t, json.Unmarshal(bytes.TrimSpace(content), &decoded))

	assert.Equal(t, want, decoded.Timestamp)
}

func TestActivityHashConsistency_REQ_EXECEV_T1(t *testing.T) {
	t.Parallel()
	output := []byte("test output for hashing")
	result1 := truncateOutput(output)
	result2 := truncateOutput(output)

	assert.Equal(t, result1.Hash, result2.Hash)

	expectedHash := fmt.Sprintf("%x", sha256.Sum256(output))
	assert.Equal(t, expectedHash, result1.Hash)
}

func TestActivityFallbackGetHEAD_UsesGitDirDirectly_REQ_EXECEV_M7(t *testing.T) {
	t.Parallel()
	gitDir := initTestGitRepo(t)

	revParseCmd := exec.CommandContext(context.Background(), "git", "--git-dir="+gitDir, "rev-parse", "HEAD")
	expectedOut, err := revParseCmd.Output()
	require.NoError(t, err)
	expected := strings.TrimSpace(string(expectedOut))

	packCmd := exec.CommandContext(context.Background(), "git", "--git-dir="+gitDir, "pack-refs", "--all")
	require.NoError(t, packCmd.Run())
	_, statErr := os.Stat(filepath.Join(gitDir, "refs", "heads", "main"))
	require.True(t, os.IsNotExist(statErr), "loose ref file must be gone after pack-refs for this test to exercise the fallback")

	sha, err := getWorktreeHEAD(portfake.IO(), gitDir)
	require.NoError(t, err)
	assert.Equal(t, expected, sha)
}

func TestActivityFallbackGetHEAD_InvalidGitDir_REQ_EXECEV_M7(t *testing.T) {
	t.Parallel()
	_, err := fallbackGetHEAD(portfake.IO(), t.TempDir())
	assert.Error(t, err)
}

func TestActivityAppendActivityCapsOversizedCommand_REQ_EXECEV_M5(t *testing.T) {
	t.Parallel()
	gitDir := t.TempDir()
	shaValue := gitoid.PadSHA1("1234567890abcdef")
	require.NoError(t, os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte(shaValue+"\n"), 0o600))

	hugeCommand := strings.Repeat("x", maxCommandSize*3)
	require.NoError(t, AppendActivity(portfake.IO(), gitDir, hugeCommand, 0, true, []byte("ok")))

	content, err := os.ReadFile(filepath.Join(gitDir, "armature-activity.log"))
	require.NoError(t, err)

	var decoded struct {
		Command string `json:"command"`
	}
	require.NoError(t, json.Unmarshal(bytes.TrimSpace(content), &decoded))
	assert.LessOrEqual(t, len(decoded.Command), maxCommandSize, "command must be capped at write time")
	assert.Less(t, len(decoded.Command), len(hugeCommand), "command must actually have been truncated")
}

func TestAppendActivity_EmptyOrMissingCommandWritesNothing_REQ_NOCOMMENTS(t *testing.T) {
	t.Parallel()

	newGitDir := func(t *testing.T) string {
		t.Helper()
		gitDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("1234567890abcdef1234567890abcdef12345678\n"), 0o600))
		return gitDir
	}

	assertNoLog := func(t *testing.T, gitDir string) {
		t.Helper()
		_, err := os.Stat(filepath.Join(gitDir, "armature-activity.log"))
		assert.True(t, os.IsNotExist(err), "empty or missing command must not create an activity log")
	}

	t.Run("empty command string", func(t *testing.T) {
		t.Parallel()
		gitDir := newGitDir(t)
		require.NoError(t, AppendActivity(portfake.IO(), gitDir, "", 0, true, []byte("unused")))
		assertNoLog(t, gitDir)
	})

	t.Run("event with empty command", func(t *testing.T) {
		t.Parallel()
		gitDir := newGitDir(t)
		adapter := newCodexAdapter(portfake.IO())
		evt, err := adapter.Decode([]byte(`{"hook_event_name":"PostToolUse","tool_name":"Bash","tool_input":{"command":""},"tool_response":{"exit_code":0}}`))
		require.NoError(t, err)
		require.Equal(t, "", evt.Command)
		require.NoError(t, AppendActivity(portfake.IO(), gitDir, evt.Command, evt.ExitCode, evt.ExitCodeKnown, evt.Output))
		assertNoLog(t, gitDir)
	})

	t.Run("event with no tool_input", func(t *testing.T) {
		t.Parallel()
		gitDir := newGitDir(t)
		adapter := newCodexAdapter(portfake.IO())
		evt, err := adapter.Decode([]byte(`{"hook_event_name":"PostToolUse","tool_name":"Bash","tool_response":{"exit_code":0}}`))
		require.NoError(t, err)
		require.Equal(t, "", evt.Command)
		require.NoError(t, AppendActivity(portfake.IO(), gitDir, evt.Command, evt.ExitCode, evt.ExitCodeKnown, evt.Output))
		assertNoLog(t, gitDir)
	})
}

func TestFallbackActivityJSONL_CannotEmitEmptyCommand_REQ_NOCOMMENTS(t *testing.T) {
	t.Parallel()

	assert.Empty(t, fallbackActivityJSONL(activityEntry{
		Timestamp:    "2026-09-24T00:00:00Z",
		WorktreeHead: "abc",
	}))
	assert.Empty(t, fallbackActivityJSONL(activityEntry{
		Command:      "   ",
		Timestamp:    "2026-09-24T00:00:00Z",
		WorktreeHead: "abc",
	}))

	line := fallbackActivityJSONL(activityEntry{
		Command:       `grep "foo"`,
		ExitCode:      0,
		ExitCodeKnown: true,
		Timestamp:     "2026-09-24T00:00:00Z",
		WorktreeHead:  "abc",
		OutputHash:    "def",
	})
	require.NotEmpty(t, line)
	var decoded activityLogLine
	require.NoError(t, json.Unmarshal([]byte(line), &decoded))
	assert.Equal(t, `grep "foo"`, decoded.Command)
	assert.Equal(t, 0, decoded.ExitCode)
	assert.True(t, decoded.ExitCodeKnown)
}
