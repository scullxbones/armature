package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/scullxbones/armature/internal/adapters"
	"github.com/scullxbones/armature/internal/config"
	"github.com/scullxbones/armature/internal/delivery"
	"github.com/scullxbones/armature/internal/deliverygate"
	armerrors "github.com/scullxbones/armature/internal/errors"
	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/output"
	"github.com/scullxbones/armature/internal/worktree"
	"github.com/spf13/cobra"
)

func newTransitionCmd() *cobra.Command {
	var issueID, to, outcome, branch, pr, fieldFlag, baseSHA, tipSHA string
	var force, skipDeliveryGate bool

	cmd := &cobra.Command{
		Use:   "transition [issue-id]",
		Short: "Transition an issue to a new status",
		Long: `Move an issue to a new status (e.g., from in-progress to done).

Valid status transitions depend on the current status and workflow rules. Provide the target
status with --to (required). You may optionally record an outcome description, branch name,
or PR number to document the completion context.

When transitioning to done, you cannot be on main/master branch unless you use --force.
This enforces branch + PR discipline.

arm transition --to merged is refused. Promote a done leaf with arm merged --issue.

Repeating a transition whose payload is byte-identical to the issue's current
recorded state is a no-op at exit 0: nothing is appended, and the command says
so. A same-status transition with a changed payload (for example a richer
outcome) appends as an amendment at exit 0.`,
		Example: `  # Transition an issue to done with an outcome
  $ arm transition E6-S4-T2 --to done --outcome "Implemented all required features"

  # Promote a done leaf after its delivery lands
  $ arm merged --issue E6-S4-T2 --pr 1234

  # Override branch check with --force
  $ arm transition E6-S4-T2 --to done --outcome "..." --force`,
		Args: func(cmd *cobra.Command, args []string) error {
			return mapTransitionError(cobra.MaximumNArgs(1)(cmd, args))
		},
		RunE: func(cmd *cobra.Command, args []string) (err error) {
			defer func() { err = mapTransitionError(err) }()
			issueID, err = resolveIssueID(issueID, args)
			if err != nil {
				return err
			}
			if err = ops.RejectTransitionTarget(to, skipDeliveryGate); err != nil {
				return presentTransitionError(issueID, err)
			}
			loaded, err := loadTransition(cmd, transitionRequest{
				issueID: issueID, to: to, outcome: outcome, branch: branch, pr: pr,
				base: baseSHA, tip: tipSHA, force: force, skipDeliveryGate: skipDeliveryGate,
			})
			if err != nil {
				return err
			}
			plan, err := ops.PlanTransition(loaded.facts)
			if err != nil {
				return presentTransitionError(issueID, err)
			}
			return applyTransitionPlan(cmd, loaded, plan, fieldFlag)
		},
	}

	cmd.Flags().StringVar(&issueID, "issue", "", "issue ID")
	cmd.Flags().StringVar(&to, "to", "", "target status")
	cmd.Flags().StringVar(&outcome, "outcome", "", "outcome description")
	cmd.Flags().StringVar(&branch, "branch", "", "feature branch name")
	cmd.Flags().StringVar(&pr, "pr", "", "PR number")
	cmd.Flags().StringVar(&baseSHA, "base", "", "delivery base SHA")
	cmd.Flags().StringVar(&tipSHA, "tip", "", "delivery tip SHA")
	cmd.Flags().StringVar(&fieldFlag, "field", "", "comma-separated list of fields to extract (e.g., status)")
	cmd.Flags().BoolVar(&force, "force", false, "skip branch check when transitioning to done")
	cmd.Flags().BoolVar(&skipDeliveryGate, "skip-delivery-gate", false, "skip delivery gate check when transitioning to done")
	return cmd
}

type transitionRequest struct {
	issueID, to, outcome, branch, pr, base, tip string
	force, skipDeliveryGate                     bool
}

type transitionLoaded struct {
	facts    ops.TransitionFacts
	state    *executionState
	workerID string
	logPath  string
	index    materialize.Index
	live     *materialize.Issue
}

