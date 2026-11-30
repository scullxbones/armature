package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/scullxbones/armature/internal/adapters"
	"github.com/scullxbones/armature/internal/config"
	"github.com/scullxbones/armature/internal/decompose"
	armerrors "github.com/scullxbones/armature/internal/errors"
	"github.com/scullxbones/armature/internal/exitcodes"
	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/output"
	"github.com/scullxbones/armature/internal/promotion"
	"github.com/scullxbones/armature/internal/snapshot"
	"github.com/scullxbones/armature/internal/sources"
	"github.com/scullxbones/armature/internal/validate"
	"github.com/scullxbones/armature/internal/worker"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

type adapterExitError struct {
	code int
}

func (e adapterExitError) Error() string {
	return fmt.Sprintf("hook blocked with exit code %d", e.code)
}

// protocolExitError means RunE already completed its wire protocol: a graph or
// doctor report, bootstrap JSON already written, or the git-hook stderr
// protocol (ADR 0020 §6–7). handleRootError must not append a Command Failure.
type protocolExitError struct {
	err  error
	code int
}

func (e protocolExitError) Error() string {
	if e.err == nil {
		return ""
	}
	return e.err.Error()
}

func (e protocolExitError) Unwrap() error {
	return e.err
}

func skipCommandFailure(err error) error {
	if err == nil {
		return nil
	}
	return protocolExitError{err: err, code: 1}
}

func emitSnapWarnings(w io.Writer, warnings []string) {
	for _, msg := range warnings {
		_, _ = fmt.Fprintf(w, "warning: %s\n", msg)
	}
}

func mustMarshal(v any) []byte {
	b, _ := json.Marshal(v) //nolint:errcheck // command output still renders when payload encoding fails
	return b
}

func mustMarshalIndent(v any) []byte {
	b, _ := json.MarshalIndent(v, "", "  ") //nolint:errcheck // command output still renders when payload encoding fails
	return b
}

type invokingWorktreePath string
type mainGitDir string

func (p invokingWorktreePath) String() string { return string(p) }
func (d mainGitDir) String() string           { return string(d) }

func slottedWorkerIDBestEffort(repoPath string) string {
	return slottedWorkerIDFromInvoking(invokingWorktreePath(repoPath), OSEnv())
}

func slottedWorkerIDBestEffortEnv(repoPath string, env Env) string {
	return slottedWorkerIDFromInvoking(invokingWorktreePath(repoPath), env)
}

func slottedWorkerIDFromInvoking(invoking invokingWorktreePath, env Env) string {
	id, _ := worker.GetWorkerID(invoking.String()) //nolint:errcheck // a missing worker identity falls through as an empty id
	if id == "" {
		return ""
	}
	return slottedWorkerIDEnv(id, env)
}

type commandFailureEnvelope struct {
	Error *armerrors.CommandFailure `json:"error"`
}

func renderCommandFailure(w io.Writer, format string, cf *armerrors.CommandFailure) {
	if cf == nil {
		return
	}
	if isStructuredFormat(format) {
		b, err := json.Marshal(commandFailureEnvelope{Error: cf})
		if err != nil {
			fallback := armerrors.Wrap(armerrors.CodeIO, err.Error(), nil, err)
			b = mustMarshal(commandFailureEnvelope{Error: fallback})
		}
		fmt.Fprintln(w, string(b))
		return
	}
	fmt.Fprintf(w, "Error [%s]: %s\n", cf.Code, cf.Cause)
	for _, action := range cf.NextActions {
		fmt.Fprintf(w, "Try: %s\n", action)
	}
}

func handleRootError(stdout, stderr io.Writer, format string, debug bool, err error) int {
	if err == nil {
		return exitcodes.ExitSuccess.Int()
	}
	if ace, ok := errors.AsType[adapterExitError](err); ok {
		return ace.code
	}
	if pe, ok := errors.AsType[protocolExitError](err); ok {
		if pe.err != nil {
			fmt.Fprintln(stderr, pe.err.Error())
		}
		if debug {
			fmt.Fprintf(stderr, "DEBUG: %+v\n", err)
		}
		if pe.code == 0 {
			return exitcodes.ExitGeneralError.Int()
		}
		return pe.code
	}
	cf := commandFailureAtPort(err)
	renderCommandFailure(stdout, format, cf)
	if debug {
		fmt.Fprintf(stderr, "DEBUG: %+v\n", err)
	}
	return cf.ExitCode
}

