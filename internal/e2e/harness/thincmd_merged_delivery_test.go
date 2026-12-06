package harness_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMergedRejectsMissingOpenAndViolations_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)

	missingFlag := armHuman(h, h.WorkDir, "merged")
	requireFail(t, missingFlag)
	requireText(t, missingFlag, "issue")

	unknown := armHuman(h, h.WorkDir, "merged", "--issue", "THIN-NO-MERGE")
	requireFail(t, unknown)
	requireText(t, unknown, "issue THIN-NO-MERGE not found")

	applyVerified(t, h, []map[string]any{taskIssue("THIN-MERGE", "merge.go")})
	open := armHuman(h, h.WorkDir, "merged", "--issue", "THIN-MERGE")
	requireFail(t, open)
	requireText(t, open, `status "open"`)
	requireText(t, open, "arm merged requires status=done")

	base := gitHead(t, h.WorkDir)
	wt := claimWorktree(t, h, "THIN-MERGE")
	requireOK(t, armHuman(h, wt, "transition", "--issue", "THIN-MERGE", "--to", "in-progress"))
	require.NoError(t, os.WriteFile(filepath.Join(wt, "merge.go"), []byte("package merge\n"), 0o600))
	gitOK(t, wt, "add", "merge.go")
	gitOK(t, wt, "commit", "-m", "feat: merge")
	tip := gitHead(t, wt)
	feature := gitBranch(t, wt)
	done := armHuman(h, wt, "transition", "--issue", "THIN-MERGE", "--to", "done",
		"--force", "--skip-delivery-gate", "--branch", feature, "--outcome", "scenario completed for the black-box proof")
	requireOK(t, done)
	require.Equal(t, "done", showField(t, h, h.WorkDir, "THIN-MERGE", "status"))
	recordAssessment(t, h, wt, "THIN-MERGE", base, tip, "merge.go")
	mainBranch := gitBranch(t, h.WorkDir)
	gitOK(t, h.WorkDir, "checkout", mainBranch)
	gitOK(t, h.WorkDir, "-c", "core.hooksPath=/dev/null", "merge", "--no-ff", feature, "-m", "Merge "+feature)
	gitOK(t, h.WorkDir, "push", "-u", "origin", mainBranch)

	gitDir := strings.TrimSpace(gitOK(t, wt, "rev-parse", "--absolute-git-dir"))
	require.NoError(t, os.WriteFile(filepath.Join(gitDir, "armature-hook.log"), []byte("t violation: planted\n"), 0o600))
	blocked := armHuman(h, h.WorkDir, "merged", "--issue", "THIN-MERGE")
	requireFail(t, blocked)
	requireText(t, blocked, "hook log contains violations")
	requireText(t, blocked, "--force")

	forced := armHuman(h, h.WorkDir, "merged", "--issue", "THIN-MERGE", "--force")
	requireOK(t, forced)
	require.NotContains(t, forced.Combined(), "hook log contains violations")
	require.Equal(t, "merged", showField(t, h, h.WorkDir, "THIN-MERGE", "status"))
}

func TestMergedPromotesDoneLeaf_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	applyVerified(t, h, []map[string]any{taskIssue("THIN-PROMO", "promo.go")})
	promoteLeaf(t, h, "THIN-PROMO", "promo.go")

	again := armHuman(h, h.WorkDir, "merged", "--issue", "THIN-PROMO", "--pr", "4475")
	requireOK(t, again)
	requireText(t, again, "THIN-PROMO is already merged")
	requireText(t, again, "4475")
	require.Equal(t, "merged", showField(t, h, h.WorkDir, "THIN-PROMO", "status"))
}

func TestDeliveryRecordRequiresFlagsAndRecordsDone_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	applyVerified(t, h, []map[string]any{taskIssue("THIN-DELIV", "deliv.go")})

	noIssue := armHuman(h, h.WorkDir, "delivery", "record")
	requireFail(t, noIssue)
	requireText(t, noIssue, `required flag(s) "issue" not set`)

	noSHAs := armHuman(h, h.WorkDir, "delivery", "record", "--issue", "THIN-DELIV")
	requireFail(t, noSHAs)
	requireText(t, noSHAs, `required flag(s) "base" and "tip" not set`)

	wt := claimWorktree(t, h, "THIN-DELIV")
	base := gitHead(t, wt)
	require.NoError(t, os.WriteFile(filepath.Join(wt, "deliv.go"), []byte("package deliv\n"), 0o600))
	gitOK(t, wt, "add", "deliv.go")
	gitOK(t, wt, "commit", "-m", "feat: delivery")
	tip := gitHead(t, wt)

	recorded := armHuman(h, wt, "delivery", "record", "--issue", "THIN-DELIV", "--base", base, "--tip", tip)
	requireOK(t, recorded)
	requireText(t, recorded, "THIN-DELIV")
	require.Equal(t, "done", showField(t, h, h.WorkDir, "THIN-DELIV", "status"))

	noop := armHuman(h, wt, "delivery", "record", "--issue", "THIN-DELIV", "--base", base, "--tip", tip)
	requireOK(t, noop)
	requireText(t, noop, "no-op: identical payload, nothing appended")

	swapped := armHuman(h, wt, "delivery", "record", "--issue", "THIN-DELIV", "--base", tip, "--tip", base)
	requireFail(t, swapped)
}
