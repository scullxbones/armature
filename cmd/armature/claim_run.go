package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	claimPkg "github.com/scullxbones/armature/internal/claim"
	"github.com/scullxbones/armature/internal/config"
	"github.com/scullxbones/armature/internal/deliverygate"
	armerrors "github.com/scullxbones/armature/internal/errors"
	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/promotion"
	"github.com/scullxbones/armature/internal/snapshot"
	"github.com/scullxbones/armature/internal/worker"
	"github.com/scullxbones/armature/internal/worktree"
)

type screenedClaim struct {
	ttl          int
	issueID      string
	worktreeFlag string
	canonical    bool
}

type claimPaths struct {
	worktreePath string
	custom       bool
	fromPath     string
	fromBranch   string
	fromTip      string
}

type loadedClaim struct {
	claimPaths
	issue          *materialize.Issue
	expectedBranch string
	worktreeExists bool
	provision      worktree.ProvisionPlan
	workerID       string
	logPath        string
	snap           *snapshot.Snapshot
	allOps         []ops.Op
	store          *snapshot.Store
	index          materialize.Index
}

func runLockedClaim(cmd *cobra.Command, ctx *config.Context, screen screenedClaim, worktreePath, from string, force bool) error {
	paths, err := resolveLockedClaimPaths(cmd, ctx, screen, worktreePath, from)
	if err != nil {
		return err
	}
	loaded, err := loadLockedClaim(cmd, ctx, screen, paths)
	if err != nil {
		return err
	}
	return commitLockedClaim(cmd, ctx, screen, force, loaded)
}

func claimWorktreePath(repoPath string, screen screenedClaim) (string, error) {
	if screen.canonical {
		return canonicalWorktreePath(repoPath, screen.issueID)
	}
	abs, err := filepath.Abs(screen.worktreeFlag)
	if err != nil {
		return "", fmt.Errorf("resolve worktree path: %w", err)
	}
	return abs, nil
}

func resolveLockedClaimPaths(cmd *cobra.Command, ctx *config.Context, screen screenedClaim, worktreePath, from string) (claimPaths, error) {
	paths := claimPaths{worktreePath: worktreePath, custom: !screen.canonical}
	if err := rejectEarlyCustomDestination(ctx.RepoPath, paths.worktreePath, screen.issueID, paths.custom); err != nil {
		return claimPaths{}, err
	}
	fromPath, fromBranch, fromTip, err := resolveFromWorktree(cmd, ctx.RepoPath, from)
	if err != nil {
		return claimPaths{}, err
	}
	paths.fromPath, paths.fromBranch, paths.fromTip = fromPath, fromBranch, fromTip
	return paths, nil
}

func rejectEarlyCustomDestination(repoPath, dest, issueID string, custom bool) error {
	if !custom {
		return nil
	}
	return refuseCustomWorktreeDestination(repoPath, dest, issueID, "")
}

func resolveFromWorktree(cmd *cobra.Command, repoPath, from string) (string, string, string, error) {
	if from == "" {
		return "", "", "", nil
	}
	path, err := filepath.Abs(from)
	if err != nil {
		return "", "", "", fmt.Errorf("resolve --from worktree path: %w", err)
	}
	if !isWorktreeOf(repoPath, path, environFrom(cmd)) {
		return "", "", "", claimPkg.RejectUnregisteredFrom(path)
	}
	branch, err := gitAt(cmd, path).CurrentBranch()
	if err != nil {
		return "", "", "", fmt.Errorf("resolve --from worktree branch: %w", err)
	}
	if err := claimPkg.RejectDetachedFrom(path, branch); err != nil {
		return "", "", "", err
	}
	tip, err := gitAt(cmd, path).ResolveRevision("HEAD")
	if err != nil {
		return "", "", "", fmt.Errorf("resolve --from worktree tip: %w", err)
	}
	return path, branch, tip, nil
}

