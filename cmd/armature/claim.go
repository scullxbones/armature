package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/scullxbones/armature/internal/adapters"
	claimPkg "github.com/scullxbones/armature/internal/claim"
	"github.com/scullxbones/armature/internal/config"
	"github.com/scullxbones/armature/internal/deliverygate"
	armerrors "github.com/scullxbones/armature/internal/errors"
	"github.com/scullxbones/armature/internal/issueid"
	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/oporder"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/snapshot"
	"github.com/scullxbones/armature/internal/worktree"
)

const codeClaim1 = "CLAIM-1"

func init() {
	armerrors.Register(codeClaim1)
}

func mapClaimError(err error) error {
	if mapped, done := mappedCommandFailure(err); done {
		return mapped
	}
	msg := err.Error()
	switch claimPkg.ClassifyFailure(msg, isLocalArmatureTipPublishError(err)) {
	case claimPkg.ClassUsage:
		return armerrors.Wrap(armerrors.CodeUSAGE, msg, []string{"arm claim --help"}, err)
	case claimPkg.ClassNotFound:
		return armerrors.Wrap(codeClaim1, msg, []string{"arm ready", "arm list"}, err)
	case claimPkg.ClassForce:
		return armerrors.Wrap(codeClaim1, msg, []string{"arm claim --force --worktree"}, err)
	case claimPkg.ClassWorktree:
		return armerrors.Wrap(codeClaim1, msg, []string{
			"arm claim --worktree <new-path> --from <existing-branch-attached-worktree>",
		}, err)
	case claimPkg.ClassInferred:
		return armerrors.Wrap(codeClaim1, msg, []string{"arm confirm <node-id>"}, err)
	case claimPkg.ClassPublish:
		return wrapOpsPublishFailure(codeClaim1, err)
	default:
		return armerrors.Wrap(codeClaim1, msg, []string{"arm doctor", "arm show"}, err)
	}
}

const defaultWorktreeFlagValue = ".armature-default-worktree"

func worktreePathExists(path string) (bool, error) {
	gitFile := filepath.Join(path, ".git")
	_, err := os.Stat(gitFile)
	if err == nil {
		return true, nil
	}
	if os.IsNotExist(err) {
		return false, nil
	}
	return false, err
}

func isWorktreeOf(repoPath, worktreePath string, environ []string) bool {
	worktrees, err := worktree.ListEnv(armIO(), repoPath, environ)
	if err != nil {
		return false
	}
	target := worktree.NormalizePath(worktreePath)
	for _, item := range worktrees {
		if worktree.NormalizePath(item.Path) == target {
			return true
		}
	}
	return false
}

func checkExistingWorktreeBinding(worktreePath, issueID, expectedBranch string) error {
	actualGitDir, err := worktree.ResolveGitDir(worktreePath)
	if err != nil {
		return claimPkg.DecideExistingBinding(worktreePath, issueID, expectedBranch, "", "", false, false)
	}

	existingIssueID, err := worktree.ReadBinding(actualGitDir)
	if err != nil {
		return fmt.Errorf("read existing binding %s: %w", filepath.Join(actualGitDir, "armature-issue-id"), err)
	}

	head, headOK := "", false
	headBytes, headErr := os.ReadFile(filepath.Join(actualGitDir, "HEAD")) //nolint:gosec
	if headErr == nil {
		head = strings.TrimSpace(string(headBytes))
		headOK = true
	}
	return claimPkg.DecideExistingBinding(worktreePath, issueID, expectedBranch, existingIssueID, head, true, headOK)
}

func canonicalWorktreePath(repoPath, issueID string) (string, error) {
	if err := issueid.Validate(issueID); err != nil {
		return "", err
	}
	root := worktree.CanonicalRoot(repoPath)
	path := worktree.CanonicalPath(repoPath, issueID)
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("issue ID %q escapes canonical worktree root %s", issueID, root)
	}
	return path, nil
}