type executionState struct {
	ctx     *config.Context
	tracker ops.PendingPushTracker
}

type executionStateKey struct{}

type homeEmptyReasonKey struct{}

func homeEmptyReason(cmd *cobra.Command) string {
	if cmd == nil || cmd.Context() == nil {
		return ""
	}
	reason, ok := cmd.Context().Value(homeEmptyReasonKey{}).(string)
	if !ok {
		return ""
	}
	return reason
}

func shouldPrintRootHelp(format string, nonInteractive, isTTY bool) bool {
	return isTTY && !nonInteractive && format == "human"
}

func isAbsentArmatureLayout(repoPath string, resolveErr error) bool {
	if resolveErr == nil {
		return false
	}
	if !repoPathReachable(repoPath) {
		return false
	}
	_, layoutErr := config.ResolveLayout(repoPath)
	if layoutErr == nil {
		return false
	}
	return missingOpsWorktreePath(layoutErr)
}

func repoPathReachable(repoPath string) bool {
	info, err := os.Stat(repoPath)
	return err == nil && info.IsDir()
}

func missingOpsWorktreePath(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	if !strings.Contains(msg, "armature.ops-worktree-path must be set") {
		return false
	}
	lower := strings.ToLower(msg)
	if strings.Contains(lower, "no such file") ||
		strings.Contains(lower, "cannot change to") ||
		strings.Contains(lower, "permission denied") {
		return false
	}
	return true
}

func rejectUnknownRootArgs(cmd *cobra.Command, args []string) error {
	if versionRequested(cmd) {
		return cobra.NoArgs(cmd, args)
	}
	if len(args) == 0 {
		return nil
	}
	return fmt.Errorf("unknown command %q for %q", args[0], cmd.CommandPath())
}

func stateFromCmd(cmd *cobra.Command) (*executionState, error) {
	if cmd == nil {
		return nil, fmt.Errorf("command context unavailable")
	}
	raw := cmd.Context()
	if raw == nil {
		return nil, fmt.Errorf("command context unavailable")
	}
	state, ok := raw.Value(executionStateKey{}).(*executionState)
	if !ok || state == nil || state.ctx == nil {
		return nil, fmt.Errorf("command execution state unavailable")
	}
	return state, nil
}

func mustState(cmd *cobra.Command) *executionState {
	state, err := stateFromCmd(cmd)
	if err != nil {
		panic(err)
	}
	return state
}

func attachExecutionState(cmd *cobra.Command, ctx *config.Context) {
	if cmd != nil && cmd.Root() != nil {
		ctx.WorkerIDFlag, _ = cmd.Root().PersistentFlags().GetString("worker-id")
	}
	env := envFrom(cmd)
	workerID := slottedWorkerIDFromInvoking(identityRepoPath(ctx), env)
	if workerID == "" {
		workerID = slottedWorkerIDEnv("default", env)
	}
	ctx.StateDir = stateDirFor(ctx, workerID)
	state := &executionState{ctx: ctx, tracker: initPushDeps(ctx)}
	baseCtx := cmd.Context()
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	if sess := sessionFrom(cmd); sess != nil {
		baseCtx = context.WithValue(baseCtx, sessionKey{}, sess)
	}
	cmd.SetContext(context.WithValue(baseCtx, executionStateKey{}, state))
}

func opsHistoryPrefixes(appCtx *config.Context, opsRepoPath string) (opsPrefix, legacyOpsPrefix string) {
	issuesRel := "."
	if appCtx.IssuesDir != "" && opsRepoPath != "" {
		if rel, relErr := filepath.Rel(opsRepoPath, appCtx.IssuesDir); relErr == nil {
			issuesRel = rel
		}
	}
	return filepath.Join(issuesRel, "ops"), filepath.Join(".armature", "ops")
}

func currentCtx(cmd *cobra.Command) *config.Context {
	return mustState(cmd).ctx
}

