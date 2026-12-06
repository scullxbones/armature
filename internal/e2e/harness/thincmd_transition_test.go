package harness_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTransitionRefusesMergedAndInvalidTargets_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	applyVerified(t, h, []map[string]any{taskIssue("THIN-TR", "tr.go")})

	merged := armHuman(h, h.WorkDir, "transition", "THIN-TR", "--to", "merged")
	requireFail(t, merged)
	requireText(t, merged, "arm transition --to merged is refused")
	requireText(t, merged, "arm merged --issue THIN-TR")

	invalid := armHuman(h, h.WorkDir, "transition", "THIN-TR", "--to", "banana")
	requireFail(t, invalid)
	requireText(t, invalid, `invalid status "banana"`)

	missing := armHuman(h, h.WorkDir, "transition", "THIN-TR")
	requireFail(t, missing)
	requireText(t, missing, `required flag(s) "to" not set`)

	skip := armHuman(h, h.WorkDir, "transition", "THIN-TR", "--to", "in-progress", "--skip-delivery-gate")
	requireFail(t, skip)
	requireText(t, skip, "--skip-delivery-gate is only valid with --to done")
}

func TestTransitionRejectsDoneOnMain_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	applyVerified(t, h, []map[string]any{taskIssue("THIN-MAIN", "main.go")})
	head := gitHead(t, h.WorkDir)

	res := armHuman(h, h.WorkDir, "transition", "THIN-MAIN", "--to", "done", "--base", head, "--tip", head)
	requireFail(t, res)
	requireText(t, res, "cannot transition to done while on main branch")
	require.NotEqual(t, "done", showField(t, h, h.WorkDir, "THIN-MAIN", "status"))
}

func TestTransitionInProgressThenIdenticalNoOp_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	applyVerified(t, h, []map[string]any{taskIssue("THIN-IP", "ip.go")})
	wt := claimWorktree(t, h, "THIN-IP")

	first := armHuman(h, wt, "transition", "--issue", "THIN-IP", "--to", "in-progress")
	requireOK(t, first)
	requireText(t, first, "THIN-IP")
	require.Equal(t, "in-progress", showField(t, h, h.WorkDir, "THIN-IP", "status"))

	again := armHuman(h, wt, "transition", "--issue", "THIN-IP", "--to", "in-progress")
	requireOK(t, again)
	requireText(t, again, "no-op: identical payload, nothing appended")
	require.Equal(t, "in-progress", showField(t, h, h.WorkDir, "THIN-IP", "status"))
}

func TestTransitionDoneFromWorktreeWithSkipGate_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	applyVerified(t, h, []map[string]any{taskIssue("THIN-DONE", "done.go")})
	wt := claimWorktree(t, h, "THIN-DONE")
	require.NoError(t, os.WriteFile(filepath.Join(wt, "done.go"), []byte("package done\n"), 0o600))
	gitOK(t, wt, "add", "done.go")
	gitOK(t, wt, "commit", "-m", "feat: done")

	onMain := armHuman(h, h.WorkDir, "transition", "THIN-DONE", "--to", "done", "--skip-delivery-gate")
	requireFail(t, onMain)
	requireText(t, onMain, "cannot transition to done while on main branch")

	res := armHuman(h, wt, "transition", "--issue", "THIN-DONE", "--to", "done",
		"--force", "--skip-delivery-gate", "--outcome", "scenario completed for the black-box proof")
	requireOK(t, res)
	require.Equal(t, "done", showField(t, h, h.WorkDir, "THIN-DONE", "status"))
	require.Equal(t, "scenario completed for the black-box proof", showField(t, h, h.WorkDir, "THIN-DONE", "outcome"))
}
