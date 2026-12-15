package harnesshook

import (
	"context"
	"fmt"
	"io"
	"slices"

	"github.com/scullxbones/armature/internal/harnesspolicy"
	"github.com/scullxbones/armature/internal/ports"
)

// Run evaluates one harness-hook invocation.
//
// sessionGitDir is the process git directory. sessionID is the binding
// already chosen for that directory. now is unix seconds and is the only
// clock the decisions use. known reports whether a path-resolved git dir
// belongs to repoPath. live reports one issue's claim; a snapshot load
// failure is its error, and a missing issue is found=false. heartbeat runs
// for a live pre-tool-use event. policies loads issue policy.
//
// Failures the hook fails open are written to stderr and to the hook log.
// The returned result is then empty.
func Run(
	ctx context.Context,
	stderr io.Writer,
	pio ports.IO,
	raw []byte,
	readErr error,
	platform string,
	repoPath string,
	sessionGitDir string,
	sessionID string,
	invocationRoot string,
	now int64,
	known func(gitDir string) bool,
	live func(issueID string, now int64) (found bool, status, claimedBy string, stale bool, err error),
	heartbeat func(issueID string),
	policies func(issueID string) (harnesspolicy.IssuePolicy, error),
) RunResult {
	if readErr != nil {
		return failOpen(stderr, sessionGitDir, fmt.Sprintf("failed to read hook input: %v", readErr), "stdin read failed")
	}

	adapter, err := NewAdapterForPlatform(pio, platform)
	if err != nil {
		return failOpen(stderr, sessionGitDir, fmt.Sprintf("failed to select hook adapter: %v", err), "adapter selection failed")
	}
	event, err := adapter.Decode(raw)
	if err != nil {
		return failOpen(stderr, sessionGitDir, fmt.Sprintf("failed to decode hook event: %v", err), "event decode failed")
	}

	binding, err := ResolveBindingFromEvent(event, sessionID, sessionGitDir, adapter.Capabilities().SupportedShellTools)
	if err != nil {
		return failOpen(stderr, sessionGitDir, fmt.Sprintf("binding resolution failed: %v", err), "binding resolution failed")
	}
	binding, logGitDir := trustedBinding(stderr, binding, sessionID, sessionGitDir, repoPath, known)
	if binding.IssueID == "" {
		logUnbound(logGitDir, event.Kind, FirstPathFromToolInput(event.ToolInput))
		return RunResult{}
	}

	found, status, claimedBy, stale, err := live(binding.IssueID, now)
	if err != nil {
		return failOpen(stderr, logGitDir, fmt.Sprintf("failed to load snapshot: %v", err), "snapshot load failed")
	}
	if !claimIsLive(found, status, claimedBy, stale) {
		logStale(policies, binding, event, logGitDir)
		_ = LogPassThrough(logGitDir, "stale issue binding") //nolint:errcheck // hook log is best-effort
		return RunResult{}
	}

	if event.Kind == EventPreToolUse {
		heartbeat(binding.IssueID)
	}

	result, err := evaluateHook(ctx, pio, policies, raw, binding, platform, invocationRoot)
	if err != nil {
		return failOpen(stderr, logGitDir, fmt.Sprintf("hook evaluation failed: %v", err), "hook evaluation failed")
	}
	_ = LogDecision( //nolint:errcheck // hook log is best-effort
		logGitDir, binding.IssueID, binding.ResolutionStep,
		string(event.Kind), event.Tool, string(result.Decision.Action), result.Decision.Message)
	if captureShellEvidence(event, adapter.Capabilities(), binding.IssueID) {
		_ = AppendActivity(pio, logGitDir, event.Command, event.ExitCode, event.ExitCodeKnown, event.Output) //nolint:errcheck // activity log fails open
	}
	return result
}

// PreferIssueID chooses the session binding: a non-empty id read from the
// git dir wins over ARMATURE_ISSUE_ID. fileOK is false when that read failed.
func PreferIssueID(fileID string, fileOK bool, envIssueID string) string {
	if fileOK && fileID != "" {
		return fileID
	}
	return envIssueID
}

