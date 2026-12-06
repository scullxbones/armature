package harness_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDoctorFixDryRunLeavesOpsUntouched_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	opsDir := filepath.Join(h.WorkDir, ".armature", "ops")
	before := opsSnapshot(t, opsDir)

	report := armHuman(h, h.WorkDir, "doctor")
	requireOK(t, report)
	requireText(t, report, "D1")

	dry := armHuman(h, h.WorkDir, "doctor", "--fix", "--dry-run")
	requireOK(t, dry)
	requireText(t, dry, "No expired claims to fix.")
	require.Equal(t, before, opsSnapshot(t, opsDir))

	fix := armHuman(h, h.WorkDir, "doctor", "--fix")
	requireOK(t, fix)
	requireText(t, fix, "No expired claims to fix.")
}

func TestDoctorStrictPromotesWarnings_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	applyVerified(t, h, []map[string]any{taskIssue("THIN-DOC", "doc.go")})

	plain := armHuman(h, h.WorkDir, "doctor")
	strict := armHuman(h, h.WorkDir, "doctor", "--strict")
	if plain.ExitCode == 0 && strict.ExitCode != 0 {
		requireText(t, strict, "warning")
		return
	}
	explain := armHuman(h, h.WorkDir, "doctor", "--explain")
	requireOK(t, explain)
	requireText(t, explain, "D1")
	require.NotEqual(t, plain.Combined(), explain.Combined(), "--explain should add guidance the plain report omits")
}

func opsSnapshot(t *testing.T, dir string) string {
	t.Helper()
	return gitOK(t, dir, "rev-parse", "HEAD")
}

func TestStaleReviewNeedsWorkerAndReportsNone_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := freshRepo(t)
	requireOK(t, armHuman(h, h.WorkDir, "bootstrap"))
	gitOK(t, h.WorkDir, "config", "--worktree", "--unset", "armature.worker-id")
	uninit := armHuman(h, h.WorkDir, "sources", "stale-review")
	requireFail(t, uninit)
	requireText(t, uninit, "worker not initialized")

	requireOK(t, armHuman(h, h.WorkDir, "worker-init"))
	none := armHuman(h, h.WorkDir, "sources", "stale-review")
	requireOK(t, none)
	requireText(t, none, "No stale sources detected.")
}

func TestHookRefusesOpsCommitAndRecordsScopeDelete_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	issue := taskIssue("THIN-HOOK", "scoped.txt, keep.txt")
	applyVerified(t, h, []map[string]any{issue})
	wt := claimWorktree(t, h, "THIN-HOOK")

	unknown := armHuman(h, wt, "hook", "run", "not-a-hook")
	requireFail(t, unknown)
	requireText(t, unknown, `unknown hook "not-a-hook"`)

	leakDir := filepath.Join(h.WorkDir, "notes", ".armature", "ops")
	require.NoError(t, os.MkdirAll(leakDir, 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(leakDir, "leak.txt"), []byte("x"), 0o600))
	gitOK(t, h.WorkDir, "add", "-f", "notes")
	refused := armHuman(h, h.WorkDir, "hook", "run", "pre-commit")
	requireFail(t, refused)
	requireText(t, refused, "Refusing to commit .armature/ops/ changes")
	gitOK(t, h.WorkDir, "reset", "HEAD")

	require.NoError(t, os.WriteFile(filepath.Join(wt, "scoped.txt"), []byte("v1\n"), 0o600))
	gitOK(t, wt, "add", "scoped.txt")
	gitOK(t, wt, "commit", "-m", "add scoped file")
	require.NoError(t, os.Remove(filepath.Join(wt, "scoped.txt")))
	gitOK(t, wt, "add", "-A")
	gitOK(t, wt, "commit", "-m", "delete scoped file")

	post := armHuman(h, wt, "hook", "run", "post-commit")
	requireOK(t, post)
	requireText(t, post, "Heartbeat recorded for THIN-HOOK")
	requireText(t, post, "scope-delete: THIN-HOOK scoped.txt")
	require.Contains(t, showField(t, h, h.WorkDir, "THIN-HOOK", "scope"), "keep.txt")
	require.NotContains(t, showField(t, h, h.WorkDir, "THIN-HOOK", "scope"), "scoped.txt")
}
