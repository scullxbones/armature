package delivery

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/scullxbones/armature/internal/deliverygate"
	"github.com/scullxbones/armature/internal/gitoid"
	"github.com/scullxbones/armature/internal/portfake"

	"github.com/scullxbones/armature/internal/gittest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func commitFile(t *testing.T, repo, name, body, msg string) string {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(repo, name), []byte(body), 0o644))
	gittest.Git(t, repo, "add", name)
	gittest.Git(t, repo, "commit", "-m", msg)
	git := gittest.Open(repo)
	sha, err := git.HeadSHA()
	require.NoError(t, err)
	return sha
}

func TestRecordWritesRef_REQ_LNGHZN_S11_T1(t *testing.T) {
	t.Parallel()
	repo := gittest.InitRepo(t)
	base := commitFile(t, repo, "a.txt", "one\n", "init")
	gittest.Git(t, repo, "branch", "-M", "main")
	gittest.Git(t, repo, "checkout", "-b", "task/rec-01")
	tip := commitFile(t, repo, "b.txt", "two\n", "feat(rec-01): add b")

	git := gittest.Open(repo)
	snap, err := Record(portfake.IO(), git, Request{
		IssueID:           "rec-01",
		IssueType:         "task",
		Base:              base,
		Tip:               tip,
		Branch:            "task/rec-01",
		IntegrationBranch: "main",
	})
	require.NoError(t, err)
	assert.Equal(t, base, snap.Base)
	assert.Equal(t, tip, snap.Tip)
	assert.Equal(t, "task/rec-01", snap.Branch)
	assert.Equal(t, "main", snap.IntegrationBranch)

	got, err := git.ResolveRevision(RefName("rec-01"))
	require.NoError(t, err)
	assert.Equal(t, tip, got)
}

func TestValidateRejectsMissingObjects_REQ_LNGHZN_S11_T1(t *testing.T) {
	t.Parallel()
	repo := gittest.InitRepo(t)
	commitFile(t, repo, "a.txt", "one\n", "init")
	git := gittest.Open(repo)

	_, err := validate(portfake.IO(), git, Request{
		IssueID:   "rec-missing",
		IssueType: "task",
		Base:      gitoid.PadSHA1("deadbeef"),
		Tip:       gitoid.PadSHA1("cafebabe"),
	})
	require.Error(t, err)
	assert.True(t, IsRecordError(err))
	var rec *recordError
	require.ErrorAs(t, err, &rec)
	assert.Equal(t, "missing-objects", rec.kind)
}

func TestValidateRejectsEmptyRange(t *testing.T) {
	t.Parallel()
	repo := gittest.InitRepo(t)
	sha := commitFile(t, repo, "a.txt", "one\n", "init")
	gittest.Git(t, repo, "branch", "task/rec-empty")
	git := gittest.Open(repo)

	_, err := validate(portfake.IO(), git, Request{
		IssueID:   "rec-empty",
		IssueType: "task",
		Base:      sha,
		Tip:       sha,
		Branch:    "task/rec-empty",
	})
	require.Error(t, err)
	var rec *recordError
	require.ErrorAs(t, err, &rec)
	assert.Equal(t, "empty-range", rec.kind)
}

func TestValidateRejectsUnrelatedTip(t *testing.T) {
	t.Parallel()
	repo := gittest.InitRepo(t)
	base := commitFile(t, repo, "a.txt", "one\n", "init")
	gittest.Git(t, repo, "branch", "-M", "main")
	gittest.Git(t, repo, "checkout", "-b", "task/rec-unrel")
	claimed := commitFile(t, repo, "b.txt", "two\n", "feat(rec-unrel): on branch")
	gittest.Git(t, repo, "checkout", "main")
	other := commitFile(t, repo, "c.txt", "other\n", "unrelated")

	git := gittest.Open(repo)
	_, err := validate(portfake.IO(), git, Request{
		IssueID:   "rec-unrel",
		IssueType: "task",
		Base:      base,
		Tip:       other,
		Branch:    "task/rec-unrel",
	})
	require.Error(t, err, "claimed tip is %s", claimed)
	var rec *recordError
	require.ErrorAs(t, err, &rec)
	assert.Equal(t, "unrelated-range", rec.kind)
}

func TestRecordArgvFillsIssueKeepsShaPlaceholder(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "arm delivery record --issue TASK-01 --base <sha> --tip <sha>", RecordArgv("TASK-01"))
}

func TestRecordArgvFilled_REQ_TOPTIER_S18_T4(t *testing.T) {
	t.Parallel()
	assert.Equal(t,
		"arm delivery record --issue TASK-01 --base aaa --tip bbb",
		RecordArgvFilled("TASK-01", "aaa", "bbb"))
}

