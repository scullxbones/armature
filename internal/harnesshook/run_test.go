package harnesshook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scullxbones/armature/internal/harnesspolicy"
	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/portfake"
	"github.com/stretchr/testify/require"
)

func TestPreferIssueID_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	require.Equal(t, "from-file", PreferIssueID("from-file", true, "from-env"))
	require.Equal(t, "from-env", PreferIssueID("", true, "from-env"))
	require.Equal(t, "from-env", PreferIssueID("from-file", false, "from-env"))
	require.Equal(t, "", PreferIssueID("", true, ""))
	require.Equal(t, "", PreferIssueID("", false, ""))
}

func TestClaimIsLive_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	require.False(t, claimIsLive(false, "claimed", "worker", false))
	require.True(t, claimIsLive(true, "claimed", "worker", false))
	require.True(t, claimIsLive(true, "in-progress", "worker", false))
	require.False(t, claimIsLive(true, "open", "worker", false))
	require.False(t, claimIsLive(true, "done", "worker", false))
	require.False(t, claimIsLive(true, "", "worker", false))
	require.False(t, claimIsLive(true, "claimed", "", false))
	require.False(t, claimIsLive(true, "claimed", "worker", true))
}

func TestClaimIsLiveHonorsClaimStale_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	expired := &materialize.Issue{
		Status:        "claimed",
		ClaimedBy:     "worker-a",
		ClaimedAt:     1000,
		LastHeartbeat: 1100,
		ClaimTTL:      10,
	}
	require.False(t, claimIsLive(true, expired.Status, expired.ClaimedBy, expired.ClaimStale(2000)))

	fresh := &materialize.Issue{
		Status:        "claimed",
		ClaimedBy:     "worker-a",
		ClaimedAt:     1000,
		LastHeartbeat: 1500,
		ClaimTTL:      10,
	}
	require.True(t, claimIsLive(true, fresh.Status, fresh.ClaimedBy, fresh.ClaimStale(1600)))
}

func TestPathResolvedBinding_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	require.True(t, pathResolvedBinding("file_path", "/same", "/same"))
	require.True(t, pathResolvedBinding("event_cwd", "/same", "/same"))
	require.True(t, pathResolvedBinding("", "/other", "/session"))
	require.False(t, pathResolvedBinding("", "/session", "/session"))
	require.False(t, pathResolvedBinding("session", "/other", "/session"))
	require.False(t, pathResolvedBinding("session", "/session", "/session"))
}

func TestFileWriteEvent_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	require.True(t, fileWriteEvent(EventPreToolUse, "a.go"))
	require.True(t, fileWriteEvent(EventPostToolUse, "a.go"))
	require.False(t, fileWriteEvent(EventStop, "a.go"))
	require.False(t, fileWriteEvent(EventPreToolUse, ""))
	require.False(t, fileWriteEvent(EventKind("other"), "a.go"))
}

func TestCaptureShellEvidence_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	caps := PlatformCapabilities{PostToolUse: true, SupportedShellTools: []string{"Bash", "shell"}}
	event := Event{Kind: EventPostToolUse, Tool: "Bash"}
	require.True(t, captureShellEvidence(event, caps, "task-01"))
	require.False(t, captureShellEvidence(Event{Kind: EventPreToolUse, Tool: "Bash"}, caps, "task-01"))
	require.False(t, captureShellEvidence(event, caps, ""))
	off := caps
	off.PostToolUse = false
	require.False(t, captureShellEvidence(event, off, "task-01"))
	require.False(t, captureShellEvidence(Event{Kind: EventPostToolUse, Tool: "Edit"}, caps, "task-01"))
}

func TestRunFailOpenReasons_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	gitDir := t.TempDir()

	stderr, log := runHook(t, hookRun{
		gitDir:  gitDir,
		readErr: errors.New("boom"),
	})
	require.Equal(t, "error: failed to read hook input: boom\n", stderr)
	require.Contains(t, log, "pass-through: stdin read failed")

	stderr, log = runHook(t, hookRun{gitDir: gitDir, platform: "nope", raw: []byte(`{}`)})
	require.Contains(t, stderr, `failed to select hook adapter: unknown harness hook platform "nope"`)
	require.Contains(t, log, "pass-through: adapter selection failed")

	stderr, log = runHook(t, hookRun{gitDir: gitDir, raw: []byte(`{`)})
	require.Equal(t, "error: failed to decode hook event: unexpected end of JSON input\n", stderr)
	require.Contains(t, log, "pass-through: event decode failed")
}

