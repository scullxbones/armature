package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/scullxbones/armature/internal/adapters"
	claimPkg "github.com/scullxbones/armature/internal/claim"
	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/worker"
	"github.com/scullxbones/armature/internal/worktree"
)

type claimSource struct {
	path   string
	branch string
	tip    string
}

type claimHead struct {
	sha       string
	err       error
	parent    string
	parentErr error
}

type claimPlacement struct {
	adopted     bool
	adoptedFrom string
	already     bool
}

func createWorktreeAndBranchWithExclusion(
	repoPath, worktreePath, issueID, workerID string,
	issue materialize.Issue,
	stillOwns func() bool,
	exclusionPattern string,
	environ []string,
	sourceArgs ...string,
) error {
	branchName := materialize.DeriveBranchName(issue.Type, issueID)
	if err := claimPkg.RequireBranchMapping(issue.Type, branchName); err != nil {
		return err
	}
	source, err := validatedClaimSource(repoPath, environ, sourceArgs)
	if err != nil {
		return err
	}
	head := coordinatorHead(repoPath, environ, source)
	inventory, err := worktree.ListEnv(armIO(), repoPath, environ)
	if err != nil {
		return fmt.Errorf("inspect existing worktrees: %w", err)
	}
	bindings, branches, paths := checkoutColumns(inventory)
	if err := claimPkg.RejectForeignBranchCheckout(issueID, branchName, bindings, branches, paths); err != nil {
		return err
	}
	plan, err := provisionPlanFor(repoPath, worktreePath, issueID, branchName, inventory)
	if err != nil {
		return err
	}
	return bindClaimWorktree(repoPath, worktreePath, issueID, workerID, branchName, exclusionPattern, environ, head, inventory, plan, stillOwns)
}

func validatedClaimSource(repoPath string, environ, sourceArgs []string) (claimSource, error) {
	path, branch, tip, err := claimPkg.ParseSourceTriple(sourceArgs)
	if err != nil {
		return claimSource{}, err
	}
	if path == "" {
		return claimSource{}, nil
	}
	if err := claimPkg.RejectSourceWorktree(isWorktreeOf(repoPath, path, environ), path); err != nil {
		return claimSource{}, err
	}
	currentBranch, err := adapters.New(path).WithEnviron(environ).CurrentBranch()
	if err != nil {
		return claimSource{}, fmt.Errorf("revalidate claim source branch: %w", err)
	}
	if err := claimPkg.RejectSourceBranch(branch, currentBranch); err != nil {
		return claimSource{}, err
	}
	currentTip, err := adapters.New(path).WithEnviron(environ).ResolveRevision("HEAD")
	if err != nil {
		return claimSource{}, fmt.Errorf("revalidate claim source tip: %w", err)
	}
	armatureOnly := false
	if currentTip != tip {
		var advErr error
		armatureOnly, advErr = sourceAdvancedOnlyByArmature(repoPath, path, tip, currentTip)
		if advErr != nil {
			return claimSource{}, fmt.Errorf("revalidate claim source tip: %w", advErr)
		}
	}
	if err := claimPkg.RejectSourceTip(tip, currentTip, armatureOnly); err != nil {
		return claimSource{}, err
	}
	return claimSource{path: path, branch: branch, tip: tip}, nil
}

func coordinatorHead(repoPath string, environ []string, source claimSource) claimHead {
	if source.path != "" {
		return claimHead{sha: source.tip, parent: source.branch}
	}
	gitClient := adapters.New(repoPath).WithEnviron(environ)
	sha, headErr := gitClient.ResolveRevision("HEAD")
	parent, parentErr := gitClient.CurrentBranch()
	return claimHead{sha: sha, err: headErr, parent: parent, parentErr: parentErr}
}

func checkoutColumns(inventory []worktree.Meta) (bindings, branches, paths []string) {
	bindings = make([]string, 0, len(inventory))
	branches = make([]string, 0, len(inventory))
	paths = make([]string, 0, len(inventory))
	for _, item := range inventory {
		bindings = append(bindings, item.Binding)
		branches = append(branches, item.Branch)
		paths = append(paths, item.Path)
	}
	return bindings, branches, paths
}

func provisionPlanFor(repoPath, worktreePath, issueID, branchName string, inventory []worktree.Meta) (worktree.ProvisionPlan, error) {
	in, err := provisionInputFromInventory(repoPath, worktreePath, issueID, branchName, inventory)
	if err != nil {
		return worktree.ProvisionPlan{}, err
	}
	plan, err := worktree.PlanProvision(in)
	if err != nil {
		return worktree.ProvisionPlan{}, err
	}
	if plan.Action == worktree.ProvisionRefuse {
		return worktree.ProvisionPlan{}, errors.New(plan.RefuseReason)
	}
	return plan, nil
}