func refuseCustomWorktreeDestination(repoPath, destination, issueID, expectedBranch string) error {
	in, err := worktree.PrepareProvisionInput(armIO(), repoPath, destination, issueID, expectedBranch, nil, false)
	if err != nil {
		return err
	}
	plan, err := worktree.PlanProvision(in)
	if err != nil {
		return err
	}
	if plan.Action == worktree.ProvisionRefuse {
		return errors.New(plan.RefuseReason)
	}
	return nil
}

func evaluateProvisionPlan(repoPath, dest, issueID, expectedBranch string) (worktree.ProvisionPlan, error) {
	inventory, err := worktree.List(armIO(), repoPath)
	if err != nil {
		return worktree.ProvisionPlan{}, fmt.Errorf("inspect existing worktrees: %w", err)
	}
	in, err := provisionInputFromInventory(repoPath, dest, issueID, expectedBranch, inventory)
	if err != nil {
		return worktree.ProvisionPlan{}, err
	}
	return worktree.PlanProvision(in)
}

func provisionInputFromInventory(repoPath, dest, issueID, expectedBranch string, inventory []worktree.Meta) (worktree.ProvisionInput, error) {
	return worktree.PrepareProvisionInput(armIO(), repoPath, dest, issueID, expectedBranch, inventory, adoptProvenanceOK(inventory, dest, issueID, expectedBranch))
}

func adoptProvenanceOK(inventory []worktree.Meta, dest, issueID, expectedBranch string) bool {
	normalizedDest := worktree.NormalizePathAllowingMissing(dest)
	var adoptCandidate string
	bound := 0
	for _, item := range inventory {
		path := worktree.NormalizePath(item.Path)
		if item.Binding == issueID {
			bound++
			if path != normalizedDest {
				adoptCandidate = item.Path
			}
		}
	}
	if bound == 1 && adoptCandidate != "" {
		return hasTrustedBranchPointMetadata(adapters.New(adoptCandidate), adoptCandidate, expectedBranch)
	}
	return false
}

func adoptSourcePath(inventory []worktree.Meta, adoptFrom string) string {
	for _, item := range inventory {
		if worktree.NormalizePath(item.Path) == adoptFrom {
			return item.Path
		}
	}
	return adoptFrom
}

func sourceAdvancedOnlyByArmature(repoPath, sourcePath, oldTip, newTip string) (bool, error) {
	same := worktree.NormalizePath(repoPath) == worktree.NormalizePath(sourcePath)
	if !same {
		return claimPkg.DiffTouchesOnlyArmature(false, nil), nil
	}
	cmd := gitCommand(nil, "-C", sourcePath, "diff", "--name-only", oldTip, newTip)
	out, err := cmd.Output()
	if err != nil {
		return false, fmt.Errorf("inspect coordinator source advance: %w", err)
	}
	var paths []string
	for path := range strings.SplitSeq(string(out), "\n") {
		paths = append(paths, path)
	}
	return claimPkg.DiffTouchesOnlyArmature(true, paths), nil
}