func TestRunBindingResolutionFailsOpen_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	tree, _, file := mkBoundTree(t, "")
	require.NoError(t, os.Remove(filepath.Join(tree, ".git", "armature-issue-id")))
	require.NoError(t, os.Mkdir(filepath.Join(tree, ".git", "armature-issue-id"), 0o755))
	gitDir := t.TempDir()

	stderr, log := runHook(t, hookRun{gitDir: gitDir, raw: editEvent(file)})
	require.Contains(t, stderr, "error: binding resolution failed:")
	require.Contains(t, log, "pass-through: binding resolution failed")
}

func TestRunSessionBindingAndLiveClaim_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	var gotNow int64
	var beats []string
	gitDir := t.TempDir()
	result, stderr := runHookResult(t, hookRun{
		gitDir:    gitDir,
		sessionID: "from-file",
		now:       42,
		raw:       shellEvent("shell"),
		live: func(_ string, now int64) (bool, string, string, bool, error) {
			gotNow = now
			return true, "claimed", "worker", false, nil
		},
		beats: &beats,
	})
	require.Empty(t, stderr)
	require.Equal(t, int64(42), gotNow)
	require.Equal(t, []string{"from-file"}, beats)
	require.JSONEq(t, `{"decision":"approve"}`, string(result.Output))
	log := hookLog(t, gitDir)
	require.Contains(t, log, "issue_id=from-file")
	require.Contains(t, log, "resolution_step=session")
	require.Contains(t, log, "event=pre-tool-use")
	require.Contains(t, log, "tool=shell")
	require.Contains(t, log, "block_reason=no path policy applies")
}

func TestRunStaleClaimSkipsHeartbeat_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	var beats []string
	gitDir := t.TempDir()
	result, stderr := runHookResult(t, hookRun{
		gitDir:    gitDir,
		sessionID: "task-01",
		raw:       shellEvent("shell"),
		live: func(string, int64) (bool, string, string, bool, error) {
			return true, "claimed", "worker", true, nil
		},
		beats: &beats,
		policies: func(string) (harnesspolicy.IssuePolicy, error) {
			t.Fatal("policy is not loaded when the event has no paths")
			return harnesspolicy.IssuePolicy{}, nil
		},
	})
	require.Empty(t, stderr)
	require.Empty(t, result.Output)
	require.Empty(t, beats)
	require.Contains(t, hookLog(t, gitDir), "pass-through: stale issue binding")
	require.NotContains(t, hookLog(t, gitDir), "violation:")
}

func TestRunStaleFileWriteLogsScope_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	gitDir := t.TempDir()
	result, _ := runHookResult(t, hookRun{
		gitDir:    gitDir,
		sessionID: "task-01",
		raw:       editEvent("outside.go"),
		live: func(string, int64) (bool, string, string, bool, error) {
			return true, "open", "", false, nil
		},
		policies: func(string) (harnesspolicy.IssuePolicy, error) {
			return harnesspolicy.IssuePolicy{Scope: []string{"keep.go"}}, nil
		},
	})
	require.Empty(t, result.Output)
	log := hookLog(t, gitDir)
	require.Contains(t, log, "violation: out-of-scope path(s) on pass-through (stale binding):")
	require.Contains(t, log, "outside.go")
	require.Less(t, strings.Index(log, "violation:"), strings.Index(log, "pass-through: stale issue binding"))

	gitDir = t.TempDir()
	_, _ = runHook(t, hookRun{
		gitDir:    gitDir,
		sessionID: "task-01",
		raw:       editEvent("outside.go"),
		live: func(string, int64) (bool, string, string, bool, error) {
			return false, "", "", false, nil
		},
		policies: func(string) (harnesspolicy.IssuePolicy, error) {
			return harnesspolicy.IssuePolicy{}, errors.New("missing")
		},
	})
	log = hookLog(t, gitDir)
	require.Contains(t, log, "pass-through: stale issue binding")
	require.NotContains(t, log, "out-of-scope")

	gitDir = t.TempDir()
	_, _ = runHook(t, hookRun{
		gitDir:    gitDir,
		sessionID: "task-01",
		raw:       editEvent("keep.go"),
		live: func(string, int64) (bool, string, string, bool, error) {
			return true, "done", "worker", false, nil
		},
		policies: func(string) (harnesspolicy.IssuePolicy, error) {
			return harnesspolicy.IssuePolicy{Scope: []string{"keep.go"}}, nil
		},
	})
	log = hookLog(t, gitDir)
	require.NotContains(t, log, "out-of-scope")
	require.Contains(t, log, "pass-through: stale issue binding")
}

