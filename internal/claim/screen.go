package claim

import (
	"fmt"
	"strings"

	"github.com/scullxbones/armature/internal/ops"
)

// ManagedWorktreeExcludePattern is the git exclude entry claim adds so a
// canonical .worktrees/ directory stays out of broad staging.
const ManagedWorktreeExcludePattern = ".worktrees/"

// ScreenInvocation decides TTL defaulting, spaced --worktree recovery, extra
// arguments, a required issue id, a required worktree, and that --from names
// an explicit destination. It performs no I/O.
//
// The returned worktree is the flag value after spaced-argument recovery.
// canonical is true when that value is still defaultSentinel.
func ScreenInvocation(
	ttl int,
	ttlFlagSet bool,
	configDefaultTTL int,
	worktreeFlag, defaultSentinel, issueFlag, from string,
	args []string,
) (outTTL int, issueID, worktree string, canonical bool, err error) {
	outTTL = ttl
	if !ttlFlagSet && configDefaultTTL > 0 {
		outTTL = configDefaultTTL
	}
	if err = ValidateTTLMinutes(outTTL); err != nil {
		return 0, "", "", false, err
	}

	worktree, issue, args := recoverSpacedWorktree(worktreeFlag, issueFlag, args, defaultSentinel)
	if worktree != defaultSentinel && issue != "" && len(args) > 0 {
		return 0, "", "", false, fmt.Errorf("accepts at most 1 arg(s), received %d", len(args)+1)
	}
	issue, err = resolveIssueArgument(issue, args)
	if err != nil {
		return 0, "", "", false, err
	}
	if worktree == "" {
		return 0, "", "", false, fmt.Errorf("--worktree is required")
	}
	if from != "" && worktree == defaultSentinel {
		return 0, "", "", false, fmt.Errorf("--from requires an explicit --worktree <new-path> destination")
	}
	return outTTL, issue, worktree, worktree == defaultSentinel, nil
}

func recoverSpacedWorktree(worktree, issue string, args []string, sentinel string) (string, string, []string) {
	if worktree != sentinel {
		return worktree, issue, args
	}
	switch {
	case issue != "" && len(args) == 1:
		return args[0], issue, nil
	case issue == "" && len(args) == 2:
		return args[1], args[0], nil
	default:
		return worktree, issue, args
	}
}

func resolveIssueArgument(flag string, args []string) (string, error) {
	if flag == "" && len(args) > 0 {
		flag = args[0]
	}
	if flag == "" {
		return "", fmt.Errorf("issue ID is required (via --issue flag or positional argument)")
	}
	return flag, nil
}

// RequireIssue rejects a claim whose target is absent from the materialized store.
func RequireIssue(issueID string, found bool) error {
	if !found {
		return fmt.Errorf("issue %s not found", issueID)
	}
	return nil
}

// RejectInferred refuses a node a human has not confirmed.
func RejectInferred(issueID, confidence string) error {
	if confidence == "inferred" {
		return fmt.Errorf("cannot claim %s: node has confidence=inferred — wait for a human to confirm it", issueID)
	}
	return nil
}

// RequireBranchMapping refuses issue types that do not receive a worktree branch.
func RequireBranchMapping(issueType, branchName string) error {
	if branchName == "" {
		return fmt.Errorf("cannot create worktree for issue type %q: no branch mapping", issueType)
	}
	return nil
}

// RejectFromTipMismatch refuses --from when the issue branch already points elsewhere.
func RejectFromTipMismatch(expectedBranch, existingTip, fromTip string, exists bool) error {
	if exists && existingTip != fromTip {
		return fmt.Errorf(
			"existing branch %s tip %s does not match --from tip %s; use a new issue branch or align it manually",
			expectedBranch, existingTip, fromTip)
	}
	return nil
}

// RejectFromParentMismatch refuses --from when the issue branch records another parent.
func RejectFromParentMismatch(expectedBranch, existingParent, fromBranch string, exists bool) error {
	if exists && existingParent != fromBranch {
		return fmt.Errorf(
			"existing branch %s parent %s does not match --from branch %s",
			expectedBranch, existingParent, fromBranch)
	}
	return nil
}

// RejectDetachedFrom refuses a --from worktree that is not attached to a branch.
func RejectDetachedFrom(path, branch string) error {
	if branch == "" || branch == "HEAD" {
		return fmt.Errorf("--from worktree %s must be on a branch", path)
	}
	return nil
}

// RejectUnregisteredFrom refuses a --from path that is not a worktree of this repository.
func RejectUnregisteredFrom(path string) error {
	return fmt.Errorf("--from path %s is not an existing worktree of this repository", path)
}