func invocationRepoPath(cmd *cobra.Command) string {
	return repoPathFromCmd(cmd)
}

func stateDirFor(ctx *config.Context, workerID string) string {
	if ctx.WorktreePath != "" {
		return filepath.Join(ctx.WorktreePath, "state", workerID)
	}
	return filepath.Join(ctx.IssuesDir, "state", workerID)
}

func identityRepoPath(ctx *config.Context) invokingWorktreePath {
	if ctx == nil {
		return ""
	}
	if ctx.InvocationPath != "" {
		return invokingWorktreePath(ctx.InvocationPath)
	}
	return invokingWorktreePath(ctx.RepoPath)
}

func contextGitDir(ctx *config.Context) mainGitDir {
	if ctx == nil {
		return ""
	}
	return mainGitDir(ctx.RepoPath)
}

func resolveWorkerAndLogCmd(cmd *cobra.Command) (string, string, error) {
	return resolveWorkerAndLogWithEnv(currentCtx(cmd), envFrom(cmd))
}

func resolveWorkerAndLog(ctx *config.Context) (string, string, error) {
	return resolveWorkerAndLogWithEnv(ctx, OSEnv())
}

func resolveWorkerAndLogWithEnv(ctx *config.Context, env Env) (string, string, error) {
	if ctx == nil {
		return "", "", fmt.Errorf("worker not initialized: command context unavailable")
	}
	ident, err := worker.ResolveIdentity(worker.IdentityInput{
		RepoPath:     identityRepoPath(ctx).String(),
		IssuesDir:    ctx.IssuesDir,
		FlagWorkerID: ctx.WorkerIDFlag,
		EnvWorkerID:  envLookup(env, "ARM_WORKER_ID"),
		EnvLogSlot:   envLookup(env, "ARM_LOG_SLOT"),
	})
	if err != nil {
		return "", "", fmt.Errorf("worker not initialized: %w", err)
	}
	return ident.ID, opsLogPath(ctx.IssuesDir, ident.ID), nil
}

func opsLogPath(issuesDir, ownerID string) string {
	return filepath.Join(issuesDir, "ops", ownerID+".log")
}

func slottedWorkerID(workerID string) string {
	return slottedWorkerIDEnv(workerID, OSEnv())
}

func slottedWorkerIDEnv(workerID string, env Env) string {
	id, err := slottedWorkerIDCheckedEnv(workerID, env)
	if err != nil {
		return ""
	}
	return id
}

func slottedWorkerIDChecked(workerID string) (string, error) {
	return slottedWorkerIDCheckedEnv(workerID, OSEnv())
}

func slottedWorkerIDCheckedEnv(workerID string, env Env) (string, error) {
	slot := envLookup(env, "ARM_LOG_SLOT")
	if slot == "" {
		return workerID, nil
	}
	if err := worker.ValidateLogSlot(slot); err != nil {
		return "", err
	}
	return workerID + "~" + slot, nil
}

func withWorkerLogLock(ctx *config.Context, logPath string, fn func() error) error {
	if ctx == nil {
		return fn()
	}
	id := strings.TrimSuffix(filepath.Base(logPath), ".log")
	unlock, err := worker.LockLogID(contextGitDir(ctx).String(), id)
	if err != nil {
		return err
	}
	defer unlock()
	return fn()
}

func nowEpoch() int64 {
	return time.Now().Unix()
}

func worktreeGit(ctx *config.Context) *adapters.Client {
	if ctx == nil || ctx.WorktreePath == "" {
		return nil
	}
	return adapters.New(ctx.WorktreePath)
}

func worktreeGitCmd(cmd *cobra.Command) *adapters.Client {
	ctx := currentCtx(cmd)
	if ctx == nil || ctx.WorktreePath == "" {
		return nil
	}
	return gitAt(cmd, ctx.WorktreePath)
}

func parseAcceptanceJSON(acceptanceJSON string) (json.RawMessage, error) {
	if acceptanceJSON == "" {
		return nil, nil
	}
	var raw json.RawMessage
	if err := json.Unmarshal([]byte(acceptanceJSON), &raw); err != nil {
		return nil, fmt.Errorf("invalid --acceptance JSON: %w", err)
	}
	return raw, nil
}