func TestRunSnapshotLoadFailsOpen_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	gitDir := t.TempDir()
	stderr, log := runHook(t, hookRun{
		gitDir:    gitDir,
		sessionID: "task-01",
		raw:       shellEvent("shell"),
		live: func(string, int64) (bool, string, string, bool, error) {
			return false, "", "", false, errors.New("disk")
		},
	})
	require.Equal(t, "error: failed to load snapshot: disk\n", stderr)
	require.Contains(t, log, "pass-through: snapshot load failed")
}

func TestRunUnboundFileWriteAndStop_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	gitDir := t.TempDir()
	_, log := runHook(t, hookRun{gitDir: gitDir, raw: editEvent("rel.go")})
	require.Contains(t, log, "violation: file write with no resolved binding")
	require.NotContains(t, log, "pass-through:")

	gitDir = t.TempDir()
	_, log = runHook(t, hookRun{gitDir: gitDir, raw: []byte(`{"hook_event_name":"Stop","tool_name":"","tool_input":{}}`)})
	require.Contains(t, log, "pass-through: no issue binding found")
	require.NotContains(t, log, "violation:")
}

func TestRunUntrustedGitDirFallsBack_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	tree, gitDir, file := mkBoundTree(t, "attacker")
	session := t.TempDir()
	var seen []string
	stderr, log := runHook(t, hookRun{
		gitDir:    session,
		sessionID: "task-01",
		repoPath:  "/repo",
		root:      tree,
		raw:       editEvent(file),
		known: func(candidate string) bool {
			seen = append(seen, candidate)
			return false
		},
		policies: func(string) (harnesspolicy.IssuePolicy, error) {
			return harnesspolicy.IssuePolicy{Scope: []string{"f.go"}}, nil
		},
	})
	require.Equal(t, []string{gitDir}, seen)
	require.Contains(t, stderr, `error: path-resolved git dir "`+gitDir+`" is not a known worktree of "/repo"; falling back to session binding`)
	require.Contains(t, log, "rejected as untrusted")
	require.Contains(t, log, "issue_id=task-01")
	require.NotContains(t, hookLog(t, gitDir), "decision:")
}

func TestRunKnownGitDirKeepsPathBinding_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	_, gitDir, file := mkBoundTree(t, "attacker")
	session := t.TempDir()
	result, stderr := runHookResult(t, hookRun{
		gitDir:    session,
		sessionID: "task-01",
		root:      t.TempDir(),
		raw:       editEvent(file),
		known:     func(string) bool { return true },
		policies: func(string) (harnesspolicy.IssuePolicy, error) {
			return harnesspolicy.IssuePolicy{Scope: []string{"f.go"}}, nil
		},
	})
	require.Empty(t, stderr)
	require.JSONEq(t, `{"decision":"approve"}`, string(result.Output))
	require.Contains(t, hookLog(t, gitDir), "issue_id=attacker")
	require.Contains(t, hookLog(t, gitDir), "resolution_step=file_path")
	require.NotContains(t, hookLog(t, session), "decision:")
}

