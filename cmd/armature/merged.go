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
	items, err := worktree.List(armIO(), repoPath)
	if err != nil {
		return worktreeSkipped, fmt.Errorf("revalidate worktree inventory: %w", err)
	}
	var selected worktree.Meta
	found := false
	for _, item := range items {
		if worktree.NormalizePath(item.Path) == worktree.NormalizePath(selectedPath) {
			selected = item
			found = true
			break
		}
	}
	if !found {
		return worktreeSkipped, nil
	}
	if selected.Binding != issue.ID {
		_, _ = fmt.Fprintf(errWriter, "Warning: worktree at %s is now bound to %s, not %s; skipping removal\n",
			selected.Path, selected.Binding, issue.ID)
		return worktreeSkipped, nil
	}

	gitDir, err := worktree.ResolveGitDir(selected.Path)
	if err != nil {
		return worktreeSkipped, fmt.Errorf("resolve selected worktree %s: %w", selected.Path, err)
	}
	binding, err := worktree.ReadBinding(gitDir)
	if err != nil {
		return worktreeSkipped, fmt.Errorf("revalidate issue binding for %s: %w", selected.Path, err)
	}
	if binding != issue.ID {
		_, _ = fmt.Fprintf(errWriter, "Warning: worktree at %s is bound to %s, not %s; skipping removal\n",
			selected.Path, binding, issue.ID)
		return worktreeSkipped, nil
	}
	hasPassThroughs, err := hookLogContainsEntry(gitDir, "pass-through:")
	if err != nil {
		return worktreeSkipped, fmt.Errorf("read hook log for %s: %w", issue.ID, err)
	}
	if hasPassThroughs {
		_, _ = fmt.Fprintf(errWriter, "Warning: %s has pass-through entries in armature-hook.log\n", issue.ID)
	}

	branchName, recorded, err := deliverygate.RecordedClaimedBranch(armIO(), selected.Path)
	if err != nil {
		return worktreeSkipped, fmt.Errorf("read recorded claimed branch for %s: %w", issue.ID, err)
	}
	if !recorded {
		branchName = materialize.DeriveBranchName(issue.Type, issue.ID)
	}
	claimExclusionPattern, hasClaimExclusion, err := readClaimExclusionMarker(selected.Path)
	if err != nil {
		return worktreeSkipped, fmt.Errorf("read claim exclusion for %s: %w", issue.ID, err)
	}
	excludeFlock := gitDirFlock{}
	if hasClaimExclusion {
		var lockErr error
		excludeFlock, lockErr = acquireBlockingGitExcludeFlock(repoPath)
		if lockErr != nil {
			return worktreeSkipped, fmt.Errorf("acquire claim exclusion lock for %s: %w", issue.ID, lockErr)
		}
	}
	gitClient := adapters.New(repoPath)

	if err := gitClient.RemoveWorktree(selected.Path); err != nil {
		excludeFlock.Release()
		return worktreeSkipped, fmt.Errorf("remove worktree for %s: %w", issue.ID, err)
	}
	parentKey := deliverygate.ParentBranchConfigKey(branchName)
	_ = gitClient.UnsetGitConfig(parentKey) //nolint:errcheck
	if hasClaimExclusion {
		if err := removeClaimExclusionAfterWorktreeRemovalLocked(repoPath, selected.Path, claimExclusionPattern); err != nil {
			excludeFlock.Release()
			return worktreeRemoved, err
		}
	}
	excludeFlock.Release()

	return worktreeRemoved, nil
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
	session, err := newMergedSession(cmd, issueID, pr, force)
	if err != nil {
		return err
	}
	for {
		done, stepErr := session.apply(promotion.PlanMerged(session.facts))
		if done || stepErr != nil {
			return stepErr
		}
	}
}

type mergedSession struct {
	cmd         *cobra.Command
	ctx         *config.Context
	store       *snapshot.Store
	index       materialize.Index
	issue       *materialize.Issue
	live        *materialize.Issue
	facts       promotion.MergedFacts
	integration string
	git         *adapters.Client
	workerID    string
	logPath     string
	workerReady bool
}

func newMergedSession(cmd *cobra.Command, issueID, pr string, force bool) (mergedSession, error) {
	ctx := currentCtx(cmd)
	store := newSnapshotStore(ctx)
	index, err := store.ReadIndex()
	if err != nil {
		return mergedSession{}, fmt.Errorf("read index: %w", err)
	}
	entry, found := index[issueID]
	facts := promotion.MergedFacts{IssueID: issueID, PR: pr, Force: force, Found: found}
	if found {
		facts.Status = entry.Status
	}
	return mergedSession{cmd: cmd, ctx: ctx, store: store, index: index, facts: facts}, nil
}

func (s *mergedSession) apply(plan promotion.MergedPlan) (bool, error) {
	if plan.Stderr != "" {
		_, _ = fmt.Fprint(s.cmd.ErrOrStderr(), plan.Stderr)
	}
	switch {
	case plan.LoadIssue:
		return false, s.loadIssue()
	case plan.CheckViolations:
		s.checkViolations()
		return false, nil
	case plan.Evaluate:
		return false, s.evaluate()
	case plan.AppendCheck:
		return false, s.appendCheck()
	case plan.AppendPR:
		return false, s.appendPR(plan)
	case plan.Promote:
		return false, s.promote()
	case plan.LoadRace:
		return false, s.loadRace()
	case plan.EvaluateRace:
		return false, s.evaluateRace()
	default:
		return true, s.finish(plan)
	}
}

