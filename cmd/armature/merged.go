package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/scullxbones/armature/internal/adapters"
	"github.com/scullxbones/armature/internal/config"
	"github.com/scullxbones/armature/internal/delivery"
	"github.com/scullxbones/armature/internal/deliverygate"
	armerrors "github.com/scullxbones/armature/internal/errors"
	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/promotion"
	"github.com/scullxbones/armature/internal/snapshot"
	"github.com/scullxbones/armature/internal/worktree"
	"github.com/spf13/cobra"
)

func hookLogContainsEntry(gitDir, kind string) (bool, error) {
	logPath := filepath.Join(gitDir, "armature-hook.log")
	data, err := os.ReadFile(logPath) //nolint:gosec
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("read hook log %s: %w", logPath, err)
	}

	for line := range strings.SplitSeq(string(data), "\n") {
		_, rest, found := strings.Cut(line, " ")
		if found && strings.HasPrefix(rest, kind) {
			return true, nil
		}
	}
	return false, nil
}

func resolveBoundWorktree(worktrees []worktree.Meta, issue materialize.Issue) (worktree.Meta, worktree.Resolution, error) {
	item, res := worktree.SelectByIssue(worktrees, issue.ID, issue.WorktreePath)
	if res == worktree.Ambiguous {
		return worktree.Meta{}, res, fmt.Errorf("issue %s has ambiguous bound worktrees; disambiguate before merging", issue.ID)
	}
	return item, res, nil
}

type mergedViolationGateRead struct {
	GitDir  string
	Binding string
}

type gateReadWideningPath struct {
	Path string
}

func locateMergedViolationGateRead(repoPath string, issue materialize.Issue) (mergedViolationGateRead, bool, error) {
	worktrees, err := worktree.List(armIO(), repoPath)
	if err != nil {
		return mergedViolationGateRead{}, false, fmt.Errorf("read worktree inventory: %w", err)
	}
	item, res, err := resolveBoundWorktree(worktrees, issue)
	if err != nil {
		return mergedViolationGateRead{}, false, err
	}
	worktreePath := item.Path
	if res == worktree.NotFound {
		worktreePath = unboundWorktreeForGateReadWidening(worktrees, issue).Path
	}
	if worktreePath == "" {
		return mergedViolationGateRead{}, false, nil
	}

	gitDir, err := worktree.ResolveGitDir(worktreePath)
	if err != nil {
		return mergedViolationGateRead{}, false, fmt.Errorf("resolve worktree git dir for %s: %w", worktreePath, err)
	}
	binding, bindErr := worktree.ReadBinding(gitDir)
	if bindErr != nil {
		return mergedViolationGateRead{}, false, fmt.Errorf("read worktree binding %s: %w", filepath.Join(gitDir, "armature-issue-id"), bindErr)
	}
	return mergedViolationGateRead{GitDir: gitDir, Binding: binding}, true, nil
}

func unboundWorktreeForGateReadWidening(worktrees []worktree.Meta, issue materialize.Issue) gateReadWideningPath {
	branchName := materialize.DeriveBranchName(issue.Type, issue.ID)
	if branchName == "" {
		return gateReadWideningPath{}
	}
	wantRef := "refs/heads/" + branchName
	for _, candidate := range worktrees {
		if candidate.Binding == "" && candidate.Branch == wantRef {
			return gateReadWideningPath{Path: candidate.Path}
		}
	}
	return gateReadWideningPath{}
}

func issueWorktreeHasViolations(repoPath string, issue materialize.Issue) (bool, error) {
	target, ok, err := locateMergedViolationGateRead(repoPath, issue)
	if err != nil {
		return false, err
	}
	if !ok {
		if issue.Status == ops.StatusDone {
			return false, fmt.Errorf("no worktree or hook-log target exists for done issue %s", issue.ID)
		}
		return false, nil
	}
	if target.Binding != "" && target.Binding != issue.ID {
		return false, nil
	}
	return hookLogContainsEntry(target.GitDir, "violation:")
}

type worktreeRemoveOutcome int

const (
	worktreeSkipped worktreeRemoveOutcome = iota
	worktreeRemoved
)

func removeClaimExclusionAfterWorktreeRemovalLocked(repoPath, destination, pattern string) error {
	if pattern == "" {
		return nil
	}
	worktrees, err := worktree.List(armIO(), repoPath)
	if err != nil {
		return fmt.Errorf("inspect worktrees before exclusion cleanup: %w", err)
	}
	want := worktree.NormalizePathAllowingMissing(destination)
	for _, item := range worktrees {
		if worktree.NormalizePathAllowingMissing(item.Path) == want {
			return fmt.Errorf("worktree at %s still exists; retaining exclusion", destination)
		}
	}
	if _, err := updateGitExcludeTrackedLocked(repoPath, "", pattern); err != nil {
		return fmt.Errorf("remove claim exclusion %q: %w", pattern, err)
	}
	return nil
}