func claimIsLive(found bool, status, claimedBy string, stale bool) bool {
	if !found {
		return false
	}
	if status != "claimed" && status != "in-progress" {
		return false
	}
	return claimedBy != "" && !stale
}

func pathResolvedBinding(step, logGitDir, sessionGitDir string) bool {
	if step == "file_path" || step == "event_cwd" {
		return true
	}
	return step == "" && logGitDir != sessionGitDir
}

func fileWriteEvent(kind EventKind, filePath string) bool {
	return (kind == EventPreToolUse || kind == EventPostToolUse) && filePath != ""
}

func captureShellEvidence(event Event, caps PlatformCapabilities, issueID string) bool {
	return event.Kind == EventPostToolUse &&
		issueID != "" &&
		caps.PostToolUse &&
		slices.Contains(caps.SupportedShellTools, event.Tool)
}

func failOpen(stderr io.Writer, gitDir, userMsg, logReason string) RunResult {
	_, _ = fmt.Fprintf(stderr, "error: %s\n", userMsg)
	_ = LogPassThrough(gitDir, logReason) //nolint:errcheck // hook log is best-effort
	return RunResult{}
}

func trustedBinding(stderr io.Writer, binding ResolvedBinding, sessionID, sessionGitDir, repoPath string, known func(string) bool) (ResolvedBinding, string) {
	logGitDir := binding.GitDir
	if !pathResolvedBinding(binding.ResolutionStep, logGitDir, sessionGitDir) {
		return binding, logGitDir
	}
	if known(logGitDir) {
		return binding, logGitDir
	}
	_, _ = fmt.Fprintf(stderr, "error: path-resolved git dir %q is not a known worktree of %q; falling back to session binding\n", logGitDir, repoPath)
	_ = LogViolation(sessionGitDir, fmt.Sprintf("path-resolved git dir %q rejected as untrusted", logGitDir)) //nolint:errcheck // hook log is best-effort
	return ResolvedBinding{
		IssueID:        sessionID,
		GitDir:         sessionGitDir,
		ResolutionStep: "session",
	}, sessionGitDir
}

func logUnbound(gitDir string, kind EventKind, filePath string) {
	if fileWriteEvent(kind, filePath) {
		_ = LogViolation(gitDir, "file write with no resolved binding") //nolint:errcheck // hook log is best-effort
		return
	}
	_ = LogPassThrough(gitDir, "no issue binding found") //nolint:errcheck // hook log is best-effort
}

func logStale(policies func(string) (harnesspolicy.IssuePolicy, error), binding ResolvedBinding, event Event, logGitDir string) {
	if len(event.Paths) == 0 {
		return
	}
	policy, err := policies(binding.IssueID)
	if err != nil {
		return
	}
	normalized := AbsolutizePaths(event.Paths, event.Cwd, binding.Root)
	_, _ = LogPassThroughScopeViolation(logGitDir, policy.Scope, binding.Root, normalized, "stale binding") //nolint:errcheck // hook log is best-effort
}

type policyFunc func(string) (harnesspolicy.IssuePolicy, error)

func (f policyFunc) Resolve(issueID string) (harnesspolicy.IssuePolicy, error) {
	return f(issueID)
}

func evaluateHook(
	ctx context.Context,
	pio ports.IO,
	policies func(string) (harnesspolicy.IssuePolicy, error),
	raw []byte,
	binding ResolvedBinding,
	platform, invocationRoot string,
) (RunResult, error) {
	return NewHook(pio, policyFunc(policies)).Evaluate(ctx, EvaluateInput{
		Input:    raw,
		Binding:  binding.IssueID,
		Platform: platform,
		Root:     evaluateRoot(binding, invocationRoot),
	})
}

func evaluateRoot(binding ResolvedBinding, invocationRoot string) string {
	if binding.Root != "" {
		return binding.Root
	}
	return invocationRoot
}