func resolveIssueID(flag string, args []string) (string, error) {
	if flag == "" && len(args) > 0 {
		flag = args[0]
	}
	if flag == "" {
		return "", fmt.Errorf("issue ID is required (via --issue flag or positional argument)")
	}
	return flag, nil
}

func writeCommandResult(cmd *cobra.Command, jsonValue any, humanFormat string, humanArgs ...any) {
	if structuredFormat(cmd) {
		fmt.Fprintln(cmd.OutOrStdout(), string(mustMarshal(jsonValue)))
		return
	}
	fmt.Fprintf(cmd.OutOrStdout(), humanFormat, humanArgs...)
}

func isStructuredFormat(format string) bool {
	return format == "json" || format == "agent"
}

func structuredFormat(cmd *cobra.Command) bool {
	format, _ := cmd.Root().PersistentFlags().GetString("format")
	return isStructuredFormat(format)
}

func writeCommandEnvelope(w io.Writer, key string, items any, help []string, decorate func(*output.Envelope) error) error {
	env, err := output.NewEnvelope(key, items, help)
	if err != nil {
		return err
	}
	if decorate != nil {
		if err := decorate(env); err != nil {
			return err
		}
	}
	return output.WriteEnvelope(w, env)
}

var unknownFlagNamePattern = regexp.MustCompile(`unknown (?:shorthand )?flag: ('[^']+'|--\S+|-\S+)`)

func failLoudFlagError(cmd *cobra.Command, err error) error {
	if err == nil {
		return nil
	}
	var cf *armerrors.CommandFailure
	if errors.As(err, &cf) {
		return err
	}
	cause := err.Error()
	if name := flagNameFromParseError(err); name != "" && !strings.Contains(cause, name) {
		cause = "unknown flag: " + name
	}
	valid := validFlagNames(cmd)
	if len(valid) > 0 {
		cause = cause + "; valid flags: " + strings.Join(valid, ", ")
	}
	return armerrors.Wrap(armerrors.CodeUSAGE, cause, []string{"arm --help"}, err)
}

func flagNameFromParseError(err error) string {
	if err == nil {
		return ""
	}
	m := unknownFlagNamePattern.FindStringSubmatch(err.Error())
	if len(m) < 2 {
		return ""
	}
	return strings.Trim(m[1], "'")
}

func validFlagNames(cmd *cobra.Command) []string {
	if cmd == nil {
		return nil
	}
	seen := map[string]bool{}
	var names []string
	add := func(name string) {
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		names = append(names, name)
	}
	visit := func(f *pflag.Flag) {
		if f == nil || f.Hidden {
			return
		}
		add("--" + f.Name)
		if f.Shorthand != "" {
			add("-" + f.Shorthand)
		}
	}
	cmd.Flags().VisitAll(visit)
	sort.Strings(names)
	return names
}

func initPushDeps(ctx *config.Context) ops.PendingPushTracker {
	if ctx != nil && ctx.WorktreePath != "" {
		return ops.NewFilePushTracker(ctx.StateDir)
	}
	return ops.NoTracker{}
}

func appendOp(ctx *config.Context, logPath string, op ops.Op) error {
	if ctx == nil {
		return fmt.Errorf("appendOp: command context unavailable")
	}
	if err := refuseIntroduction(ctx, []ops.Op{op}); err != nil {
		return err
	}
	return withWorkerLogLock(ctx, logPath, func() error {
		return ops.AppendAndCommit(logPath, ctx.WorktreePath, op, worktreeGit(ctx))
	})
}