func removeWorktreeForIssueTracked(repoPath string, issue materialize.Issue, errWriter io.Writer) (worktreeRemoveOutcome, error) {
	worktrees, err := worktree.List(armIO(), repoPath)
	if err != nil {
		return worktreeSkipped, fmt.Errorf("read worktree inventory: %w", err)
	}
	item, res, err := resolveBoundWorktree(worktrees, issue)
	if err != nil {
		return worktreeSkipped, err
	}
	if res != worktree.Bound {
		if widening := unboundWorktreeForGateReadWidening(worktrees, issue); widening.Path != "" {
			_, _ = fmt.Fprintf(errWriter,
				"Warning: worktree at %s is on branch %s but not bound to %s; skipping removal\n",
				widening.Path, materialize.DeriveBranchName(issue.Type, issue.ID), issue.ID)
		}
		return worktreeSkipped, nil
	}
	return removeWorktreeAtPathTracked(repoPath, issue, item.Path, errWriter)
}

func removeWorktreeAtPathTracked(repoPath string, issue materialize.Issue, selectedPath string, errWriter io.Writer) (worktreeRemoveOutcome, error) {
	gitClient := adapters.New(repoPath)
	removed, warning, err := worktree.RemoveAtPath(
		issue.ID,
		materialize.DeriveBranchName(issue.Type, issue.ID),
		selectedPath,
		func() ([]worktree.Meta, error) { return worktree.List(armIO(), repoPath) },
		func(a, b string) bool { return worktree.NormalizePath(a) == worktree.NormalizePath(b) },
		worktree.ResolveGitDir,
		worktree.ReadBinding,
		func(gitDir string) (bool, error) { return hookLogContainsEntry(gitDir, "pass-through:") },
		func(path string) (string, bool, error) {
			return deliverygate.RecordedClaimedBranch(armIO(), path)
		},
		readClaimExclusionMarker,
		func() (func(), error) {
			flock, lockErr := acquireBlockingGitExcludeFlock(repoPath)
			if lockErr != nil {
				return nil, lockErr
			}
			return flock.Release, nil
		},
		gitClient.RemoveWorktree,
		func(branch string) error {
			return gitClient.UnsetGitConfig(deliverygate.ParentBranchConfigKey(branch))
		},
		func(path, pattern string) error {
			return removeClaimExclusionAfterWorktreeRemovalLocked(repoPath, path, pattern)
		},
	)
	if warning != "" {
		_, _ = fmt.Fprint(errWriter, warning)
	}
	if removed {
		return worktreeRemoved, err
	}
	return worktreeSkipped, err
}

func newMergedCmd() *cobra.Command {
	var issueID, pr string
	var force bool

	cmd := &cobra.Command{
		Use:   "merged",
		Short: "Promote a done leaf when its recorded delivery is on the target",
		RunE: func(cmd *cobra.Command, args []string) error {
			return mapMergedError(runMerged(cmd, issueID, pr, force))
		},
	}

	cmd.Flags().StringVar(&issueID, "issue", "", "issue ID")
	cmd.Flags().StringVar(&pr, "pr", "", "PR number or URL")
	cmd.Flags().BoolVar(&force, "force", false, "force merge despite violations in hook log")
	_ = cmd.MarkFlagRequired("issue")
	return cmd
}

func runMerged(cmd *cobra.Command, issueID, pr string, force bool) error {
	session, found, status, err := newMergedSession(cmd, issueID, pr)
	if err != nil {
		return err
	}
	return promotion.RunMerged(issueID, pr, force, found, status, &session)
}

type mergedSession struct {
	cmd         *cobra.Command
	ctx         *config.Context
	store       *snapshot.Store
	index       materialize.Index
	issueID     string
	pr          string
	issue       *materialize.Issue
	live        *materialize.Issue
	integration string
	graph       promotion.Graph
	opts        promotion.PlanOpts
	git         *adapters.Client
	workerID    string
	logPath     string
	workerReady bool
}

func newMergedSession(cmd *cobra.Command, issueID, pr string) (mergedSession, bool, string, error) {
	ctx := currentCtx(cmd)
	store := newSnapshotStore(ctx)
	index, err := store.ReadIndex()
	if err != nil {
		return mergedSession{}, false, "", fmt.Errorf("read index: %w", err)
	}
	entry, found := index[issueID]
	status := ""
	if found {
		status = entry.Status
	}
	return mergedSession{cmd: cmd, ctx: ctx, store: store, index: index, issueID: issueID, pr: pr}, found, status, nil
}

func (s *mergedSession) LoadIssue() (string, error) {
	issue, err := s.store.ReadIssue(s.issueID)
	if err != nil {
		return "", fmt.Errorf("load issue %s: %w", s.issueID, err)
	}
	s.issue = issue
	return issue.PR, nil
}

func (s *mergedSession) Violations() (bool, error) {
	return issueWorktreeHasViolations(s.ctx.RepoPath, *s.issue)
}