func loadLockedClaim(cmd *cobra.Command, ctx *config.Context, screen screenedClaim, paths claimPaths) (*loadedClaim, error) {
	allOps, snap, store, issue, err := loadClaimIssue(ctx, screen.issueID)
	if err != nil {
		return nil, err
	}
	if !ops.ClaimMove(issue.Status) {
		return nil, fmt.Errorf("cannot claim %s: status is %q; run arm reopen first", screen.issueID, issue.Status)
	}
	if err := claimPkg.RejectInferred(screen.issueID, issue.Provenance.Confidence); err != nil {
		return nil, err
	}
	if err := refuseMergedAncestor(cmd, ctx, store, screen.issueID); err != nil {
		return nil, err
	}
	expectedBranch := materialize.DeriveBranchName(issue.Type, screen.issueID)
	if err := claimPkg.RequireBranchMapping(issue.Type, expectedBranch); err != nil {
		return nil, err
	}
	if err := alignFromBranch(ctx.RepoPath, expectedBranch, paths, environFrom(cmd)); err != nil {
		return nil, err
	}
	if err := rejectCustomPathOccupied(paths); err != nil {
		return nil, err
	}
	exists, err := existingWorktreeGate(ctx.RepoPath, paths.worktreePath, screen.issueID, expectedBranch, environFrom(cmd))
	if err != nil {
		return nil, err
	}
	provision, err := evaluateProvisionPlan(ctx.RepoPath, paths.worktreePath, screen.issueID, expectedBranch)
	if err != nil {
		return nil, err
	}
	if provision.Action == worktree.ProvisionRefuse {
		return nil, errors.New(provision.RefuseReason)
	}
	workerID, logPath, err := resolveWorkerAndLogCmd(cmd)
	if err != nil {
		return nil, err
	}
	return &loadedClaim{
		claimPaths:     paths,
		issue:          issue,
		expectedBranch: expectedBranch,
		worktreeExists: exists,
		provision:      provision,
		workerID:       workerID,
		logPath:        logPath,
		snap:           snap,
		allOps:         allOps,
		store:          store,
		index:          store.Index(),
	}, nil
}

func loadClaimIssue(ctx *config.Context, issueID string) ([]ops.Op, *snapshot.Snapshot, *snapshot.Store, *materialize.Issue, error) {
	allOps, err := readAllOpsFromDir(filepath.Join(ctx.IssuesDir, "ops"))
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("read ops: %w", err)
	}
	store := newSnapshotStore(ctx)
	snap, err := store.Load(context.Background())
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("load store: %w", err)
	}
	issue := store.Issue(issueID)
	if issue == nil {
		return nil, nil, nil, nil, claimPkg.RequireIssue(issueID, false)
	}
	return allOps, snap, store, issue, nil
}

func refuseMergedAncestor(cmd *cobra.Command, ctx *config.Context, store *snapshot.Store, issueID string) error {
	graph, graphErr := promotionGraphFromStore(store, store.Index())
	if graphErr != nil {
		return fmt.Errorf("promotion graph: %w", graphErr)
	}
	if promotion.ClaimRefusal(issueID, graph, promotion.PlanOpts{}) == nil {
		return nil
	}
	viewer, _, viewerErr := resolveWorkerAndLogCmd(cmd)
	if viewerErr != nil {
		viewer = ""
	}
	acts := promotion.ClaimRefusal(issueID, graph, planOptsForRemediation(ctx, viewer))
	return armerrors.Map(codeClaim1,
		fmt.Sprintf("cannot claim %s: under a merged ancestor (tree consistency)", issueID),
		acts, nil)
}

func alignFromBranch(repoPath, expectedBranch string, paths claimPaths, environ []string) error {
	if paths.fromPath == "" {
		return nil
	}
	existingTip, tipExists, tipErr := branchTipIfExists(repoPath, expectedBranch, environ)
	if tipErr != nil {
		return tipErr
	}
	if err := claimPkg.RejectFromTipMismatch(expectedBranch, existingTip, paths.fromTip, tipExists); err != nil {
		return err
	}
	existingParent, parentExists, configErr := branchConfigIfExists(repoPath, deliverygate.ParentBranchConfigKey(expectedBranch), environ)
	if configErr != nil {
		return configErr
	}
	return claimPkg.RejectFromParentMismatch(expectedBranch, existingParent, paths.fromBranch, parentExists)
}

func rejectCustomPathOccupied(paths claimPaths) error {
	if !paths.custom {
		return nil
	}
	_, statErr := os.Lstat(paths.worktreePath)
	if statErr != nil && !os.IsNotExist(statErr) {
		return fmt.Errorf("check new worktree path: %w", statErr)
	}
	return claimPkg.RejectOccupiedDestination(true, statErr == nil, paths.worktreePath)
}

func existingWorktreeGate(repoPath, worktreePath, issueID, expectedBranch string, environ []string) (bool, error) {
	exists, err := worktreePathExists(worktreePath)
	if err != nil {
		return false, fmt.Errorf("check worktree path: %w", err)
	}
	if !exists {
		return false, nil
	}
	if err := claimPkg.RejectUnregisteredWorktree(true, isWorktreeOf(repoPath, worktreePath, environ), worktreePath); err != nil {
		return false, err
	}
	if err := checkExistingWorktreeBinding(worktreePath, issueID, expectedBranch); err != nil {
		return false, err
	}
	return true, nil
}