func loadTransition(cmd *cobra.Command, req transitionRequest) (transitionLoaded, error) {
	state := mustState(cmd)
	appCtx := state.ctx
	workerID, logPath, err := resolveWorkerAndLogCmd(cmd)
	if err != nil {
		return transitionLoaded{}, err
	}
	store := newSnapshotStore(state.ctx)
	index, _ := store.ReadIndex() //nolint:errcheck
	if index == nil {
		index = make(materialize.Index)
	}
	live, allOps, replayErr := replayIssueOps(appCtx.IssuesDir, req.issueID)
	facts := ops.TransitionFacts{
		IssueID:            req.issueID,
		To:                 req.to,
		Outcome:            req.outcome,
		Branch:             req.branch,
		PR:                 req.pr,
		Base:               req.base,
		Tip:                req.tip,
		Force:              req.force,
		SkipDeliveryGate:   req.skipDeliveryGate,
		IntegrationDefault: appCtx.Config.IntegrationBranchOrDefault(),
		ReplayErr:          replayErr,
		Ops:                allOps,
	}
	if entry, ok := index[req.issueID]; ok {
		facts.IndexStatus = entry.Status
		facts.IndexHit = true
		facts.IndexParent = entry.Parent
	}
	if replayErr == nil && live != nil {
		facts.Live = &ops.TransitionLive{
			Status:            live.Status,
			Outcome:           live.Outcome,
			Branch:            live.Branch,
			PR:                live.PR,
			Base:              live.Base,
			Tip:               live.Tip,
			IntegrationBranch: live.IntegrationBranch,
		}
	}
	if ops.TransitionNeedsWorktree(facts) {
		_, found, worktreeErr := boundWorktreeForDelivery(appCtx.RepoPath, req.issueID)
		facts.WorktreeFound = found
		facts.WorktreeErr = worktreeErr
	}
	if ops.TransitionNeedsBranchGuard(facts) {
		currentBranch, branchErr := adapters.New(appCtx.RepoPath).CurrentBranch()
		if branchErr == nil {
			facts.BranchKnown = true
			facts.CurrentBranch = currentBranch
		}
	}
	if ops.TransitionNeedsUncitedWarning(facts) {
		facts.Uncited = isIssueUncited(req.issueID, appCtx)
	}
	return transitionLoaded{
		facts: facts, state: state, workerID: workerID, logPath: logPath, index: index, live: live,
	}, nil
}

func presentTransitionError(issueID string, err error) error {
	var merged ops.MergedTransitionError
	if errors.As(err, &merged) {
		return armerrors.Map(codeTransition1, merged.Cause(), []string{merged.NextAction(issueID)}, fmt.Errorf("%s", merged.Error()))
	}
	var absent *ops.DeliverySnapshotAbsent
	if errors.As(err, &absent) {
		return &delivery.MissingSnapshotError{IssueID: absent.IssueID}
	}
	return err
}

func applyTransitionPlan(cmd *cobra.Command, loaded transitionLoaded, plan ops.TransitionPlan, fieldFlag string) error {
	appCtx := loaded.state.ctx
	issueID := loaded.facts.IssueID
	result, err := ops.ApplyTransition(
		plan,
		issueID,
		transitionIndex(loaded.index),
		transitionNote(cmd),
		func() error { return requirePublishedOwner(appCtx, issueID, loaded.workerID) },
		func(recheck func() error) error { return publishTransitionTip(loaded, recheck) },
		func(from, to string) error {
			return runTransitionPre(appCtx, issueID, loaded.workerID, from, to)
		},
		func() error { return runLoadedDeliveryGate(cmd, loaded) },
		func(payload ops.Payload) (ops.Payload, error) {
			return recordTransitionSnapshot(appCtx, issueID, loaded.live, payload)
		},
		func() { runTransitionIdempotencyHook(cmd) },
		func(payload ops.Payload, recheck func() error) (bool, error) {
			return appendTransitionOp(loaded, issueID, payload, recheck)
		},
	)
	if err != nil {
		return err
	}
	writeTransitionResult(cmd, issueID, fieldFlag, result)
	return nil
}

func transitionNote(cmd *cobra.Command) func(string) {
	return func(msg string) {
		_, _ = fmt.Fprint(cmd.ErrOrStderr(), msg)
	}
}

func publishTransitionTip(loaded transitionLoaded, recheck func() error) error {
	return publishLocalArmatureTipAfter(loaded.state, runAfterIntegrate(recheck))
}

func runTransitionPre(appCtx *config.Context, issueID, workerID, from, to string) error {
	cfg := appCtx.Config
	return config.RunPreTransition(armIO(), &cfg, adapters.HookInput{
		IssueID:    issueID,
		FromStatus: from,
		ToStatus:   to,
		WorkerID:   workerID,
	})
}

func recordTransitionSnapshot(appCtx *config.Context, issueID string, live *materialize.Issue, payload ops.Payload) (ops.Payload, error) {
	if err := fillDoneSnapshot(appCtx, issueID, live, &payload); err != nil {
		return ops.Payload{}, err
	}
	if err := writeDeliverySnapshot(appCtx.RepoPath, issueID, liveIssueType(live), &payload); err != nil {
		return ops.Payload{}, err
	}
	return payload, nil
}

