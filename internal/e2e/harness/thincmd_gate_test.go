package harness_test

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestGateRunRecordsProfileOutcome_REQ_THINCMD is the #560 black-box for
// arm gate run. It drives the arm binary only: a repo with no gates file,
// a committed profile that prints, a profile whose command fails, an
// unknown profile, an empty command, an unsafe profile name, and a clean
// tree that the run itself leaves dirty.
func TestGateRunRecordsProfileOutcome_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)

	missing := armHuman(h, h.WorkDir, "gate", "run", "full")
	t.Logf("no gates exit=%d\nstdout:\n%s\nstderr:\n%s", missing.ExitCode, missing.Stdout, missing.Stderr)
	requireFail(t, missing)
	requireText(t, missing, "no gates configured")
	requireText(t, missing, "gates.json")

	gates := `{
		"full": {"command": ["echo", "hello-gate"]},
		"fast": {"command": ["false"]},
		"empty": {"command": []}
	}`
	gatesPath := filepath.Join(h.WorkDir, "gates.json")
	require.NoError(t, os.WriteFile(gatesPath, []byte(gates), 0o644))
	// Bootstrap deploys untracked skill files. Commit them with gates.json so
	// the citable run is a clean tree, then a later untracked file is the dirty run.
	gitOK(t, h.WorkDir, "add", "gates.json", ".claude")
	gitOK(t, h.WorkDir, "commit", "-m", "test: add gates.json")
	status := gitOK(t, h.WorkDir, "status", "--porcelain")
	require.Empty(t, strings.TrimSpace(status), "fixture must be clean before the citable run:\n%s", status)

	clean := armHuman(h, h.WorkDir, "gate", "run", "full")
	t.Logf("clean exit=%d\nstdout:\n%s\nstderr:\n%s", clean.ExitCode, clean.Stdout, clean.Stderr)
	requireOK(t, clean)
	requireText(t, clean, "gate full exit=0 log=")
	require.NotContains(t, clean.Combined(), "uncommitted")
	require.NotContains(t, clean.Combined(), "Error [")
	logPath := gateLogPath(t, clean.Stdout, "full", 0)
	logged, err := os.ReadFile(logPath)
	require.NoError(t, err)
	require.Contains(t, string(logged), "hello-gate")

	failed := armHuman(h, h.WorkDir, "gate", "run", "fast")
	t.Logf("failed exit=%d\nstdout:\n%s\nstderr:\n%s", failed.ExitCode, failed.Stdout, failed.Stderr)
	requireExit(t, failed, 1)
	requireText(t, failed, "gate fast exit=")
	require.NotContains(t, failed.Stdout, "gate fast exit=0")
	requireText(t, failed, "gate fast exited")
	require.NotContains(t, failed.Combined(), "Error [")

	unknown := armHuman(h, h.WorkDir, "gate", "run", "missing")
	t.Logf("unknown exit=%d\nstdout:\n%s\nstderr:\n%s", unknown.ExitCode, unknown.Stdout, unknown.Stderr)
	requireFail(t, unknown)
	requireText(t, unknown, `gate profile "missing" is not configured`)

	empty := armHuman(h, h.WorkDir, "gate", "run", "empty")
	t.Logf("empty exit=%d\nstdout:\n%s\nstderr:\n%s", empty.ExitCode, empty.Stdout, empty.Stderr)
	requireFail(t, empty)
	requireText(t, empty, `gate profile "empty" has an empty command`)

	unsafe := armHuman(h, h.WorkDir, "gate", "run", "../evil")
	t.Logf("unsafe exit=%d\nstdout:\n%s\nstderr:\n%s", unsafe.ExitCode, unsafe.Stdout, unsafe.Stderr)
	requireFail(t, unsafe)
	requireText(t, unsafe, "invalid gate profile")
	requireText(t, unsafe, `^[A-Za-z0-9_.-]+$`)

	require.NoError(t, os.WriteFile(filepath.Join(h.WorkDir, "dirty.txt"), []byte("x"), 0o644))
	dirty := armHuman(h, h.WorkDir, "gate", "run", "full")
	t.Logf("dirty exit=%d\nstdout:\n%s\nstderr:\n%s", dirty.ExitCode, dirty.Stdout, dirty.Stderr)
	requireOK(t, dirty)
	requireText(t, dirty, "gate full exit=0 log=")
	requireText(t, dirty, "warning: dirty tree — gate evidence recorded as uncommitted (not citable)")
}

func gateLogPath(t *testing.T, stdout, profile string, exit int) string {
	t.Helper()
	want := "gate " + profile + " exit=" + strconv.Itoa(exit) + " log="
	for _, line := range strings.Split(stdout, "\n") {
		if strings.HasPrefix(line, want) {
			return strings.TrimPrefix(line, want)
		}
	}
	t.Fatalf("no %q line in stdout:\n%s", want, stdout)
	return ""
}