func appendMergedIfCurrent(
	ctx *config.Context,
	git *adapters.Client,
	logPath, workerID string,
	expected materialize.Issue,
	integration string,
	explicitInto bool,
	pr string,
) (bool, error) {
	if ctx == nil {
		return false, fmt.Errorf("appendMergedIfCurrent: command context unavailable")
	}
	var wrote bool
	err := withWorkerLogLock(ctx, logPath, func() error {
		live, allOps, replayErr := replayIssueOps(ctx.IssuesDir, expected.ID)
		if replayErr != nil {
			return replayErr
		}
		if live == nil || live.Status != ops.StatusDone {
			return nil
		}
		if live.Base != expected.Base || live.Tip != expected.Tip {
			return nil
		}
		if !explicitInto && live.IntegrationBranch != expected.IntegrationBranch {
			return nil
		}
		integ := integration
		if !explicitInto {
			integ = live.IntegrationBranch
		}
		if integ == "" {
			integ = live.IntegrationBranch
		}
		res := promotion.Evaluate(git, promotion.Input{
			Issue:       promotionIssueFacts(*live),
			PriorOps:    allOps,
			Integration: integ,
			PR:          pr,
		})
		if !res.Promote {
			return nil
		}
		op := ops.Op{
			Type:      ops.OpTransition,
			TargetID:  expected.ID,
			Timestamp: nowEpoch(),
			WorkerID:  workerID,
			Payload:   res.MergedPayload,
		}
		if err := refuseIntroduction(ctx, []ops.Op{op}); err != nil {
			return err
		}
		if err := ops.AppendAndCommit(logPath, ctx.WorktreePath, op, worktreeGit(ctx)); err != nil {
			return err
		}
		wrote = true
		return nil
	})
	return wrote, err
}

type afterIntegrateHook struct {
	run func() error
}

func skipAfterIntegrate() afterIntegrateHook {
	return afterIntegrateHook{run: func() error { return nil }}
}

func runAfterIntegrate(fn func() error) afterIntegrateHook {
	if fn == nil {
		panic("afterIntegrate hook is required")
	}
	return afterIntegrateHook{run: fn}
}

func (h afterIntegrateHook) runAfterIntegrate() error {
	if h.run == nil {
		panic("afterIntegrate hook is required")
	}
	return h.run()
}

func appendHighStakesOp(state *executionState, logPath string, op ops.Op, after afterIntegrateHook) error {
	_, err := appendHighStakesOpIfAfter(state, logPath, op, nil, after)
	return err
}

func appendHighStakesOpsExemptIntroduction(state *executionState, logPath string, proposed []ops.Op, after afterIntegrateHook) error {
	if state == nil || state.ctx == nil {
		return fmt.Errorf("appendHighStakesOp: command context unavailable")
	}
	if len(proposed) > 0 {
		ctx := state.ctx
		gc := worktreeGit(ctx)
		err := withWorkerLogLock(ctx, logPath, func() error {
			return ops.AppendOpsAndCommit(logPath, ctx.WorktreePath, proposed, gc)
		})
		if err != nil {
			return err
		}
	}
	return publishLocalArmatureTipAfter(state, after)
}

func recheckForeignChildrenAfterIntegrate(ctx *config.Context, plan *decompose.Plan) afterIntegrateHook {
	if ctx == nil || plan == nil {
		return skipAfterIntegrate()
	}
	return runAfterIntegrate(func() error {
		snap, err := newSnapshotStore(ctx).Load(context.Background())
		if err != nil {
			return err
		}
		state := snap.State
		if state == nil {
			state = &materialize.State{Issues: make(map[string]*materialize.Issue)}
		}
		return decompose.CheckForeignChildren(plan, state)
	})
}

func appendHighStakesOpIfAfter(state *executionState, logPath string, op ops.Op, proceed func() (bool, error), after afterIntegrateHook) (bool, error) {
	if state == nil || state.ctx == nil {
		return false, fmt.Errorf("appendHighStakesOp: command context unavailable")
	}
	ctx := state.ctx
	tracker := state.tracker
	if err := refuseIntroduction(ctx, []ops.Op{op}); err != nil {
		return false, err
	}
	gc := worktreeGit(ctx)
	var wrote bool
	err := withWorkerLogLock(ctx, logPath, func() error {
		var inner error
		wrote, inner = ops.AppendAndCommitIf(logPath, ctx.WorktreePath, op, gc, proceed)
		return inner
	})
	if err != nil {
		return wrote, err
	}
	return wrote, pushOpsBranchAfter(ctx, opsPublishGit(ctx, gc), tracker, after, true)
}