func runTransitionIdempotencyHook(cmd *cobra.Command) {
	if sess := sessionFrom(cmd); sess != nil && sess.inv.afterIdempotencyCheck != nil {
		sess.inv.afterIdempotencyCheck()
	}
}

func appendTransitionOp(loaded transitionLoaded, issueID string, payload ops.Payload, recheck func() error) (bool, error) {
	return appendHighStakesOpIfAfter(loaded.state, loaded.logPath, ops.Op{
		Type: ops.OpTransition, TargetID: issueID, Timestamp: nowEpoch(),
		WorkerID: loaded.workerID, Payload: payload,
	}, func() (bool, error) {
		return transitionStillWrites(loaded.state.ctx.IssuesDir, issueID, payload)
	}, runAfterIntegrate(recheck))
}

func transitionIndex(index materialize.Index) map[string]ops.TransitionIndexEntry {
	plain := make(map[string]ops.TransitionIndexEntry, len(index))
	for id, entry := range index {
		plain[id] = ops.TransitionIndexEntry{Status: entry.Status, Parent: entry.Parent, Children: entry.Children}
	}
	return plain
}

func transitionStillWrites(issuesDir, issueID string, payload ops.Payload) (bool, error) {
	live, all, replayErr := replayIssueOps(issuesDir, issueID)
	if replayErr != nil || live == nil {
		return true, nil
	}
	if ops.IdenticalTransition(all, issueID, live.Status, live.Outcome, live.Branch, live.PR, payload) {
		return false, nil
	}
	return true, nil
}

func runLoadedDeliveryGate(cmd *cobra.Command, loaded transitionLoaded) error {
	appCtx := loaded.state.ctx
	issueID := loaded.facts.IssueID
	gateIssue, _, err := replayIssueOps(appCtx.IssuesDir, issueID)
	if err != nil {
		return fmt.Errorf("determine current issue state for delivery gate %s: %w. Use --skip-delivery-gate to bypass", issueID, err)
	}
	gateRepoPath, _ := cmd.Flags().GetString("repo")
	if gateRepoPath == "" {
		gateRepoPath = "."
	}
	if resolved, resolveErr := adapters.New(gateRepoPath).Toplevel(); resolveErr == nil {
		gateRepoPath = resolved
	}
	runGate, resolvedGateRepoPath, gateErr := deliveryGateRequiredByMarkerThenTypeClaimedBy(appCtx.RepoPath, gateRepoPath, issueID, gateIssue)
	if gateErr != nil {
		return gateErr
	}
	if runGate {
		return runDeliveryGateCheck(resolvedGateRepoPath, issueID, gateIssue.Type, gateIssue.ClaimedBy, gateIssue.Scope)
	}
	return nil
}

func writeTransitionNoOp(cmd *cobra.Command, issueID, to, fieldFlag, human string) {
	if writeTransitionFields(cmd, issueID, to, fieldFlag) {
		return
	}
	writeCommandResult(cmd, map[string]any{"issue": issueID, "status": to, "noop": true}, "%s", human)
}

func writeTransitionResult(cmd *cobra.Command, issueID, fieldFlag string, result ops.TransitionResult) {
	if result.NoOp {
		writeTransitionNoOp(cmd, issueID, result.To, fieldFlag, result.Human)
		return
	}
	writeTransitionOutcome(cmd, issueID, result.To, fieldFlag, result.Amendment, result.Human)
}

func writeTransitionOutcome(cmd *cobra.Command, issueID, to, fieldFlag string, amendment bool, human string) {
	if writeTransitionFields(cmd, issueID, to, fieldFlag) {
		return
	}
	if amendment {
		writeCommandResult(cmd, map[string]any{"issue": issueID, "status": to, "amendment": true}, "%s", human)
		return
	}
	writeCommandResult(cmd, map[string]string{"issue": issueID, "status": to}, "%s", human)
}

func writeTransitionFields(cmd *cobra.Command, issueID, to, fieldFlag string) bool {
	if fieldFlag == "" {
		return false
	}
	err := output.RenderIssue(cmd.OutOrStdout(), outputIssueFacts(&materialize.Issue{ID: issueID, Status: to}), fieldFlag)
	return err == nil
}

