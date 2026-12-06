package harness_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestClaimRequiresWorktree_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	applyVerified(t, h, []map[string]any{taskIssue("THIN-CLAIM-WT", "claim-wt.go")})

	res := armHuman(h, h.WorkDir, "claim", "THIN-CLAIM-WT")
	requireFail(t, res)
	requireText(t, res, "--worktree is required")
	_, err := os.Stat(filepath.Join(h.WorkDir, ".worktrees", "THIN-CLAIM-WT"))
	require.True(t, os.IsNotExist(err))
}

func TestClaimRejectsUnknownIssueAndBadTTL_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)

	missing := armHuman(h, h.WorkDir, "claim", "THIN-MISSING", "--worktree")
	requireFail(t, missing)
	requireText(t, missing, "issue THIN-MISSING not found")

	applyVerified(t, h, []map[string]any{taskIssue("THIN-TTL", "ttl.go")})
	ttl := armHuman(h, h.WorkDir, "claim", "THIN-TTL", "--worktree", "--ttl", "0")
	requireFail(t, ttl)
	requireText(t, ttl, "ttl 0 is out of range")
}

func TestClaimRejectsExtraArgsAndFromWithoutDestination_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	applyVerified(t, h, []map[string]any{taskIssue("THIN-ARGS", "args.go")})
	dest := filepath.Join(h.TempDir, "explicit-wt")

	extra := armHuman(h, h.WorkDir, "claim", "--issue", "THIN-ARGS", "--worktree="+dest, "extra-one")
	requireFail(t, extra)
	requireText(t, extra, "accepts at most 1 arg(s)")

	from := armHuman(h, h.WorkDir, "claim", "THIN-ARGS", "--worktree", "--from", h.WorkDir)
	requireFail(t, from)
	requireText(t, from, "--from requires an explicit --worktree")
}

func TestClaimRejectsExistingDestinationAndForeignFrom_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	applyVerified(t, h, []map[string]any{taskIssue("THIN-DEST", "dest.go")})
	dest := filepath.Join(h.TempDir, "already")
	require.NoError(t, os.MkdirAll(dest, 0o750))
	exists := armHuman(h, h.WorkDir, "claim", "THIN-DEST", "--worktree", dest)
	requireFail(t, exists)
	requireText(t, exists, "must not exist")

	foreign := filepath.Join(h.TempDir, "not-a-worktree")
	require.NoError(t, os.MkdirAll(foreign, 0o750))
	fresh := filepath.Join(h.TempDir, "fresh-wt")
	badFrom := armHuman(h, h.WorkDir, "claim", "THIN-DEST", "--worktree", fresh, "--from", foreign)
	requireFail(t, badFrom)
	requireText(t, badFrom, "is not an existing worktree of this repository")
}

func TestClaimRejectsEpicWithoutBranchMapping_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	epic := taskIssue("THIN-EPIC", "epic.go")
	epic["type"] = "epic"
	epic["title"] = "epic"
	applyVerified(t, h, []map[string]any{epic})

	res := armHuman(h, h.WorkDir, "claim", "THIN-EPIC", "--worktree")
	requireFail(t, res)
	requireText(t, res, `no branch mapping`)
	_, err := os.Stat(filepath.Join(h.WorkDir, ".worktrees", "THIN-EPIC"))
	require.True(t, os.IsNotExist(err))
}

func TestClaimCreatesTaskBranchAndWorktree_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	applyVerified(t, h, []map[string]any{taskIssue("THIN-BRANCH", "branch.go")})
	wt := claimWorktree(t, h, "THIN-BRANCH")

	require.Equal(t, "task/THIN-BRANCH", gitBranch(t, wt))
	require.Equal(t, "claimed", showField(t, h, h.WorkDir, "THIN-BRANCH", "status"))
	require.Contains(t, gitOK(t, h.WorkDir, "worktree", "list"), wt)
	binding := strings.TrimSpace(gitOK(t, wt, "rev-parse", "--git-path", "armature-issue-id"))
	if !filepath.IsAbs(binding) {
		binding = filepath.Join(wt, binding)
	}
	body, err := os.ReadFile(binding)
	require.NoError(t, err)
	require.Contains(t, string(body), "THIN-BRANCH")
}

func TestClaimForceOverridesForeignScopeOverlap_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	first := taskIssue("THIN-OV-A", "shared.go")
	second := taskIssue("THIN-OV-B", "shared.go")
	second["blocked_by"] = []string{"THIN-OV-A"}
	applyVerified(t, h, []map[string]any{first, second})
	requireOK(t, armHuman(h, h.WorkDir, "push-ops"))

	workerB := filepath.Join(h.TempDir, "worker-b")
	require.NoError(t, h.Clone("worker-b", workerB))
	requireOK(t, armHuman(h, workerB, "bootstrap"))
	requireOK(t, armHuman(h, workerB, "worker-init"))

	wt := claimWorktree(t, h, "THIN-OV-A")
	require.Equal(t, "task/THIN-OV-A", gitBranch(t, wt))
	requireOK(t, armHuman(h, h.WorkDir, "push-ops"))
	gitOK(t, filepath.Join(workerB, ".armature"), "pull", "--ff-only")

	blocked := armHuman(h, workerB, "claim", "THIN-OV-B", "--worktree")
	requireFail(t, blocked)
	requireText(t, blocked, "scope overlap")
	requireText(t, blocked, "--force")

	forced := armHuman(h, workerB, "claim", "THIN-OV-B", "--worktree", "--force")
	requireOK(t, forced)
	require.DirExists(t, filepath.Join(workerB, ".worktrees", "THIN-OV-B"))
	require.Equal(t, "task/THIN-OV-B", gitBranch(t, filepath.Join(workerB, ".worktrees", "THIN-OV-B")))
}

func TestClaimUnderMergedAncestorOffersCancel_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	story := taskIssue("THIN-STORY", "story.go")
	story["type"] = "story"
	story["title"] = "parent story"
	applyVerified(t, h, []map[string]any{story})
	promoteLeaf(t, h, "THIN-STORY", "story.go")

	child := taskIssue("THIN-CHILD", "child.go")
	child["parent"] = "THIN-STORY"
	applyVerified(t, h, []map[string]any{child})

	res := armHuman(h, h.WorkDir, "claim", "THIN-CHILD", "--worktree")
	requireFail(t, res)
	requireText(t, res, "under a merged ancestor")
	requireText(t, res, "arm transition --issue THIN-CHILD --to cancelled")
	_, err := os.Stat(filepath.Join(h.WorkDir, ".worktrees", "THIN-CHILD"))
	require.True(t, os.IsNotExist(err))
}