func publishLocalArmatureTipAfter(state *executionState, after afterIntegrateHook) error {
	if state == nil || state.ctx == nil {
		return fmt.Errorf("appendHighStakesOp: command context unavailable")
	}
	ctx := state.ctx
	return pushOpsBranchAfter(ctx, opsPublishGit(ctx, worktreeGit(ctx)), state.tracker, after, true)
}

type opsPublishError struct {
	class opsPublishClass
	err   error
}

func newOpsPublishError(err error) *opsPublishError {
	class := classifyGitPushFailureErr(err)
	if class == "" {
		class = opsPublishClassOther
	}
	return &opsPublishError{class: class, err: err}
}

func (e *opsPublishError) Error() string {
	class := opsPublishClassOther
	if e != nil && e.class != "" {
		class = e.class
	}
	if e == nil || e.err == nil {
		return "publish _armature class=" + string(class)
	}
	return "publish _armature class=" + string(class) + ": " + e.err.Error()
}

func (e *opsPublishError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.err
}

func isLocalArmatureTipPublishError(err error) bool {
	var pub *opsPublishError
	return errors.As(err, &pub)
}

func opsPublishGit(ctx *config.Context, gc *adapters.Client) *adapters.Client {
	if gc == nil || ctx == nil || ctx.WorktreePath == "" {
		return nil
	}
	if _, err := os.Stat(filepath.Join(ctx.WorktreePath, ".git")); err != nil {
		return nil
	}
	return gc
}

type opsBranchPublisher interface {
	Push(branch string) error
	FetchAndRebase(branch string) error
}

func publishArmatureSequence(gc opsBranchPublisher, after afterIntegrateHook) error {
	err := gc.Push("_armature")
	if err == nil {
		return nil
	}
	if rbErr := gc.FetchAndRebase("_armature"); rbErr != nil {
		return rbErr
	}
	if vErr := after.runAfterIntegrate(); vErr != nil {
		return vErr
	}
	return gc.Push("_armature")
}

func pushOpsBranchAfter(ctx *config.Context, gc *adapters.Client, tracker ops.PendingPushTracker, after afterIntegrateHook, skipValidate bool) error {
	if !skipValidate && ctx != nil {
		if err := refusePublishedGraph(ctx, gc); err != nil {
			return newOpsPublishError(err)
		}
	}
	if gc != nil {
		if err := publishArmatureSequence(gc, after); err != nil {
			return newOpsPublishError(err)
		}
	}
	if tracker != nil {
		_ = tracker.Reset() //nolint:errcheck // pending-push tracker reset is best-effort after the ops branch publish
	}
	return nil
}

func pushOpsBranchAlwaysResetTracker(ctx *config.Context, gc *adapters.Client, tracker ops.PendingPushTracker) {
	if err := pushOpsBranchAfter(ctx, gc, tracker, skipAfterIntegrate(), true); err != nil && tracker != nil {
		_ = tracker.Reset() //nolint:errcheck // reset the pending-push tracker when the ops publish fails
	}
}

func appendLowStakesOp(state *executionState, logPath string, op ops.Op) error {
	return appendLowStakesOps(state, logPath, []ops.Op{op})
}

func appendLowStakesOps(state *executionState, logPath string, proposed []ops.Op) error {
	if state == nil || state.ctx == nil {
		return fmt.Errorf("appendLowStakesOp: command context unavailable")
	}
	if len(proposed) == 0 {
		return nil
	}
	ctx := state.ctx
	tracker := state.tracker
	if err := refuseIntroduction(ctx, proposed); err != nil {
		return err
	}
	gc := worktreeGit(ctx)
	threshold := ctx.Config.LowStakesPushThreshold
	if threshold <= 0 {
		threshold = config.DefaultPendingOpCount
	}
	err := withWorkerLogLock(ctx, logPath, func() error {
		for _, op := range proposed {
			if err := ops.AppendAndCommit(logPath, ctx.WorktreePath, op, gc); err != nil {
				return err
			}
			n, err := tracker.Increment()
			if err != nil {
				return err
			}
			if config.PendingOps(n) >= threshold {
				pushOpsBranchAlwaysResetTracker(ctx, opsPublishGit(ctx, gc), tracker)
			}
		}
		return nil
	})
	return err
}