func replayIssueOps(issuesDir, issueID string) (*materialize.Issue, []ops.Op, error) {
	allOps, err := readAllOpsFromDir(filepath.Join(issuesDir, "ops"))
	if err != nil {
		return nil, nil, fmt.Errorf("read ops: %w", err)
	}
	state, _, err := materialize.Run("", allOps, nil, materialize.Options{
		Ports: armIO(), WriteStateFiles: false})
	if err != nil {
		return nil, allOps, fmt.Errorf("replay ops: %w", err)
	}
	issue, ok := state.Issues[issueID]
	if !ok {
		return nil, allOps, fmt.Errorf("issue not found in current ops")
	}
	return issue, allOps, nil
}

func isIssueUncited(issueID string, appCtx *config.Context) bool {
	store := newSnapshotStore(appCtx)
	issue, err := store.ReadIssue(issueID)
	if err != nil || issue == nil {
		return false
	}
	return len(issue.SourceLinks) == 0 && len(issue.CitationAcceptances) == 0
}

func deliveryGateRequiredByMarkerThenTypeClaimedBy(repoRoot, invokingRepoPath, issueID string, gateIssue *materialize.Issue) (bool, string, error) {
	if run, path, handled := deliveryGateFromInvokingMarker(invokingRepoPath); handled {
		return run, path, nil
	}

	claimedPath, found, err := discoverIssueBoundWorktreeIndependentOfCheckout(repoRoot, issueID)
	if err != nil {
		return false, invokingRepoPath, fmt.Errorf("could not determine claimed worktree for %s: %w. Use --skip-delivery-gate to bypass", issueID, err)
	}
	if found {
		return true, claimedPath, nil
	}

	return deliveryGateFromTypeOrClaimedByAbsence(invokingRepoPath, issueID, gateIssue)
}

func deliveryGateFromInvokingMarker(invokingRepoPath string) (run bool, path string, handled bool) {
	invokingBinding, bindingErr := worktreeIssueBinding(invokingRepoPath)
	if bindingErr != nil || invokingBinding == "" {
		return false, "", false
	}
	return true, invokingRepoPath, true
}

func deliveryGateFromTypeOrClaimedByAbsence(invokingRepoPath, issueID string, gateIssue *materialize.Issue) (bool, string, error) {
	if gateIssue.ClaimedBy != "" || gateIssue.Type == "task" || gateIssue.Type == "bug" || gateIssue.Type == "feature" {
		return false, invokingRepoPath, fmt.Errorf(
			"claimed issue %s has no discoverable claimed worktree; restore or re-claim it, or use --skip-delivery-gate to bypass",
			issueID)
	}
	return false, invokingRepoPath, nil
}

func worktreeIssueBinding(worktreePath string) (string, error) {
	gitDir, err := worktree.ResolveGitDir(worktreePath)
	if err != nil {
		return "", err
	}
	return worktree.ReadBinding(gitDir)
}

func discoverIssueBoundWorktreeIndependentOfCheckout(repoPath, issueID string) (string, bool, error) {
	items, err := worktree.List(armIO(), repoPath)
	if err != nil {
		return "", false, fmt.Errorf("list worktrees: %w", err)
	}
	for _, item := range items {
		if item.Binding == issueID {
			return item.Path, true, nil
		}
	}
	return "", false, nil
}

func runDeliveryGateCheck(worktreePath string, issueID string, issueType string, claimedBy string, scope []string) error {
	if worktreePath == "" {
		return fmt.Errorf("no repo path available: cannot run delivery gate check. Use --skip-delivery-gate to bypass")
	}

	if err := deliverygate.VerifyIssueWorktreeBinding(worktreePath, issueID); err != nil {
		return err
	}

	mappedBranch := materialize.DeriveBranchName(issueType, issueID)
	if err := deliverygate.VerifyIssueBranchBinding(armIO(), worktreePath, issueID, issueType, claimedBy, mappedBranch); err != nil {
		return err
	}

	git := adapters.New(worktreePath)
	baseCommit, err := deliverygate.GatedBaseCommit(armIO(), worktreePath, issueID, git)
	if err != nil {
		return fmt.Errorf("%w. Use --skip-delivery-gate to bypass", err)
	}

	result := deliverygate.DeliveryGate(armIO(), worktreePath, issueID, baseCommit, scope)

	failedChecks := []string{}
	if !result.CleanTree.Pass {
		failedChecks = append(failedChecks, "CleanTree: "+result.CleanTree.Remediation)
	}
	if !result.ScopeContainment.Pass {
		failedChecks = append(failedChecks, "ScopeContainment: "+result.ScopeContainment.Remediation)
	}
	if !result.CommitReference.Pass {
		failedChecks = append(failedChecks, "CommitReference: "+result.CommitReference.Remediation)
	}

	if len(failedChecks) > 0 {
		var sb strings.Builder
		sb.WriteString("delivery gate check failed:\n")
		for i, check := range failedChecks {
			fmt.Fprintf(&sb, "  %d. %s\n", i+1, check)
		}
		sb.WriteString("\nUse --skip-delivery-gate to override (audit trail will record the override)")
		return fmt.Errorf("%s", sb.String())
	}

	return nil
}