func commitLockedClaim(cmd *cobra.Command, ctx *config.Context, screen screenedClaim, force bool, loaded *loadedClaim) error {
	if err := applyClaimPlan(cmd, loaded, screen.issueID, force); err != nil {
		return err
	}
	claimExclusions, err := excludeManagedWorktrees(ctx.RepoPath)
	if err != nil {
		return err
	}
	claimToken, err := appendClaimOp(cmd, ctx, loaded, screen, claimExclusions)
	if err != nil {
		return err
	}
	won, err := confirmPublishedClaim(cmd, ctx, loaded, screen.issueID, claimToken, claimExclusions)
	if err != nil || !won {
		return err
	}
	if err := provisionWinningClaim(cmd, ctx, loaded, screen.issueID, claimToken, claimExclusions); err != nil {
		return err
	}
	advanceOpenParent(ctx, loaded)
	writeCommandResult(cmd, map[string]any{"issue": screen.issueID, "claimed_by": loaded.workerID, "ttl": screen.ttl},
		"Claimed %s\n", screen.issueID)
	return nil
}

func applyClaimPlan(cmd *cobra.Command, loaded *loadedClaim, issueID string, force bool) error {
	plan, err := claimPkg.PlanClaim(planInputFromSnapshot(issueID, loaded.issue.Scope, loaded.workerID, force, loaded.snap, loaded.allOps))
	if err != nil {
		return err
	}
	for _, reason := range plan.BlockReasons {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Error: %s\n", reason)
	}
	for _, warning := range plan.Warnings {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "Warning: %s\n", warning)
	}
	if len(plan.BlockReasons) > 0 {
		return fmt.Errorf("cannot claim %s: %s — use --force to override", issueID, strings.Join(plan.BlockReasons, "; "))
	}
	if err := persistClaimPlanNotes(mustState(cmd), loaded.logPath, loaded.workerID, plan.Notes); err != nil {
		return fmt.Errorf("persist claim overlap notes: %w", err)
	}
	return nil
}

func excludeManagedWorktrees(repoPath string) ([]claimExclusion, error) {
	canonicalAdded, err := updateGitExcludeTrackedLocked(repoPath, claimPkg.ManagedWorktreeExcludePattern, "")
	if err != nil {
		return nil, fmt.Errorf("exclude managed worktree directory: %w", err)
	}
	if !canonicalAdded {
		return nil, nil
	}
	return []claimExclusion{{
		pattern: claimPkg.ManagedWorktreeExcludePattern, destination: worktree.CanonicalRoot(repoPath), canonical: true,
	}}, nil
}

func appendClaimOp(cmd *cobra.Command, ctx *config.Context, loaded *loadedClaim, screen screenedClaim, claimExclusions []claimExclusion) (string, error) {
	claimToken, err := newClaimToken()
	if err != nil {
		return "", cleanupClaimSideEffect(ctx.RepoPath, claimExclusions, fmt.Errorf("generate claim token: %w", err))
	}
	op, err := claimPkg.NewClaimOp(screen.issueID, loaded.workerID, nowEpoch(), screen.ttl, loaded.worktreePath, claimToken)
	if err != nil {
		return "", cleanupClaimSideEffect(ctx.RepoPath, claimExclusions, err)
	}
	if err := appendHighStakesOp(mustState(cmd), loaded.logPath, op, skipAfterIntegrate()); err != nil {
		return "", cleanupClaimSideEffect(ctx.RepoPath, claimExclusions, err)
	}
	return claimToken, nil
}

func cleanupClaimSideEffect(repoPath string, claimExclusions []claimExclusion, cause error) error {
	if cleanupErr := cleanupClaimExclusionsLocked(repoPath, claimExclusions); cleanupErr != nil {
		return fmt.Errorf("%w; exclusion rollback failed: %v", cause, cleanupErr)
	}
	return cause
}

func confirmPublishedClaim(
	cmd *cobra.Command,
	ctx *config.Context,
	loaded *loadedClaim,
	issueID, claimToken string,
	claimExclusions []claimExclusion,
) (bool, error) {
	if _, err := loaded.store.Load(context.Background()); err != nil {
		return false, fmt.Errorf("refresh store after claim: %w", err)
	}
	issueAfter := loaded.store.Issue(issueID)
	if issueAfter == nil {
		return false, fmt.Errorf("issue %s not found after claim", issueID)
	}
	won, winErr := publishedClaimWon(ctx, issueID, loaded.workerID, claimToken)
	if winErr != nil {
		return false, fmt.Errorf("verify published claim owner: %w", winErr)
	}
	if won {
		return true, nil
	}
	reportLostClaim(cmd, issueID, loaded.workerID, issueAfter.ClaimedBy)
	if cleanupErr := cleanupClaimExclusionsLocked(ctx.RepoPath, claimExclusions); cleanupErr != nil {
		return false, fmt.Errorf("claim lost: exclusion rollback failed: %w", cleanupErr)
	}
	return false, nil
}