func refuseIntroduction(ctx *config.Context, proposed []ops.Op) error {
	if ctx == nil {
		return fmt.Errorf("refuseIntroduction: command context unavailable")
	}
	var check []ops.Op
	for _, op := range proposed {
		if ops.AffectsValidity(op.Type) {
			check = append(check, op)
		}
	}
	if len(check) == 0 {
		return nil
	}
	opsDir := filepath.Join(ctx.IssuesDir, "ops")
	allOps, err := readAllOpsFromDir(opsDir)
	if err != nil {
		return fmt.Errorf("load ops for introduction check: %w", err)
	}

	state, skipped, firstApplyErr := materialize.ReplayOpsTolerant(allOps)
	if skipped > 0 {
		fmt.Fprintf(os.Stderr, "warning: introduction replay skipped %d op(s); first error: %v\n", skipped, firstApplyErr)
	}
	manifestData, err := adapters.ReadManifestFile(filepath.Join(ctx.IssuesDir, "sources"))
	if err != nil {
		return fmt.Errorf("read manifest: %w", err)
	}
	return decompose.CheckGraphIntroduction(state, check, validate.Options{
		Strict:  true,
		Sources: sourceSetFromManifestBytes(manifestData),
		Now:     nowEpoch(),
	})
}

func sourceSetFromManifestBytes(data []byte) validate.SourceSet {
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

func extractFieldsFromIssue(issue *materialize.Issue, fieldList string) []string {
	if issue == nil {
		return []string{}
	}

	fields := strings.Split(fieldList, ",")
	var result []string

	for _, field := range fields {
		field = strings.TrimSpace(field)
		var value string
		switch field {
		case "id":
			value = issue.ID
		case "title":
			value = issue.Title
		case "type":
			value = issue.Type
		case "status":
			value = issue.Status
		case "parent":
			value = issue.Parent
		case "outcome":
			value = issue.Outcome
		case "scope":
			value = strings.Join(issue.Scope, ",")
		case "priority":
			value = issue.Priority
		case "assigned_worker":
			value = issue.AssignedWorker
		case "claimed_by":
			value = issue.ClaimedBy
		case "blocked_by":
			value = renderStringSlice(issue.BlockedBy)
		case "blocks":
			value = renderStringSlice(issue.Blocks)
		case "branch":
			value = issue.Branch
		case "base":
			value = issue.Base
		case "tip":
			value = issue.Tip
		case "pr":
			value = issue.PR
		case "integration_branch":
			value = issue.IntegrationBranch
		case "target_sha":
			value = issue.TargetSHA
		case "combined_patch_id":
			value = issue.CombinedPatchID
		case "matched_commit":
			value = issue.MatchedCommit
		case "derived":
			if issue.RollupStatusBefore != "" {
				value = "true"
			}
		default:
			value = ""
		}
		result = append(result, value)
	}

	return result
}

func renderStringSlice(values []string) string {
	if len(values) == 0 {
		return "[]"
	}
	rendered, err := json.Marshal(values)
	if err != nil {
		return "[]"
	}
	return string(rendered)
}

func readAllOpsFromDir(opsDir string) ([]ops.Op, error) {
	loaded, err := ops.LoadFromDirValidated(opsDir)
	if err != nil {
		return nil, err
	}
	emitSnapWarnings(os.Stderr, loaded.Warnings)
	return ops.ExtractOps(loaded.Items), nil
}

func newSnapshotStore(ctx *config.Context) *snapshot.Store {
	opsDir := filepath.Join(ctx.IssuesDir, "ops")
	stateDir := ctx.StateDir
	return snapshot.NewStore(opsDir, stateDir).WithOpsWorktree(ctx.WorktreePath)
}

func issuesMatchingScope(index materialize.Index, pred func(string) bool) []string {
	var affected []string
	for id, entry := range index {
		for _, scopeEntry := range entry.Scope {
			if pred(scopeEntry) {
				affected = append(affected, id)
				break
			}
		}
	}
	sort.Strings(affected)
	return affected
}
