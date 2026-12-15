package harness_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestClaimUnderMergedAncestorPrintsRepair_REQ_THINCMD is the black-box proof
// for the remediation decision predicate. Claiming an open child of a merged
// story exits 1 and prints reopen, cancel, then the claim that follows repair.
func TestClaimUnderMergedAncestorPrintsRepair_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	story := taskIssue("THIN-DECIDE-STORY", "story.go")
	story["type"] = "story"
	story["title"] = "parent story"
	applyVerified(t, h, []map[string]any{story})
	promoteLeaf(t, h, "THIN-DECIDE-STORY", "story.go")

	child := taskIssue("THIN-DECIDE", "child.go")
	child["parent"] = "THIN-DECIDE-STORY"
	applyVerified(t, h, []map[string]any{child})

	res := armHuman(h, h.WorkDir, "claim", "THIN-DECIDE", "--worktree")
	require.Equal(t, 1, res.ExitCode, "stdout:\n%s\nstderr:\n%s", res.Stdout, res.Stderr)
	require.Equal(t, "Error [CLAIM-1]: cannot claim THIN-DECIDE: under a merged ancestor (tree consistency)\n"+
		"Try: Option A:\n"+
		"Try: arm reopen --issue THIN-DECIDE-STORY\n"+
		"Try: Option B:\n"+
		"Try: arm transition --issue THIN-DECIDE --to cancelled --force\n"+
		"Try: more steps follow after tree repair to promote remaining descendants\n"+
		"Try: arm claim --issue THIN-DECIDE --worktree\n", res.Stdout)
	require.Empty(t, res.Stderr)
	_, err := os.Stat(filepath.Join(h.WorkDir, ".worktrees", "THIN-DECIDE"))
	require.True(t, os.IsNotExist(err))
}