const codeTransition1 = "TRANSITION-1"

func init() {
	armerrors.Register(codeTransition1)
}

func mapTransitionError(err error) error {
	if mapped, done := mappedCommandFailure(err); done {
		return mapped
	}
	var missing *delivery.MissingSnapshotError
	if errors.As(err, &missing) {
		return armerrors.Map(codeTransition1, missing.Error(), []string{delivery.RecordArgv(missing.IssueID)}, err)
	}
	if delivery.IsRecordError(err) {
		return armerrors.Wrap(codeDelivery1, err.Error(), []string{"arm doctor", "arm show"}, err)
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "issue ID is required"),
		strings.Contains(msg, "required flag"),
		strings.Contains(msg, "accepts at most"),
		strings.Contains(msg, "skip-delivery-gate is only valid"):
		return armerrors.Wrap(armerrors.CodeUSAGE, msg, []string{"arm transition --help"}, err)
	case strings.Contains(msg, "invalid status"):
		return armerrors.Wrap(codeTransition1, msg, []string{"arm transition --to <valid-status>", "arm show"}, err)
	case strings.Contains(msg, "NOT-CLAIM-OWNER"):
		return wrapNotClaimOwner(codeTransition1, err)
	case strings.Contains(msg, "cannot transition to done"),
		strings.Contains(msg, "Use --force"):
		return armerrors.Wrap(codeTransition1, msg, []string{
			"git switch task/<issue-id>",
			"arm transition --to done --force",
		}, err)
	case strings.Contains(msg, "delivery gate"):
		return armerrors.Wrap(codeTransition1, msg, []string{"arm doctor", "arm show"}, err)
	case isLocalArmatureTipPublishError(err):
		return wrapOpsPublishFailure(codeTransition1, err)
	default:
		return armerrors.Wrap(codeTransition1, msg, []string{"arm doctor", "arm show"}, err)
	}
}

func liveIssueType(issue *materialize.Issue) string {
	if issue == nil {
		return ""
	}
	return issue.Type
}

func boundWorktreeForDelivery(repoPath, issueID string) (string, bool, error) {
	invoking := repoPath
	if resolved, err := adapters.New(invoking).Toplevel(); err == nil {
		invoking = resolved
	}
	if binding, err := worktreeIssueBinding(invoking); err == nil && binding == issueID {
		return invoking, true, nil
	}
	return discoverIssueBoundWorktreeIndependentOfCheckout(repoPath, issueID)
}

func fillDoneSnapshot(appCtx *config.Context, issueID string, live *materialize.Issue, payload *ops.Payload) error {
	if payload.Base != "" && payload.Tip != "" {
		return nil
	}
	wt, found, err := boundWorktreeForDelivery(appCtx.RepoPath, issueID)
	if err != nil {
		return err
	}
	if !found {
		return &delivery.MissingSnapshotError{IssueID: issueID}
	}
	git := adapters.New(wt)
	snap, err := delivery.ComputeFromWorktree(armIO(), git, wt, issueID, liveIssueType(live), appCtx.Config.IntegrationBranchOrDefault())
	if err != nil {
		return err
	}
	if payload.Branch == "" {
		payload.Branch = snap.Branch
	}
	payload.Base = snap.Base
	payload.Tip = snap.Tip
	payload.IntegrationBranch = snap.IntegrationBranch
	return nil
}

func writeDeliverySnapshot(repoPath, issueID, issueType string, payload *ops.Payload) error {
	wt, found, err := boundWorktreeForDelivery(repoPath, issueID)
	if err != nil {
		return err
	}
	gitPath := repoPath
	worktreePath := ""
	if found {
		gitPath = wt
		worktreePath = wt
	}
	git := adapters.New(gitPath)
	snap, err := delivery.Record(armIO(), git, delivery.Request{
		IssueID:           issueID,
		IssueType:         issueType,
		Base:              payload.Base,
		Tip:               payload.Tip,
		Branch:            payload.Branch,
		IntegrationBranch: payload.IntegrationBranch,
		WorktreePath:      worktreePath,
	})
	if err != nil {
		return err
	}
	payload.Branch = snap.Branch
	payload.Base = snap.Base
	payload.Tip = snap.Tip
	payload.IntegrationBranch = snap.IntegrationBranch
	return nil
}