// RejectOccupiedDestination excludes a custom --worktree path that already exists.
func RejectOccupiedDestination(custom, present bool, path string) error {
	if custom && present {
		return fmt.Errorf("new worktree path %s must not exist", path)
	}
	return nil
}

// RejectUnregisteredWorktree refuses a path that looks like a worktree of another clone.
func RejectUnregisteredWorktree(exists, registered bool, path string) error {
	if exists && !registered {
		return fmt.Errorf("worktree at %s is not registered to this repository; it may belong to a different clone", path)
	}
	return nil
}

// DecideExistingBinding accepts or refuses an existing worktree for this issue.
// An unresolved git dir, or an unreadable HEAD after a matching binding, is not a conflict.
func DecideExistingBinding(worktreePath, issueID, expectedBranch, binding, head string, gitDirOK, headOK bool) error {
	if !gitDirOK {
		return nil
	}
	if binding != "" && binding != issueID {
		return fmt.Errorf("worktree at %s is already bound to %s: use a different --worktree path",
			worktreePath, binding)
	}
	if !headOK {
		return nil
	}
	if !strings.HasPrefix(head, "ref: refs/heads/") {
		if binding == issueID {
			return nil
		}
		return fmt.Errorf("worktree at %s has a detached HEAD with no existing binding for %s: checkout the expected branch %q or use a different --worktree path",
			worktreePath, issueID, expectedBranch)
	}
	expectedRef := "ref: refs/heads/" + expectedBranch
	if head != expectedRef {
		actual := strings.TrimPrefix(head, "ref: refs/heads/")
		return fmt.Errorf("worktree at %s is on branch %q but expected %q for issue %s: use a different --worktree path",
			worktreePath, actual, expectedBranch, issueID)
	}
	return nil
}

// ReportRaceLoss chooses the lost-race explanation for the worker who did not keep the token.
// human includes its trailing newline. reason is the structured-result code.
func ReportRaceLoss(issueID, workerID, claimedBy string) (human, reason string, sameWorker bool) {
	sameWorker = claimedBy == workerID
	human = fmt.Sprintf("Claim lost for %s (claimed by %s)\n", issueID, claimedBy)
	if sameWorker {
		human = fmt.Sprintf("Claim lost for %s (superseded by a different claim from this same worker ID, %s)\n",
			issueID, claimedBy)
	}
	return human, "lost_claim_race", sameWorker
}

// ParentAdvanceTarget is the open parent issue a successful claim advances, if any.
func ParentAdvanceTarget(parentID, status string, known bool) (string, bool) {
	if parentID == "" || !known || status != ops.StatusOpen {
		return "", false
	}
	return parentID, true
}

// RebindExisting reports that the destination worktree is already present and
// should be bound in place. Adopt moves a different worktree and is not a rebind.
// provisionAction uses the worktree plan values already_at_dest, fresh, adopt, and refuse.
func RebindExisting(worktreeExists bool, provisionAction string) bool {
	return worktreeExists && (provisionAction == "already_at_dest" || provisionAction == "fresh")
}

// ClassifyFailure maps a claim failure message to its code and next actions.
// publish is set when the failure is an ops-branch publish error the command wraps itself,
// and only when no earlier rule matches.
func ClassifyFailure(msg string, opsPublish bool) (code string, next []string, publish bool) {
	switch {
	case strings.Contains(msg, "issue ID is required"),
		strings.Contains(msg, "issue ID") && strings.Contains(msg, "must not"),
		strings.Contains(msg, "--worktree is required"),
		strings.Contains(msg, "--from requires an explicit --worktree"),
		strings.Contains(msg, "accepts at most"),
		strings.Contains(msg, "must be > 0 minutes"),
		strings.Contains(msg, "must not overflow claim TTL seconds"):
		return "USAGE", []string{"arm claim --help"}, false
	case strings.Contains(msg, "issue") && strings.Contains(msg, "not found") &&
		!strings.Contains(msg, "after claim"):
		return "CLAIM-1", []string{"arm ready", "arm list"}, false
	case strings.Contains(msg, "use --force"):
		return "CLAIM-1", []string{"arm claim --force --worktree"}, false
	case strings.Contains(msg, "is not an existing worktree of this repository"),
		strings.Contains(msg, "--from worktree") && strings.Contains(msg, "must be on a branch"):
		return "CLAIM-1", []string{
			"arm claim --worktree <new-path> --from <existing-branch-attached-worktree>",
		}, false
	case strings.Contains(msg, "confidence=inferred"):
		return "CLAIM-1", []string{"arm confirm <node-id>"}, false
	case opsPublish:
		return "", nil, true
	default:
		return "CLAIM-1", []string{"arm doctor", "arm show"}, false
	}
}