func (s *mergedSession) loadIssue() error {
	issue, err := s.store.ReadIssue(s.facts.IssueID)
	if err != nil {
		return fmt.Errorf("load issue %s: %w", s.facts.IssueID, err)
	}
	s.issue = issue
	s.facts.Loaded = true
	s.facts.RecordedPR = issue.PR
	return nil
}

func (s *mergedSession) checkViolations() {
	has, err := issueWorktreeHasViolations(s.ctx.RepoPath, *s.issue)
	s.facts.ViolationsChecked = true
	s.facts.HasViolations = has
	s.facts.ViolationErr = err
}

func (s *mergedSession) evaluate() error {
	allOps, err := readAllOpsFromDir(filepath.Join(s.ctx.IssuesDir, "ops"))
	if err != nil {
		return fmt.Errorf("read ops: %w", err)
	}
	integration := s.issue.IntegrationBranch
	if integration == "" {
		integration = s.ctx.Config.IntegrationBranchOrDefault()
	}
	graph, graphErr := promotionGraphFromStore(s.store, s.index)
	if graphErr != nil {
		return fmt.Errorf("promotion graph: %w", graphErr)
	}
	viewer, _, viewerErr := resolveWorkerAndLogCmd(s.cmd)
	if viewerErr != nil {
		viewer = ""
	}
	s.integration = integration
	s.facts.Graph = graph
	s.facts.Opts = planOptsForRemediation(s.ctx, viewer)
	s.facts.Result = promotion.Evaluate(s.client(), promotion.Input{
		Issue:       promotionIssueFacts(*s.issue),
		PriorOps:    allOps,
		Integration: integration,
		PR:          s.facts.PR,
		Graph:       graph,
		Opts:        s.facts.Opts,
	})
	s.facts.Evaluated = true
	return nil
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

func (s *mergedSession) appendCheck() error {
	state := mustState(s.cmd)
	workerID, logPath, err := s.worker()
	if err != nil {
		return err
	}
	op := ops.Op{
		Type:      ops.OpPromotionCheck,
		TargetID:  s.facts.IssueID,
		Timestamp: nowEpoch(),
		WorkerID:  workerID,
		Payload:   s.facts.Result.CheckPayload,
	}
	if err := appendOp(state.ctx, logPath, op); err != nil {
		return err
	}
	s.facts.CheckAppended = true
	return nil
}

func (s *mergedSession) appendPR(plan promotion.MergedPlan) error {
	state := mustState(s.cmd)
	workerID, logPath, err := s.worker()
	if err != nil {
		return err
	}
	op := ops.Op{
		Type:      ops.OpTransition,
		TargetID:  s.facts.IssueID,
		Timestamp: nowEpoch(),
		WorkerID:  workerID,
		Payload:   plan.Payload,
	}
	if err := appendOp(state.ctx, logPath, op); err != nil {
		return err
	}
	s.facts.PRAppended = true
	return nil
}

func (s *mergedSession) promote() error {
	state := mustState(s.cmd)
	workerID, logPath, err := s.worker()
	if err != nil {
		return err
	}
	wrote, err := appendMergedIfCurrent(state.ctx, s.client(), logPath, workerID, *s.issue, s.integration, false, s.facts.PR)
	if err != nil {
		return err
	}
	s.facts.PromoteAttempted = true
	s.facts.PromoteWrote = wrote
	return nil
}

func (s *mergedSession) loadRace() error {
	live, _, err := replayIssueOps(s.ctx.IssuesDir, s.facts.IssueID)
	if err != nil {
		return err
	}
	s.live = live
	s.facts.RaceLoaded = true
	s.facts.LivePresent = live != nil
	if live != nil {
		s.facts.LiveStatus = live.Status
	}
	return nil
}

func (s *mergedSession) evaluateRace() error {
	freshOps, err := readAllOpsFromDir(filepath.Join(s.ctx.IssuesDir, "ops"))
	if err != nil {
		return fmt.Errorf("read ops: %w", err)
	}
	freshIssue := s.issue
	if s.live != nil {
		freshIssue = s.live
	}
	s.facts.Result = promotion.Evaluate(s.client(), promotion.Input{
		Issue:       promotionIssueFacts(*freshIssue),
		PriorOps:    freshOps,
		Integration: s.integration,
		PR:          s.facts.PR,
		Graph:       s.facts.Graph,
		Opts:        s.facts.Opts,
	})
	s.facts.RaceEvaluated = true
	return nil
}

func (s *mergedSession) finish(plan promotion.MergedPlan) error {
	if plan.Teardown {
		if err := teardownDeliveryArtifacts(s.ctx.RepoPath, s.client(), *s.issue, s.cmd.ErrOrStderr()); err != nil {
			return err
		}
	}
	if plan.TeardownLive {
		if err := teardownDeliveryArtifacts(s.ctx.RepoPath, s.client(), *s.live, s.cmd.ErrOrStderr()); err != nil {
			return err
		}
	}
	if plan.Line != "" {
		_, _ = fmt.Fprint(s.cmd.OutOrStdout(), plan.Line)
	}
	return plan.Err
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
