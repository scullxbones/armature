package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	claimPkg "github.com/scullxbones/armature/internal/claim"
	"github.com/scullxbones/armature/internal/harnesshook"
	"github.com/scullxbones/armature/internal/harnesspolicy"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/output"
	"github.com/scullxbones/armature/internal/snapshot"
	"github.com/scullxbones/armature/internal/worker"
	"github.com/scullxbones/armature/internal/worktree"
	"github.com/spf13/cobra"
)

func issueBindingFromGitDirOrEnvLookup(gitDir string, env Env) string {
	fileID, err := worktree.ReadBinding(gitDir)
	return harnesshook.PreferIssueID(fileID, err == nil, envLookup(env, "ARMATURE_ISSUE_ID"))
}

func isKnownWorktreeGitDir(repoPath, candidateGitDir string) bool {
	if candidateGitDir == "" {
		return false
	}
	candidateAbs := resolvePathForComparison(candidateGitDir)
	if candidateAbs == "" {
		return false
	}

	if mainGitDir, err := worktree.ResolveGitDir(repoPath); err == nil {
		if abs := resolvePathForComparison(mainGitDir); abs != "" && abs == candidateAbs {
			return true
		}
	}

	paths, err := worktree.RegisteredPaths(armIO(), repoPath)
	if err != nil {
		return false
	}
	for _, wtPath := range paths {
		wtGitDir, err := worktree.ResolveGitDir(wtPath)
		if err != nil {
			continue
		}
		if abs := resolvePathForComparison(wtGitDir); abs != "" && abs == candidateAbs {
			return true
		}
	}
	return false
}

func resolvePathForComparison(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return ""
}

func writeHarnessHookRunResult(out io.Writer, result harnesshook.RunResult) error {
	_, _ = out.Write(result.Output) //nolint:errcheck
	if result.ExitCode != 0 {
		return adapterExitError{code: result.ExitCode}
	}
	return nil
}

type heartbeatRateLimitState struct {
	LastHeartbeatTime int64 `json:"last_heartbeat_time_unix"`
}

func readHeartbeatRateLimitStateAt(tempDir, workerID, issueID string) time.Time {
	root, err := os.OpenRoot(tempDir)
	if err != nil {
		return time.Time{}
	}
	defer root.Close() //nolint:errcheck
	data, err := root.ReadFile(rateLimitStateFileName(workerID, issueID))
	if err != nil {
		return time.Time{}
	}
	var state heartbeatRateLimitState
	if err := json.Unmarshal(data, &state); err != nil {
		return time.Time{}
	}
	return time.Unix(state.LastHeartbeatTime, 0)
}

func writeHeartbeatRateLimitStateAt(tempDir, workerID, issueID string, heartbeatTime time.Time) error {
	state := heartbeatRateLimitState{
		LastHeartbeatTime: heartbeatTime.Unix(),
	}
	data, err := json.Marshal(state)
	if err != nil {
		return fmt.Errorf("failed to marshal heartbeat state: %w", err)
	}
	root, err := os.OpenRoot(tempDir)
	if err != nil {
		return fmt.Errorf("failed to write heartbeat state file: %w", err)
	}
	defer root.Close() //nolint:errcheck
	if err := root.WriteFile(rateLimitStateFileName(workerID, issueID), data, 0o600); err != nil {
		return fmt.Errorf("failed to write heartbeat state file: %w", err)
	}
	return nil
}

func rateLimitStateFileName(workerID, issueID string) string {
	return fmt.Sprintf("armature-heartbeat-%s-%s.json", workerID, issueID)
}

func rateLimitStateFilePathAt(tempDir, workerID, issueID string) string {
	return filepath.Join(tempDir, rateLimitStateFileName(workerID, issueID))
}