func addWorktreeDetached(repoPath, worktreePath, baseRef string, environ []string) error {
	addArgs := []string{"worktree", "add", "--detach", worktreePath, baseRef}
	prunable, err := worktree.HasPrunableRegistration(armIO(), repoPath, worktreePath)
	if err != nil {
		return fmt.Errorf("check prunable worktree registration: %w", err)
	}
	if prunable {
		addArgs = []string{"worktree", "add", "--force", "--detach", worktreePath, baseRef}
	}
	cmd := gitCommand(environ, append([]string{"-C", repoPath}, addArgs...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git worktree add --detach: %w\n%s", err, out)
	}
	return nil
}

func checkoutBranchInWorktree(worktreePath, branchName string, environ []string) error {
	verify := gitCommand(environ, "-C", worktreePath, "rev-parse", "--verify", "refs/heads/"+branchName+"^{commit}")
	branchExists := verify.Run() == nil

	args := []string{"-C", worktreePath, "checkout"}
	if branchExists {
		args = append(args, branchName)
	} else {
		args = append(args, "-b", branchName)
	}
	cmd := gitCommand(environ, args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git checkout %s: %w\n%s", branchName, err, out)
	}
	return nil
}

func branchTipIfExists(repoPath, branchName string, environ []string) (string, bool, error) {
	cmd := gitCommand(environ, "-C", repoPath, "rev-parse", "--verify", "refs/heads/"+branchName+"^{commit}")
	out, err := cmd.Output()
	if err == nil {
		return strings.TrimSpace(string(out)), true, nil
	}
	if _, ok := err.(*exec.ExitError); ok {
		return "", false, nil
	}
	return "", false, fmt.Errorf("resolve branch %s: %w", branchName, err)
}

func branchConfigIfExists(repoPath, key string, environ []string) (string, bool, error) {
	cmd := gitCommand(environ, "-C", repoPath, "config", "--local", "--get", key)
	out, err := cmd.Output()
	if err == nil {
		return strings.TrimSpace(string(out)), true, nil
	}
	if exitErr, ok := err.(*exec.ExitError); ok && exitErr.ExitCode() == 1 {
		return "", false, nil
	}
	return "", false, fmt.Errorf("read config %s: %w", key, err)
}

type priorClaimState struct {
	status                 string
	claimedBy              string
	claimedAt              int64
	lastHeartbeat          int64
	claimTTL               int
	claimingWorkerActivity int64
	worktreePath           string
	claimToken             string
}

type claimExclusion struct {
	pattern     string
	destination string
	canonical   bool
}

const claimExclusionMarkerName = "armature-claim-exclusion"

func writeClaimExclusionMarker(worktreePath, pattern string) error {
	if !claimPkg.WantsExclusionMarker(pattern) {
		return nil
	}
	gitDir, err := worktree.ResolveGitDir(worktreePath)
	if err != nil {
		return fmt.Errorf("resolve worktree git dir: %w", err)
	}
	markerPath := filepath.Join(gitDir, claimExclusionMarkerName)
	data, readErr := os.ReadFile(markerPath) //nolint:gosec
	if readErr != nil && !os.IsNotExist(readErr) {
		return fmt.Errorf("read claim exclusion marker: %w", readErr)
	}
	recorded := ""
	if readErr == nil {
		recorded = strings.TrimSuffix(string(data), "\n")
	}
	write, err := claimPkg.PlanRecordedExclusion(pattern, recorded, readErr == nil)
	if err != nil {
		return err
	}
	if !write {
		return nil
	}
	if err := os.WriteFile(markerPath, []byte(pattern+"\n"), 0o600); err != nil {
		return fmt.Errorf("write claim exclusion marker: %w", err)
	}
	return nil
}

func readClaimExclusionMarker(worktreePath string) (string, bool, error) {
	gitDir, err := worktree.ResolveGitDir(worktreePath)
	if err != nil {
		return "", false, fmt.Errorf("resolve worktree git dir: %w", err)
	}
	data, err := os.ReadFile(filepath.Join(gitDir, claimExclusionMarkerName)) //nolint:gosec
	if os.IsNotExist(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("read claim exclusion marker: %w", err)
	}
	pattern := strings.TrimSuffix(string(data), "\n")
	if pattern == "" {
		return "", false, fmt.Errorf("claim exclusion marker is empty")
	}
	return pattern, true, nil
}

func cleanupClaimExclusions(repoPath string, exclusions []claimExclusion) error {
	if len(exclusions) == 0 {
		return nil
	}
	flock, err := acquireBlockingGitExcludeFlock(repoPath)
	if err != nil {
		return err
	}
	defer flock.Release()
	return cleanupClaimExclusionsLocked(repoPath, exclusions)
}

func cleanupClaimExclusionsLocked(repoPath string, exclusions []claimExclusion) error {
	if len(exclusions) == 0 {
		return nil
	}
	worktrees, err := worktree.List(armIO(), repoPath)
	if err != nil {
		return fmt.Errorf("inspect worktrees before exclusion rollback: %w", err)
	}

	for _, exclusion := range exclusions {
		protected := false
		for _, item := range worktrees {
			path := worktree.NormalizePathAllowingMissing(item.Path)
			want := worktree.NormalizePathAllowingMissing(exclusion.destination)
			protected = claimPkg.ExclusionStillNeeded(exclusion.canonical, path == want, worktree.IsUnderRoot(path, want))
			if protected {
				break
			}
		}
		if protected {
			continue
		}
		if _, err := updateGitExcludeTrackedLocked(repoPath, "", exclusion.pattern); err != nil {
			return fmt.Errorf("remove claim exclusion %q: %w", exclusion.pattern, err)
		}
	}
	return nil
}

func newClaimToken() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func reloadStoreHeldByExactWorkerAndClaimToken(store *snapshot.Store, issueID, workerID, claimToken string) (bool, error) {
	if _, err := store.Load(context.Background()); err != nil {
		return false, err
	}
	issue := store.Issue(issueID)
	return issue.HeldByExactWorkerAndClaimToken(workerID, claimToken), nil
}

func publishedClaimWon(ctx *config.Context, issueID, workerID, claimToken string) (bool, error) {
	if ctx == nil || ctx.WorktreePath == "" {
		return false, fmt.Errorf("published Owner: ops worktree path is required")
	}
	if worktreeGit(ctx) == nil {
		return false, fmt.Errorf("published Owner: ops git client unavailable")
	}
	located, err := oporder.LocateOps(armIO().Git, oporder.LocateInput{OpsWorktree: ctx.WorktreePath})
	if err != nil {
		return false, fmt.Errorf("published Owner: locate ops: %w", err)
	}
	lease := oporder.OwnerOf(oporder.Published(located), issueID)
	return lease.Holder == workerID && lease.Token == claimToken, nil
}

func priorLeaseFacts(prior priorClaimState) claimPkg.LeaseFacts {
	return claimPkg.LeaseFacts{
		Status:                 prior.status,
		ClaimedBy:              prior.claimedBy,
		ClaimedAt:              prior.claimedAt,
		LastHeartbeat:          prior.lastHeartbeat,
		ClaimTTL:               prior.claimTTL,
		ClaimingWorkerActivity: prior.claimingWorkerActivity,
		WorktreePath:           prior.worktreePath,
		ClaimToken:             prior.claimToken,
	}
}

func compensateClaimIfHeldByToken(
	cmd *cobra.Command, store *snapshot.Store, logPath, issueID, workerID, opLabel string,
	cause error, prior priorClaimState, ifClaimToken string, exclusionLockHeld bool, exclusionSets ...[]claimExclusion,
) error {
	var exclusions []claimExclusion
	if len(exclusionSets) > 0 {
		exclusions = exclusionSets[0]
	}
	finish := func(base error) error {
		if len(exclusions) == 0 {
			return base
		}
		cleanup := cleanupClaimExclusions
		if exclusionLockHeld {
			cleanup = cleanupClaimExclusionsLocked
		}
		if cleanupErr := cleanup(mustState(cmd).ctx.RepoPath, exclusions); cleanupErr != nil {
			return fmt.Errorf("%w; exclusion rollback failed: %v", base, cleanupErr)
		}
		return base
	}

	owns, err := reloadStoreHeldByExactWorkerAndClaimToken(store, issueID, workerID, ifClaimToken)
	if err != nil {
		return finish(fmt.Errorf("%s: %w (claim superseded; no rollback appended: reload store failed: %v)", opLabel, cause, err))
	}
	if !owns {
		return finish(fmt.Errorf("%s: %w (claim superseded; no rollback appended)", opLabel, cause))
	}

	now := nowEpoch()
	payload, planErr := claimPkg.PlanCompensation(claimPkg.CompensationInput{
		Prior:        priorLeaseFacts(prior),
		WorkerID:     workerID,
		Now:          now,
		IfClaimToken: ifClaimToken,
	})
	if planErr != nil {
		return finish(fmt.Errorf("%s: %w; also failed to plan claim compensation: %v (manual cleanup may be needed)", opLabel, cause, planErr))
	}
	rollbackOp := ops.Op{
		Type:      ops.OpTransition,
		TargetID:  issueID,
		Timestamp: now,
		WorkerID:  workerID,
		Payload:   payload,
	}
	if rbErr := appendHighStakesOp(mustState(cmd), logPath, rollbackOp, skipAfterIntegrate()); rbErr != nil {
		return finish(fmt.Errorf("%s: %w; also failed to push claim release: %v (manual cleanup may be needed)", opLabel, cause, rbErr))
	}
	return finish(fmt.Errorf("%s: %w (claim released; retry arm claim)", opLabel, cause))
}

func hasTrustedBranchPointMetadata(gitClient *adapters.Client, worktreePath, branchName string) bool {
	if _, err := deliverygate.RecordedBaseCommit(armIO(), worktreePath); err == nil {
		return true
	}
	parentBranch, err := gitClient.ReadGitConfig(deliverygate.ParentBranchConfigKey(branchName))
	return err == nil && parentBranch != "" && parentBranch != "HEAD"
}

func persistBranchPointMetadata(
	gitClient *adapters.Client,
	worktreePath, branchName string,
	headSHA string, headErr error,
	parentBranch string, parentErr error,
) error {
	if parentErr == nil && parentBranch != "" && parentBranch != "HEAD" {
		if err := writeParentBranchConfigIfAbsent(gitClient, branchName, parentBranch); err != nil {
			return fmt.Errorf("write parent branch config: %w", err)
		}
	}

	if headErr == nil {
		if err := writeGitDirFileIfAbsent(worktreePath, deliverygate.BaseCommitFileName, headSHA); err != nil {
			return fmt.Errorf("write base commit file: %w", err)
		}
	}

	if err := writeClaimedBranchFileIfAbsent(worktreePath, branchName); err != nil {
		return fmt.Errorf("write claimed branch file: %w", err)
	}

	return nil
}

func writeParentBranchConfigIfAbsent(gitClient *adapters.Client, branchName, parentBranch string) error {
	key := deliverygate.ParentBranchConfigKey(branchName)
	if existing, err := gitClient.ReadGitConfig(key); err == nil && existing != "" {
		return nil
	}
	return gitClient.SetGitConfig(key, parentBranch)
}

func writeGitDirFileIfAbsent(worktreePath, filename, content string) error {
	actualGitDir, err := worktree.ResolveGitDir(worktreePath)
	if err != nil {
		return fmt.Errorf("resolve worktree git dir: %w", err)
	}
	path := filepath.Join(actualGitDir, filename)
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		return fmt.Errorf("write %s: %w", filename, err)
	}
	return nil
}