func bindClaimWorktree(
	repoPath, worktreePath, issueID, workerID, branchName, exclusionPattern string,
	environ []string,
	head claimHead,
	inventory []worktree.Meta,
	plan worktree.ProvisionPlan,
	stillOwns func() bool,
) error {
	gitClient := adapters.New(repoPath).WithEnviron(environ)
	placed, err := placeClaimWorktree(gitClient, repoPath, worktreePath, plan, inventory, claimPkg.DetachRef(head.err == nil, head.sha), environ)
	if err != nil {
		return err
	}
	cleanup := func(cause error, label string) error {
		return cleanupPartialClaimWorktree(gitClient, worktreePath, placed, stillOwns, cause, label)
	}
	if claimPkg.NeedsFreshCheckout(placed.adopted, placed.already) {
		if err := checkoutBranchInWorktree(worktreePath, branchName, environ); err != nil {
			return cleanup(err, "checkout branch in worktree")
		}
	}
	if err := worktree.ApplyMitigations(repoPath, worktreePath); err != nil {
		fmt.Fprintf(os.Stderr, "warning: apply worktree mitigations: %v\n", err)
	}
	if err := updateIssueIDFile(worktreePath, issueID); err != nil {
		return cleanup(err, "write issue ID file")
	}
	if err := persistPlacedBranchMetadata(gitClient, worktreePath, branchName, environ, head, placed); err != nil {
		return cleanup(err, branchMetadataLabel(placed))
	}
	if err := writeClaimExclusionMarker(worktreePath, exclusionPattern); err != nil {
		return cleanup(err, "persist claim exclusion metadata")
	}
	if err := worker.SeedWorktreeIdentity(armIO(), worktreePath, workerID); err != nil {
		return cleanup(err, "seed worktree worker identity")
	}
	return nil
}

func branchMetadataLabel(placed claimPlacement) string {
	if claimPkg.BranchMetadataMode(placed.adopted, placed.already) == claimPkg.MetadataFullPoint {
		return "persist branch-point metadata"
	}
	return "persist claimed branch metadata"
}

func placeClaimWorktree(
	gitClient *adapters.Client,
	repoPath, worktreePath string,
	plan worktree.ProvisionPlan,
	inventory []worktree.Meta,
	detachRef string,
	environ []string,
) (claimPlacement, error) {
	placed := claimPlacement{already: plan.Action == worktree.ProvisionAlreadyAtDest}
	if plan.Action == worktree.ProvisionAdopt {
		var err error
		placed, err = adoptClaimWorktree(gitClient, worktreePath, adoptSourcePath(inventory, plan.AdoptFrom))
		if err != nil {
			return claimPlacement{}, err
		}
		placed.already = false
	}
	if claimPkg.NeedsFreshCheckout(placed.adopted, placed.already) {
		if err := addWorktreeDetached(repoPath, worktreePath, detachRef, environ); err != nil {
			return claimPlacement{}, fmt.Errorf("add worktree: %w", err)
		}
	}
	return placed, nil
}

func adoptClaimWorktree(gitClient *adapters.Client, worktreePath, adoptFrom string) (claimPlacement, error) {
	_, statErr := os.Stat(worktreePath)
	switch claimPkg.PlanAdoptPlacement(statErr == nil, os.IsNotExist(statErr)) {
	case claimPkg.AdoptStatFailed:
		return claimPlacement{}, fmt.Errorf("check canonical worktree path: %w", statErr)
	case claimPkg.AdoptMove:
		if err := os.MkdirAll(filepath.Dir(worktreePath), 0o750); err != nil {
			return claimPlacement{}, fmt.Errorf("create canonical worktree root: %w", err)
		}
		if err := gitClient.MoveWorktree(adoptFrom, worktreePath); err != nil {
			return claimPlacement{}, fmt.Errorf("adopt bound worktree: %w", err)
		}
		return claimPlacement{adopted: true, adoptedFrom: adoptFrom}, nil
	default:
		return claimPlacement{}, nil
	}
}

func cleanupPartialClaimWorktree(
	gitClient *adapters.Client,
	worktreePath string,
	placed claimPlacement,
	stillOwns func() bool,
	cause error,
	label string,
) error {
	switch claimPkg.PlanPartialCleanup(stillOwns(), placed.adoptedFrom, placed.already) {
	case claimPkg.PartialLeaveSuperseded:
		fmt.Fprintf(os.Stderr, "worktree at %s superseded by a newer claim; leaving in place\n", worktreePath)
	case claimPkg.PartialRestoreAdopted:
		if moveErr := gitClient.MoveWorktree(worktreePath, placed.adoptedFrom); moveErr != nil {
			fmt.Fprintf(os.Stderr, "warning: failed to restore adopted worktree at %s: %v\n", placed.adoptedFrom, moveErr)
		}
	case claimPkg.PartialKeepExisting:
	case claimPkg.PartialRemove:
		if rmErr := gitClient.RemovePartiallyProvisionedWorktree(worktreePath); rmErr != nil {
			fmt.Fprintf(os.Stderr, "warning: failed to clean up partial worktree at %s: %v\n", worktreePath, rmErr)
		}
	}
	return fmt.Errorf("%s: %w", label, cause)
}

func persistPlacedBranchMetadata(
	gitClient *adapters.Client,
	worktreePath, branchName string,
	environ []string,
	head claimHead,
	placed claimPlacement,
) error {
	switch claimPkg.BranchMetadataMode(placed.adopted, placed.already) {
	case claimPkg.MetadataClaimedBranch:
		return writeClaimedBranchFileIfAbsent(worktreePath, branchName)
	case claimPkg.MetadataClaimedIfTrusted:
		worktreeGitClient := adapters.New(worktreePath).WithEnviron(environ)
		if !hasTrustedBranchPointMetadata(worktreeGitClient, worktreePath, branchName) {
			return nil
		}
		return writeClaimedBranchFileIfAbsent(worktreePath, branchName)
	default:
		return persistBranchPointMetadata(gitClient, worktreePath, branchName, head.sha, head.err, head.parent, head.parentErr)
	}
}
