package claim

import (
	"fmt"
	"path/filepath"
	"strings"
)

// ParseSourceTriple accepts an empty source or path, branch, and tip together.
func ParseSourceTriple(args []string) (path, branch, tip string, err error) {
	if len(args) == 0 {
		return "", "", "", nil
	}
	if len(args) != 3 {
		return "", "", "", fmt.Errorf("validated claim source requires path, branch, and tip")
	}
	if args[0] == "" || args[1] == "" || args[2] == "" {
		return "", "", "", fmt.Errorf("validated claim source is incomplete")
	}
	return args[0], args[1], args[2], nil
}

// RejectSourceWorktree refuses a claim source that is no longer a worktree of this repository.
func RejectSourceWorktree(isWorktree bool, path string) error {
	if !isWorktree {
		return fmt.Errorf("validated claim source %s is no longer an existing worktree of this repository", path)
	}
	return nil
}

// RejectSourceBranch refuses a claim source whose branch moved after validation.
func RejectSourceBranch(want, got string) error {
	if got != want {
		return fmt.Errorf("claim source branch changed from %s to %s", want, got)
	}
	return nil
}

// RejectSourceTip refuses a claim source whose tip moved for a reason other than
// an .armature/-only advance of the coordinator worktree.
func RejectSourceTip(want, got string, armatureOnly bool) error {
	if got != want && !armatureOnly {
		return fmt.Errorf("claim source tip changed from %s to %s", want, got)
	}
	return nil
}

// DiffTouchesOnlyArmature reports whether a same-worktree diff is empty or
// confined to .armature/. A different worktree never counts as an internal advance.
func DiffTouchesOnlyArmature(sameWorktree bool, paths []string) bool {
	if !sameWorktree {
		return false
	}
	for _, path := range paths {
		if path != "" && !strings.HasPrefix(filepath.ToSlash(path), ".armature/") {
			return false
		}
	}
	return true
}

// DetachRef is the commit new worktrees detach at. An unresolved or empty HEAD
// stays the symbolic HEAD.
func DetachRef(headResolved bool, sha string) string {
	if headResolved && sha != "" {
		return sha
	}
	return "HEAD"
}

// RejectForeignBranchCheckout refuses a branch another issue already has checked out.
// bindings, branches, and paths are parallel and the same length.
func RejectForeignBranchCheckout(issueID, branchName string, bindings, branches, paths []string) error {
	want := "refs/heads/" + branchName
	for i := range bindings {
		if bindings[i] != issueID && branches[i] == want {
			return fmt.Errorf("branch %s is already checked out at %s; bind that worktree to %s before claiming",
				branchName, paths[i], issueID)
		}
	}
	return nil
}

const (
	// PartialLeaveSuperseded leaves the worktree when this claim no longer owns the token.
	PartialLeaveSuperseded = "leave-superseded"
	// PartialRestoreAdopted moves an adopted worktree back to its previous path.
	PartialRestoreAdopted = "restore-adopted"
	// PartialKeepExisting leaves a worktree that was already at the destination.
	PartialKeepExisting = "keep-existing"
	// PartialRemove deletes a worktree this claim created.
	PartialRemove = "remove"
)

// PlanPartialCleanup chooses how to undo a partial worktree provision.
func PlanPartialCleanup(stillOwns bool, adoptedFrom string, alreadyAtDest bool) string {
	if !stillOwns {
		return PartialLeaveSuperseded
	}
	if adoptedFrom != "" {
		return PartialRestoreAdopted
	}
	if alreadyAtDest {
		return PartialKeepExisting
	}
	return PartialRemove
}

const (
	// AdoptDestOccupied means the destination exists, so the adopt move is skipped.
	AdoptDestOccupied = "dest-occupied"
	// AdoptMove creates the parent and moves the bound worktree onto the destination.
	AdoptMove = "move"
	// AdoptStatFailed means the destination could not be stated.
	AdoptStatFailed = "stat-failed"
)

// PlanAdoptPlacement classifies os.Stat on the adopt destination.
// statOK is a nil error. notExist is os.IsNotExist.
func PlanAdoptPlacement(statOK, notExist bool) string {
	if statOK {
		return AdoptDestOccupied
	}
	if !notExist {
		return AdoptStatFailed
	}
	return AdoptMove
}

const (
	// MetadataClaimedBranch records only the claimed branch name (adoption).
	MetadataClaimedBranch = "claimed-branch"
	// MetadataClaimedIfTrusted records the claimed branch when provenance already exists.
	MetadataClaimedIfTrusted = "claimed-if-trusted"
	// MetadataFullPoint records parent branch, base commit, and claimed branch.
	MetadataFullPoint = "full-point"
)

// BranchMetadataMode selects branch-point writes from how the worktree was placed.
func BranchMetadataMode(adopted, alreadyAtDest bool) string {
	switch {
	case adopted:
		return MetadataClaimedBranch
	case alreadyAtDest:
		return MetadataClaimedIfTrusted
	default:
		return MetadataFullPoint
	}
}

// NeedsFreshCheckout reports that the worktree was created detached and still needs its branch.
func NeedsFreshCheckout(adopted, alreadyAtDest bool) bool {
	return !adopted && !alreadyAtDest
}

// ExclusionStillNeeded reports that some registered worktree still uses this exclusion.
// canonical exclusions match anything under the managed root; others match one path.
func ExclusionStillNeeded(canonical, pathMatch, underRoot bool) bool {
	if canonical {
		return underRoot
	}
	return pathMatch
}

// WantsExclusionMarker reports that claim should persist a non-empty exclusion pattern.
func WantsExclusionMarker(pattern string) bool {
	return pattern != ""
}

// PlanRecordedExclusion decides whether to write an exclusion marker after a successful read.
// present means a marker file exists. A different recorded pattern is an error.
func PlanRecordedExclusion(pattern, recorded string, present bool) (write bool, err error) {
	if present && recorded == pattern {
		return false, nil
	}
	if present {
		return false, fmt.Errorf("claim exclusion marker already records a different pattern")
	}
	return true, nil
}