func reportLostClaim(cmd *cobra.Command, issueID, workerID, claimedBy string) {
	human, reason, same := claimPkg.ReportRaceLoss(issueID, workerID, claimedBy)
	format, _ := cmd.Root().PersistentFlags().GetString("format")
	if isStructuredFormat(format) {
		result := map[string]any{
			"issue":                     issueID,
			"claimed":                   false,
			"claimed_by":                claimedBy,
			"reason":                    reason,
			"superseded_by_same_worker": same,
		}
		_, _ = fmt.Fprintln(cmd.OutOrStdout(), string(marshalOrNil(result)))
		return
	}
	_, _ = fmt.Fprint(cmd.OutOrStdout(), human)
}

func provisionWinningClaim(cmd *cobra.Command, ctx *config.Context, loaded *loadedClaim, issueID, claimToken string, claimExclusions []claimExclusion) error {
	stillOwns := func() bool {
		ok, winErr := publishedClaimWon(ctx, issueID, loaded.workerID, claimToken)
		return winErr == nil && ok
	}
	if !claimPkg.RebindExisting(loaded.worktreeExists, string(loaded.provision.Action)) {
		return createWinningWorktree(cmd, ctx, loaded, issueID, claimToken, claimExclusions, stillOwns)
	}
	return rebindWinningWorktree(cmd, loaded, issueID, claimToken, claimExclusions)
}

func createWinningWorktree(
	cmd *cobra.Command,
	ctx *config.Context,
	loaded *loadedClaim,
	issueID, claimToken string,
	claimExclusions []claimExclusion,
	stillOwns func() bool,
) error {
	var sourceArgs []string
	if loaded.fromPath != "" {
		sourceArgs = []string{loaded.fromPath, loaded.fromBranch, loaded.fromTip}
	}
	err := createWorktreeAndBranchWithExclusion(
		ctx.RepoPath, loaded.worktreePath, issueID, loaded.workerID, *loaded.issue,
		stillOwns, "", environFrom(cmd), sourceArgs...,
	)
	if err != nil {
		return compensateClaimIfHeldByToken(
			cmd, loaded.store, loaded.logPath, issueID, loaded.workerID, "create worktree",
			err, priorFromIssue(loaded.issue), claimToken, true, claimExclusions,
		)
	}
	return nil
}

func rebindWinningWorktree(cmd *cobra.Command, loaded *loadedClaim, issueID, claimToken string, claimExclusions []claimExclusion) error {
	if err := updateIssueIDFile(loaded.worktreePath, issueID); err != nil {
		return compensateClaimIfHeldByToken(
			cmd, loaded.store, loaded.logPath, issueID, loaded.workerID, "update task ID file",
			err, priorFromIssue(loaded.issue), claimToken, true, claimExclusions,
		)
	}
	worktreeGitClient := gitAt(cmd, loaded.worktreePath)
	if hasTrustedBranchPointMetadata(worktreeGitClient, loaded.worktreePath, loaded.expectedBranch) {
		if err := writeClaimedBranchFileIfAbsent(loaded.worktreePath, loaded.expectedBranch); err != nil {
			return compensateClaimIfHeldByToken(
				cmd, loaded.store, loaded.logPath, issueID, loaded.workerID, "persist claimed branch metadata",
				err, priorFromIssue(loaded.issue), claimToken, true, claimExclusions,
			)
		}
	}
	if err := worker.SeedWorktreeIdentity(armIO(), loaded.worktreePath, loaded.workerID); err != nil {
		return compensateClaimIfHeldByToken(
			cmd, loaded.store, loaded.logPath, issueID, loaded.workerID, "seed worktree worker identity",
			err, priorFromIssue(loaded.issue), claimToken, true, claimExclusions,
		)
	}
	return nil
}

func priorFromIssue(issue *materialize.Issue) priorClaimState {
	return priorClaimState{
		status:                 issue.Status,
		claimedBy:              issue.ClaimedBy,
		claimedAt:              issue.ClaimedAt,
		lastHeartbeat:          issue.LastHeartbeat,
		claimTTL:               issue.ClaimTTL,
		claimingWorkerActivity: issue.LastClaimingWorkerActivity,
		worktreePath:           issue.WorktreePath,
		claimToken:             issue.ClaimToken,
	}
}

func advanceOpenParent(ctx *config.Context, loaded *loadedClaim) {
	entry, known := loaded.index[loaded.issue.Parent]
	parentID, ok := claimPkg.ParentAdvanceTarget(loaded.issue.Parent, entry.Status, known)
	if !ok {
		return
	}
	advanceOp := ops.Op{
		Type:      ops.OpTransition,
		TargetID:  parentID,
		Timestamp: nowEpoch(),
		WorkerID:  loaded.workerID,
		Payload:   ops.Payload{To: ops.StatusInProgress},
	}
	_ = appendOp(ctx, loaded.logPath, advanceOp) //nolint:errcheck
}