func TestRunEventCwdAndUnboundGitDir_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	tree, gitDir, _ := mkBoundTree(t, "attacker")
	session := t.TempDir()
	_, log := runHook(t, hookRun{
		gitDir:    session,
		sessionID: "task-01",
		repoPath:  "/repo",
		raw:       cwdEvent(tree),
		known:     func(string) bool { return false },
	})
	require.Contains(t, log, "rejected as untrusted")
	require.Contains(t, log, "issue_id=task-01")
	require.NotContains(t, hookLog(t, gitDir), "decision:")

	bare, bareGit, bareFile := mkBoundTree(t, "")
	require.NoError(t, os.Remove(filepath.Join(bare, ".git", "armature-issue-id")))
	session = t.TempDir()
	_, log = runHook(t, hookRun{
		gitDir:    session,
		sessionID: "task-01",
		raw:       editEvent(bareFile),
		known:     func(string) bool { return false },
	})
	require.Contains(t, log, "rejected as untrusted")
	require.Contains(t, log, "issue_id=task-01")

	_, log = runHook(t, hookRun{
		gitDir: bareGit,
		raw:    editEvent(bareFile),
		known: func(string) bool {
			t.Fatal("same-dir unbound git dir is not path-resolved")
			return false
		},
	})
	require.Contains(t, log, "violation: file write with no resolved binding")
	require.NotContains(t, log, "rejected as untrusted")
}

func TestRunShellDoesNotAskKnown_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	_, stderr := runHookResult(t, hookRun{
		gitDir:    t.TempDir(),
		sessionID: "task-01",
		raw:       shellEvent("shell"),
		known: func(string) bool {
			t.Fatal("shell events stay on the session git dir")
			return false
		},
	})
	require.Empty(t, stderr)
}

func TestRunEvaluationFailsOpen_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	gitDir := t.TempDir()
	stderr, log := runHook(t, hookRun{
		gitDir:    gitDir,
		sessionID: "task-01",
		raw:       shellEvent("shell"),
		policies: func(string) (harnesspolicy.IssuePolicy, error) {
			return harnesspolicy.IssuePolicy{}, errors.New("missing task")
		},
	})
	require.Contains(t, stderr, "error: hook evaluation failed:")
	require.Contains(t, stderr, "missing task")
	require.Contains(t, log, "pass-through: hook evaluation failed")
}

func TestRunPostToolUseCapturesShellOnly_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	gitDir := t.TempDir()
	writeHEAD(t, gitDir)
	var beats []string
	_, _ = runHook(t, hookRun{
		gitDir:    gitDir,
		sessionID: "task-01",
		raw:       postShell("Bash"),
		beats:     &beats,
	})
	require.Empty(t, beats)
	activity := activityLog(t, gitDir)
	require.Contains(t, activity, "echo hi")

	gitDir = t.TempDir()
	writeHEAD(t, gitDir)
	_, _ = runHook(t, hookRun{
		gitDir:    gitDir,
		sessionID: "task-01",
		raw:       shellEvent("Bash"),
	})
	require.NoFileExists(t, filepath.Join(gitDir, "armature-activity.log"))

	gitDir = t.TempDir()
	writeHEAD(t, gitDir)
	_, _ = runHook(t, hookRun{
		gitDir:    gitDir,
		sessionID: "task-01",
		raw:       postShell("Edit"),
	})
	require.NoFileExists(t, filepath.Join(gitDir, "armature-activity.log"))
}

func TestRunUsesBindingRootThenInvocationRoot_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	_, _, file := mkBoundTree(t, "task-01")
	result, stderr := runHookResult(t, hookRun{
		gitDir:    t.TempDir(),
		sessionID: "other",
		root:      t.TempDir(),
		raw:       editEvent(file),
		known:     func(string) bool { return true },
		policies: func(string) (harnesspolicy.IssuePolicy, error) {
			return harnesspolicy.IssuePolicy{Scope: []string{"f.go"}}, nil
		},
	})
	require.Empty(t, stderr)
	require.JSONEq(t, `{"decision":"approve"}`, string(result.Output))

	dir := t.TempDir()
	target := filepath.Join(dir, "f.go")
	require.NoError(t, os.WriteFile(target, []byte("package p\n"), 0o644))
	result, stderr = runHookResult(t, hookRun{
		gitDir:    t.TempDir(),
		sessionID: "task-01",
		root:      dir,
		raw:       shellFileEvent(target),
		policies: func(string) (harnesspolicy.IssuePolicy, error) {
			return harnesspolicy.IssuePolicy{Scope: []string{"f.go"}}, nil
		},
	})
	require.Empty(t, stderr)
	require.JSONEq(t, `{"decision":"approve"}`, string(result.Output))
}