func tryEmitHeartbeatAt(repoPath, issuesDir, worktreePath, issueID string, eventKind harnesshook.EventKind, env Env, tempDir string, errOut io.Writer) {
	if eventKind != harnesshook.EventPreToolUse {
		return
	}

	workerID, err := worker.GetWorkerID(armIO(), repoPath)
	if err != nil {
		return
	}

	ownerID, slotErr := slottedWorkerIDCheckedEnv(workerID, env)
	if slotErr != nil {
		fmt.Fprintf(errOut, "warning: invalid ARM_LOG_SLOT, skipping heartbeat: %v\n", slotErr)
		return
	}

	lastHeartbeatTime := readHeartbeatRateLimitStateAt(tempDir, ownerID, issueID)

	if !claimPkg.ShouldHeartbeat(lastHeartbeatTime, time.Now()) {
		return
	}

	heartbeatOp := ops.Op{
		Type:      ops.OpHeartbeat,
		TargetID:  issueID,
		Timestamp: nowEpoch(),
		WorkerID:  ownerID,
		Payload: ops.Payload{
			Source: "hook",
		},
	}

	logPath := opsLogPath(issuesDir, ownerID)

	var gc ops.GitCommitter
	if worktreePath != "" {
		gc = gitWith(env, worktreePath)
	}

	if err := ops.AppendAndCommit(armIO(), logPath, worktreePath, heartbeatOp, gc); err != nil {
		fmt.Fprintf(errOut, "warning: failed to emit heartbeat op for %s: %v\n", issueID, err)
		return
	}

	if err := writeHeartbeatRateLimitStateAt(tempDir, ownerID, issueID, time.Now()); err != nil {
		fmt.Fprintf(errOut, "warning: failed to update heartbeat rate-limit state for %s: %v\n", issueID, err)
		return
	}
}

func newHarnessHookCmd() *cobra.Command {
	return &cobra.Command{
		Use:           "harness-hook",
		Short:         "Internal harness hook entrypoint",
		Hidden:        true,
		SilenceErrors: true,
		Annotations:   output.MarkProtocolOutput(nil),
		RunE:          runHarnessHook,
	}
}

func runHarnessHook(cmd *cobra.Command, _ []string) error {
	appCtx := currentCtx(cmd)
	env := envFrom(cmd)
	rawRepo := repoPathFromCmd(cmd)
	gitDir, err := worktree.ResolveGitDir(rawRepo)
	if err != nil {
		gitDir = filepath.Join(appCtx.RepoPath, ".git")
	}
	raw, readErr := io.ReadAll(cmd.InOrStdin())
	result := harnesshook.Run(
		cmd.Context(),
		cmd.ErrOrStderr(),
		armIO(),
		raw,
		readErr,
		envLookup(env, "ARMATURE_HOOK_PLATFORM"),
		rawRepo,
		gitDir,
		issueBindingFromGitDirOrEnvLookup(gitDir, env),
		invocationDir(cmd),
		time.Now().Unix(),
		func(candidate string) bool {
			return isKnownWorktreeGitDir(rawRepo, candidate)
		},
		harnessHookLive(cmd, appCtx.IssuesDir, appCtx.StateDir, appCtx.WorktreePath),
		func(issueID string) {
			tryEmitHeartbeatAt(
				appCtx.RepoPath, appCtx.IssuesDir, appCtx.WorktreePath,
				issueID, harnesshook.EventPreToolUse, env, tempDirFrom(cmd), cmd.ErrOrStderr(),
			)
		},
		harnessHookPolicies(appCtx.StateDir, appCtx.IssuesDir),
	)
	return writeHarnessHookRunResult(cmd.OutOrStdout(), result)
}

func harnessHookPolicies(stateDir, issuesDir string) func(string) (harnesspolicy.IssuePolicy, error) {
	loader := newIssuePolicyLoader(stateDir, filepath.Join(issuesDir, "sources"))
	return loader.Resolve
}

func harnessHookLive(cmd *cobra.Command, issuesDir, stateDir, worktreePath string) func(string, int64) (bool, string, string, bool, error) {
	var (
		loaded  bool
		snap    *snapshot.Snapshot
		loadErr error
	)
	return func(issueID string, now int64) (bool, string, string, bool, error) {
		if !loaded {
			loaded = true
			store := snapshot.NewStore(armIO(), filepath.Join(issuesDir, "ops"), stateDir).
				WithOpsWorktree(worktreePath)
			snap, loadErr = store.Load(cmd.Context())
			if loadErr == nil {
				emitSnapWarnings(cmd.ErrOrStderr(), snap.Warnings)
			}
		}
		if loadErr != nil {
			return false, "", "", false, loadErr
		}
		issue, ok := snap.Issues[issueID]
		if !ok {
			return false, "", "", false, nil
		}
		return true, issue.Status, issue.ClaimedBy, issue.ClaimStale(now), nil
	}
}