func (s *mergedSession) Prepare() (promotion.Result, promotion.Graph, promotion.PlanOpts, error) {
	allOps, err := readAllOpsFromDir(filepath.Join(s.ctx.IssuesDir, "ops"))
	if err != nil {
		return promotion.Result{}, nil, promotion.PlanOpts{}, fmt.Errorf("read ops: %w", err)
	}
	integration := s.issue.IntegrationBranch
	if integration == "" {
		integration = s.ctx.Config.IntegrationBranchOrDefault()
	}
	graph, graphErr := promotionGraphFromStore(s.store, s.index)
	if graphErr != nil {
		return promotion.Result{}, nil, promotion.PlanOpts{}, fmt.Errorf("promotion graph: %w", graphErr)
	}
	viewer, _, viewerErr := resolveWorkerAndLogCmd(s.cmd)
	if viewerErr != nil {
		viewer = ""
	}
	s.integration = integration
	s.graph = graph
	s.opts = planOptsForRemediation(s.ctx, viewer)
	s.opts.SkipAssessment = true
	res := promotion.Evaluate(s.client(), promotionIssueFacts(*s.issue), allOps, integration, s.pr, graph, s.opts)
	return res, graph, s.opts, nil
}

func (s *mergedSession) worker() (string, string, error) {
	if s.workerReady {
		return s.workerID, s.logPath, nil
	}
	id, path, err := resolveWorkerAndLogCmd(s.cmd)
	if err != nil {
		return "", "", err
	}
	s.workerID = id
	s.logPath = path
	s.workerReady = true
	return id, path, nil
}

func (s *mergedSession) AppendCheck(payload ops.Payload) error {
	state := mustState(s.cmd)
	workerID, logPath, err := s.worker()
	if err != nil {
		return err
	}
	op := ops.Op{
		Type:      ops.OpPromotionCheck,
		TargetID:  s.issueID,
		Timestamp: nowEpoch(),
		WorkerID:  workerID,
		Payload:   payload,
	}
	return appendOp(state.ctx, logPath, op)
}

func (s *mergedSession) AppendPR(payload ops.Payload) error {
	state := mustState(s.cmd)
	workerID, logPath, err := s.worker()
	if err != nil {
		return err
	}
	op := ops.Op{
		Type:      ops.OpTransition,
		TargetID:  s.issueID,
		Timestamp: nowEpoch(),
		WorkerID:  workerID,
		Payload:   payload,
	}
	return appendOp(state.ctx, logPath, op)
}

func (s *mergedSession) Promote() (bool, error) {
	state := mustState(s.cmd)
	workerID, logPath, err := s.worker()
	if err != nil {
		return false, err
	}
	return appendMergedIfCurrent(state.ctx, s.client(), logPath, workerID, *s.issue, s.integration, false, s.pr, true)
}

func (s *mergedSession) Reload() (bool, string, error) {
	live, _, err := replayIssueOps(s.ctx.IssuesDir, s.issueID)
	if err != nil {
		return false, "", err
	}
	s.live = live
	if live == nil {
		return false, "", nil
	}
	return true, live.Status, nil
}

func (s *mergedSession) Reevaluate() (promotion.Result, error) {
	freshOps, err := readAllOpsFromDir(filepath.Join(s.ctx.IssuesDir, "ops"))
	if err != nil {
		return promotion.Result{}, fmt.Errorf("read ops: %w", err)
	}
	freshIssue := s.issue
	if s.live != nil {
		freshIssue = s.live
	}
	return promotion.Evaluate(s.client(), promotionIssueFacts(*freshIssue), freshOps, s.integration, s.pr, s.graph, s.opts), nil
}

func (s *mergedSession) Teardown() error {
	return teardownDeliveryArtifacts(s.ctx.RepoPath, s.client(), *s.issue, s.cmd.ErrOrStderr())
}

func (s *mergedSession) TeardownLive() error {
	return teardownDeliveryArtifacts(s.ctx.RepoPath, s.client(), *s.live, s.cmd.ErrOrStderr())
}

func (s *mergedSession) Stderr(msg string) {
	_, _ = fmt.Fprint(s.cmd.ErrOrStderr(), msg)
}

func (s *mergedSession) Stdout(msg string) {
	_, _ = fmt.Fprint(s.cmd.OutOrStdout(), msg)
}

func (s *mergedSession) client() *adapters.Client {
	if s.git == nil {
		s.git = adapters.New(s.ctx.RepoPath)
	}
	return s.git
}

func teardownDeliveryArtifacts(repoPath string, git *adapters.Client, issue materialize.Issue, errWriter io.Writer) error {
	if err := git.DeleteRef(delivery.RefName(issue.ID)); err != nil {
		return err
	}
	if _, err := removeWorktreeForIssueTracked(repoPath, issue, errWriter); err != nil {
		return err
	}
	return nil
}

const codeMerged1 = "MERGED-1"

func mapMergedError(err error) error {
	if mapped, done := mappedCommandFailure(err); done {
		return mapped
	}
	var promo *promotion.Error
	if errors.As(err, &promo) {
		return armerrors.Map(codeMerged1, promo.Error(), promo.RecoveryActions(), err)
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "required flag"),
		strings.Contains(msg, "issue ID"):
		return armerrors.Wrap(armerrors.CodeUSAGE, msg, []string{"arm merged --help"}, err)
	default:
		return armerrors.Map(codeMerged1, msg, []string{"arm doctor", "arm show"}, err)
	}
}