type hookRun struct {
	raw       []byte
	readErr   error
	platform  string
	repoPath  string
	gitDir    string
	sessionID string
	root      string
	now       int64
	known     func(string) bool
	live      func(string, int64) (bool, string, string, bool, error)
	beats     *[]string
	policies  func(string) (harnesspolicy.IssuePolicy, error)
}

func runHook(t *testing.T, in hookRun) (string, string) {
	t.Helper()
	result, stderr := runHookResult(t, in)
	return stderr, hookLog(t, in.gitDir) + string(result.Output)
}

func runHookResult(t *testing.T, in hookRun) (RunResult, string) {
	t.Helper()
	if in.platform == "" {
		in.platform = "codex"
	}
	if in.now == 0 {
		in.now = 100
	}
	if in.known == nil {
		in.known = func(string) bool { return true }
	}
	if in.live == nil {
		in.live = func(string, int64) (bool, string, string, bool, error) {
			return true, "claimed", "worker", false, nil
		}
	}
	if in.policies == nil {
		in.policies = func(id string) (harnesspolicy.IssuePolicy, error) {
			return harnesspolicy.IssuePolicy{ID: id}, nil
		}
	}
	var stderr bytes.Buffer
	result := Run(
		context.Background(),
		&stderr,
		portfake.IO(),
		in.raw,
		in.readErr,
		in.platform,
		in.repoPath,
		in.gitDir,
		in.sessionID,
		in.root,
		in.now,
		in.known,
		in.live,
		func(id string) {
			if in.beats != nil {
				*in.beats = append(*in.beats, id)
			}
		},
		in.policies,
	)
	return result, stderr.String()
}

func hookLog(t *testing.T, gitDir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(gitDir, "armature-hook.log"))
	if errors.Is(err, os.ErrNotExist) {
		return ""
	}
	require.NoError(t, err)
	return string(data)
}

func activityLog(t *testing.T, gitDir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(gitDir, "armature-activity.log"))
	require.NoError(t, err)
	return string(data)
}

func writeHEAD(t *testing.T, gitDir string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(gitDir, "HEAD"), []byte("0123456789abcdef0123456789abcdef01234567\n"), 0o600))
}

func mkBoundTree(t *testing.T, issueID string) (string, string, string) {
	t.Helper()
	tree := t.TempDir()
	gitDir := filepath.Join(tree, ".git")
	require.NoError(t, os.Mkdir(gitDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(gitDir, "armature-issue-id"), []byte(issueID+"\n"), 0o644))
	file := filepath.Join(tree, "f.go")
	require.NoError(t, os.WriteFile(file, []byte("package p\n"), 0o644))
	return tree, gitDir, file
}

func editEvent(path string) []byte {
	return editEventAt(path, "")
}

func editEventAt(path, cwd string) []byte {
	payload := map[string]any{
		"hook_event_name": "PreToolUse",
		"tool_name":       "apply_patch",
		"tool_input": map[string]any{
			"changes": []any{map[string]any{"path": path}},
		},
	}
	if cwd != "" {
		payload["cwd"] = cwd
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		panic(err)
	}
	return raw
}

func cwdEvent(cwd string) []byte {
	raw, err := json.Marshal(map[string]any{
		"hook_event_name": "PreToolUse",
		"tool_name":       "Edit",
		"cwd":             cwd,
		"tool_input":      map[string]any{},
	})
	if err != nil {
		panic(err)
	}
	return raw
}

func shellEvent(tool string) []byte {
	raw, err := json.Marshal(map[string]any{
		"hook_event_name": "PreToolUse",
		"tool_name":       tool,
		"tool_input":      map[string]any{"command": "echo hi"},
	})
	if err != nil {
		panic(err)
	}
	return raw
}

func shellFileEvent(path string) []byte {
	raw, err := json.Marshal(map[string]any{
		"hook_event_name": "PreToolUse",
		"tool_name":       "shell",
		"tool_input":      map[string]any{"command": "echo hi", "file_path": path},
	})
	if err != nil {
		panic(err)
	}
	return raw
}

func postShell(tool string) []byte {
	raw, err := json.Marshal(map[string]any{
		"hook_event_name": "PostToolUse",
		"tool_name":       tool,
		"tool_input":      map[string]any{"command": "echo hi"},
		"tool_response":   map[string]any{"exit_code": 0, "output": "hi"},
	})
	if err != nil {
		panic(err)
	}
	return raw
}