func writeClaimedBranchFileIfAbsent(worktreePath, branchName string) error {
	if branchName == "" {
		return nil
	}
	return writeGitDirFileIfAbsent(worktreePath, deliverygate.ClaimedBranchFileName, branchName)
}

func updateIssueIDFile(worktreePath, issueID string) error {
	actualGitDir, err := worktree.ResolveGitDir(worktreePath)
	if err != nil {
		return fmt.Errorf("resolve worktree git dir: %w", err)
	}

	issueIDFile := filepath.Join(actualGitDir, "armature-issue-id")
	if err := os.WriteFile(issueIDFile, []byte(issueID), 0o600); err != nil {
		return fmt.Errorf("write issue ID file: %w", err)
	}
	return nil
}

func planInputFromSnapshot(targetID string, targetScope []string, workerID string, force bool, snap *snapshot.Snapshot, prior []ops.Op) claimPkg.PlanInput {
	issues := map[string]claimPkg.IssueFacts{}
	if snap != nil && snap.State != nil {
		issues = make(map[string]claimPkg.IssueFacts, len(snap.State.Issues))
		for id, iss := range snap.State.Issues {
			if iss == nil {
				continue
			}
			issues[id] = claimPkg.IssueFacts{
				Type:      iss.Type,
				Status:    iss.Status,
				ClaimedBy: iss.ClaimedBy,
				Title:     iss.Title,
				Scope:     iss.Scope,
			}
		}
	}
	var graph claimPkg.HierarchyGraph
	if snap != nil && snap.State != nil {
		graph = materialize.GraphFromState(snap.State)
	}
	return claimPkg.PlanInput{
		TargetID:    targetID,
		TargetScope: targetScope,
		WorkerID:    workerID,
		Force:       force,
		Issues:      issues,
		Graph:       graph,
		PriorOps:    prior,
	}
}

