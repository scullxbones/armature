package harness_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestShowTruncatesFullFieldAndSpend_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	longOutcome := "HEAD-" + strings.Repeat("n", 600) + "-TAIL"
	applyVerified(t, h, []map[string]any{
		taskIssue("THIN-SHOW-LONG", "long.go"),
		taskIssue("THIN-SHOW-NEXT", "next.go"),
	})
	wt := claimWorktree(t, h, "THIN-SHOW-LONG")
	require.NoError(t, os.WriteFile(filepath.Join(wt, "long.go"), []byte("package long\n"), 0o600))
	gitOK(t, wt, "add", "long.go")
	gitOK(t, wt, "commit", "-m", "feat: long")
	done := armHuman(h, wt, "transition", "--issue", "THIN-SHOW-LONG", "--to", "done",
		"--force", "--skip-delivery-gate", "--outcome", longOutcome)
	requireOK(t, done)

	missing := armHuman(h, h.WorkDir, "show")
	requireExit(t, missing, 1)
	require.Equal(t, "Error [SHOW-1]: issue ID is required (via --issue flag or positional argument)\nTry: arm list\nTry: arm show\n", missing.Stdout)
	require.Empty(t, missing.Stderr)

	human := armHuman(h, h.WorkDir, "show", "--issue", "THIN-SHOW-NEXT", "THIN-SHOW-LONG")
	requireOK(t, human)
	require.Empty(t, human.Stderr)
	nextAt := strings.Index(human.Stdout, "ID:        THIN-SHOW-NEXT")
	longAt := strings.Index(human.Stdout, "ID:        THIN-SHOW-LONG")
	require.GreaterOrEqual(t, nextAt, 0)
	require.Less(t, nextAt, longAt)
	require.Contains(t, human.Stdout, "\n---\n")
	require.Contains(t, human.Stdout, longOutcome)
	require.Contains(t, human.Stdout, "Spend-to-date: $0.000000 (0 in / 0 out)")

	fields := armHuman(h, h.WorkDir, "show", "--field", "status,title", "THIN-SHOW-LONG")
	requireOK(t, fields)
	require.Equal(t, "done\nTHIN-SHOW-LONG task\n", fields.Stdout)

	js := armFormat(h, h.WorkDir, "json", "show", "THIN-SHOW-LONG")
	requireOK(t, js)
	require.Contains(t, js.Stdout, "HEAD-")
	require.NotContains(t, js.Stdout, "-TAIL")
	require.Contains(t, js.Stdout, `"truncated"`)
	require.Contains(t, js.Stdout, `"outcome"`)

	full := armFormat(h, h.WorkDir, "json", "show", "--full", "--issue", "THIN-SHOW-LONG")
	requireOK(t, full)
	require.Contains(t, full.Stdout, longOutcome)
	require.NotContains(t, full.Stdout, `"truncated"`)
}