func TestValidateRejectsUnknownIssueWithoutProvenance_REQ_LNGHZN_S11_T1(t *testing.T) {
	t.Parallel()
	repo := gittest.InitRepo(t)
	base := commitFile(t, repo, "a.txt", "one\n", "init")
	gittest.Git(t, repo, "branch", "-M", "main")
	tip := commitFile(t, repo, "b.txt", "two\n", "feat: add b")

	git := gittest.Open(repo)
	_, err := validate(portfake.IO(), git, Request{
		IssueID:   "does-not-exist",
		IssueType: "",
		Base:      base,
		Tip:       tip,
	})
	require.Error(t, err, "unknown issue with empty type must not get a provenance exemption")
	var rec *recordError
	require.ErrorAs(t, err, &rec)
	assert.Equal(t, "no-provenance", rec.kind)

	_, resolveErr := git.ResolveRevision(RefName("does-not-exist"))
	require.Error(t, resolveErr, "validate must not write a delivery ref")

	_, bareEpicErr := validate(portfake.IO(), git, Request{
		IssueID:   "epic-bare",
		IssueType: "epic",
		Base:      base,
		Tip:       tip,
	})
	require.NoError(t, bareEpicErr, "known epic type may record without a derived branch name")
}

func TestValidateRejectsUnreadableBoundWorktreeHEAD_REQ_LNGHZN_S11_T1(t *testing.T) {
	t.Parallel()
	repo := gittest.InitRepo(t)
	base := commitFile(t, repo, "a.txt", "one\n", "init")
	gittest.Git(t, repo, "branch", "-M", "main")
	gittest.Git(t, repo, "checkout", "-b", "task/rec-head")
	tip := commitFile(t, repo, "b.txt", "two\n", "feat(rec-head): add b")

	require.NoError(t, os.WriteFile(filepath.Join(repo, ".git", "HEAD"), []byte("ref: refs/heads/missing-branch\n"), 0o644))

	git := gittest.Open(repo)
	_, err := validate(portfake.IO(), git, Request{
		IssueID:      "rec-head",
		IssueType:    "task",
		Base:         base,
		Tip:          tip,
		Branch:       "task/rec-head",
		WorktreePath: repo,
	})
	require.Error(t, err, "bound worktree with unreadable HEAD must fail closed")
	var rec *recordError
	require.ErrorAs(t, err, &rec)
	assert.Equal(t, "head-unreadable", rec.kind)
}

func TestClaimedBranchSelectsRecordedBase(t *testing.T) {
	t.Parallel()
	repo := gittest.InitRepo(t)
	root := commitFile(t, repo, "a.txt", "one\n", "init")
	gittest.Git(t, repo, "branch", "-M", "main")
	gittest.Git(t, repo, "checkout", "-b", "other-parent")
	gittest.Git(t, repo, "checkout", "-b", "task/rec-cov")
	tip := commitFile(t, repo, "b.txt", "two\n", "feat(rec-cov): add b")
	git := gittest.Open(repo)
	gitDir := filepath.Join(repo, ".git")
	require.NoError(t, os.WriteFile(filepath.Join(gitDir, deliverygate.ClaimedBranchFileName), []byte("other-parent\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(gitDir, deliverygate.BaseCommitFileName), []byte(tip+"\n"), 0o600))
	require.NoError(t, git.SetGitConfig(deliverygate.ParentBranchConfigKey("task/rec-cov"), "other-parent"))

	gotBase, err := resolveBase(portfake.IO(), git, repo, tip, "task/rec-cov", "main")
	require.NoError(t, err)
	assert.Equal(t, tip, gotBase)
	assert.NotEqual(t, root, gotBase)

	req := Request{IssueID: "rec-cov", IssueType: "task", WorktreePath: repo, Tip: tip}
	assert.Equal(t, "other-parent", inferBranch(portfake.IO(), git, req))
	require.NoError(t, checkProvenance(portfake.IO(), git, req, tip, ""))
	parent, err := git.ResolveRevision("refs/heads/other-parent")
	require.NoError(t, err)
	assert.Equal(t, parent, resolveClaimedBranchTip(portfake.IO(), git, req, "task/rec-cov"))

	snap, err := ComputeFromWorktree(portfake.IO(), git, repo, "rec-cov", "task", "main")
	require.NoError(t, err)
	assert.Equal(t, "other-parent", snap.Branch)
	require.NoError(t, os.Remove(filepath.Join(gitDir, deliverygate.ClaimedBranchFileName)))
	gittest.Git(t, repo, "checkout", "other-parent")
	assert.Equal(t, "other-parent", inferBranch(portfake.IO(), git, req))
}