func persistClaimPlanNotes(state *executionState, logPath, workerID string, notes []claimPkg.NoteIntent) error {
	if len(notes) == 0 {
		return nil
	}
	proposed := make([]ops.Op, 0, len(notes))
	for _, note := range notes {
		proposed = append(proposed, ops.Op{
			Type:      ops.OpNote,
			TargetID:  note.IssueID,
			Timestamp: nowEpoch(),
			WorkerID:  workerID,
			Payload:   ops.Payload{Msg: note.Message},
		})
	}
	return appendLowStakesOps(state, logPath, proposed)
}

func newClaimCmd() *cobra.Command {
	var issueID string
	var ttl int
	var force bool
	var worktreePath string
	var fromWorktreePath string

	cmd := &cobra.Command{
		Use:   "claim [issue-id]",
		Short: "Claim a ready task",
		Long: `Claim an issue to assign it to the current worker.

Claiming an issue marks it as assigned to your worker ID and sets a TTL (time-to-live).
If the TTL expires without progress, the claim becomes stale and may be reassigned.
This command also detects and warns about scope overlaps with concurrently claimed issues.
When you claim a task, its parent story (if open) is automatically advanced to in-progress.
The --worktree flag is required. Without a value it provisions the canonical
.worktrees/<issue-id> path. With --worktree <new-path> --from <parent-worktree-path>,
it creates a new task worktree from the parent worktree's current branch and tip.`,
		Example: `  # Claim an issue by ID with a worktree
  $ arm claim E6-S4-T2 --worktree

  # Claim with a custom TTL of 120 minutes
  $ arm claim --issue E6-S4-T2 --ttl 120 --worktree

  # Claim despite scope overlap warning
  $ arm claim E6-S4-T2 --force --worktree

  # Claim using flag style
  $ arm claim --issue another-task-id --worktree`,
		Args: func(cmd *cobra.Command, args []string) error {
			return mapClaimError(cobra.MaximumNArgs(2)(cmd, args))
		},
		RunE: func(cmd *cobra.Command, args []string) (err error) {
			defer func() { err = mapClaimError(err) }()
			ctx := currentCtx(cmd)
			outTTL, screenedIssue, screenedWorktree, canonical, err := claimPkg.ScreenInvocation(
				ttl, cmd.Flags().Changed("ttl"), int(ctx.Config.DefaultTTL),
				worktreePath, defaultWorktreeFlagValue, issueID, fromWorktreePath, args,
			)
			screen := screenedClaim{ttl: outTTL, issueID: screenedIssue, worktreeFlag: screenedWorktree, canonical: canonical}
			if err != nil {
				return err
			}
			resolvedWorktree, err := claimWorktreePath(ctx.RepoPath, screen)
			if err != nil {
				return err
			}
			cloneFlock, err := tryAcquirePessimisticCloneClaimFlock(ctx.RepoPath, screen.issueID)
			if err != nil {
				return err
			}
			defer cloneFlock.Release()
			excludeFlock, err := acquireBlockingGitExcludeFlock(ctx.RepoPath)
			if err != nil {
				return err
			}
			defer excludeFlock.Release()
			return runLockedClaim(cmd, ctx, screen, resolvedWorktree, fromWorktreePath, force)
		},
	}

	cmd.Flags().StringVar(&issueID, "issue", "", "issue ID to claim")
	cmd.Flags().IntVar(&ttl, "ttl", 60, "claim TTL in minutes")
	cmd.Flags().BoolVar(&force, "force", false, "override scope overlap warning and proceed with claim")
	cmd.Flags().StringVar(&worktreePath, "worktree", "", "provision a worktree (required); omit its value for .worktrees/<issue-id>")
	cmd.Flags().Lookup("worktree").NoOptDefVal = defaultWorktreeFlagValue
	cmd.Flags().StringVar(&fromWorktreePath, "from", "", "create the new worktree from this parent worktree's current tip")
	return cmd
}
