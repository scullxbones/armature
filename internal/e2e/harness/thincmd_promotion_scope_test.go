package harness_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scullxbones/armature/internal/e2e/harness"
	"github.com/stretchr/testify/require"
)

func TestPromotionScopeDerivesDeliveries_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	story := taskIssue("THIN-SCOPE-STORY", "story.go")
	story["type"] = "story"
	leaf := taskIssue("THIN-SCOPE", "scope.go")
	leaf["parent"] = "THIN-SCOPE-STORY"
	sibling := taskIssue("THIN-SCOPE-B", "scope-b.go")
	sibling["parent"] = "THIN-SCOPE-STORY"
	later := taskIssue("THIN-SCOPE-C", "scope-c.go")
	open := taskIssue("THIN-SCOPE-OPEN", "open.go")
	applyVerified(t, h, []map[string]any{story, leaf, sibling, later, open})

	missingHead := armHuman(h, h.WorkDir, "promotion-ready", "scope", "--boundary", "HEAD")
	requireFail(t, missingHead)
	requireText(t, missingHead, "--head is required")
	t.Logf("missing head exit %d: %s", missingHead.ExitCode, missingHead.Combined())

	blankHead := armHuman(h, h.WorkDir, "promotion-ready", "scope", "--head", " ", "--boundary", "HEAD")
	requireFail(t, blankHead)
	requireText(t, blankHead, "--head is required")

	missingBoundary := armHuman(h, h.WorkDir, "promotion-ready", "scope", "--head", "HEAD")
	requireFail(t, missingBoundary)
	requireText(t, missingBoundary, "--boundary is required")

	badHead := armHuman(h, h.WorkDir, "promotion-ready", "scope", "--head", "not-a-rev", "--boundary", "HEAD")
	requireFail(t, badHead)
	requireText(t, badHead, "resolve --head")
	t.Logf("bad head exit %d: %s", badHead.ExitCode, badHead.Combined())

	base := gitHead(t, h.WorkDir)
	wt := claimWorktree(t, h, "THIN-SCOPE")
	require.NoError(t, os.WriteFile(filepath.Join(wt, "scope.go"), []byte("package scope\n"), 0o600))
	gitOK(t, wt, "add", "scope.go")
	gitOK(t, wt, "commit", "-m", "feat: scope")
	tip := gitHead(t, wt)
	requireOK(t, armHuman(h, wt, "delivery", "record", "--issue", "THIN-SCOPE", "--base", base, "--tip", tip))
	recordDeliveryAtTip(t, h, "THIN-SCOPE-B", base, tip)
	recordDeliveryAtTip(t, h, "THIN-SCOPE-STORY", base, tip)

	require.NoError(t, os.WriteFile(filepath.Join(wt, "scope-c.go"), []byte("package scopec\n"), 0o600))
	gitOK(t, wt, "add", "scope-c.go")
	gitOK(t, wt, "commit", "-m", "feat: scope later")
	tip2 := gitHead(t, wt)
	recordDeliveryAtTip(t, h, "THIN-SCOPE-C", tip, tip2)

	scoped := armHuman(h, h.WorkDir, "promotion-ready", "scope",
		"--head", tip2, "--boundary", base, "--boundary-ref", "main")
	requireOK(t, scoped)
	require.Empty(t, scoped.Stderr)
	require.Contains(t, scoped.Stdout, fmt.Sprintf(
		"promotion-scope: kind=scoped head=%s boundary=%s boundary_ref=main stacked=false integration=main\n",
		tip2, base))
	require.Contains(t, scoped.Stdout, fmt.Sprintf("delivery base=%s issues=THIN-SCOPE,THIN-SCOPE-B assessed=false", base))
	require.Contains(t, scoped.Stdout, fmt.Sprintf("delivery base=%s issues=THIN-SCOPE-C assessed=false", tip))
	require.NotContains(t, scoped.Stdout, "THIN-SCOPE-STORY")
	require.NotContains(t, scoped.Stdout, "THIN-SCOPE-OPEN")
	assertScopeDeliveryOrder(t, scoped.Stdout, base, tip)
	t.Logf("scoped stdout:\n%s", scoped.Stdout)

	stacked := armHuman(h, h.WorkDir, "promotion-ready", "scope",
		"--head", tip2, "--boundary", base, "--boundary-ref", "feat/parent")
	requireOK(t, stacked)
	require.Empty(t, stacked.Stderr)
	headerAt := strings.Index(stacked.Stdout, "kind=scoped")
	stackedLine := "promotion-scope: stacked base ref feat/parent is not integration main; " +
		"pass/fail is still R2/R3/R4 on each recorded delivery base at this head\n"
	stackedAt := strings.Index(stacked.Stdout, stackedLine)
	deliveryAt := strings.Index(stacked.Stdout, "promotion-scope: delivery ")
	require.GreaterOrEqual(t, headerAt, 0)
	require.Greater(t, stackedAt, headerAt)
	require.Greater(t, deliveryAt, stackedAt)
	require.Contains(t, stacked.Stdout, "stacked=true")
	t.Logf("stacked stdout:\n%s", stacked.Stdout)

	none := armHuman(h, h.WorkDir, "promotion-ready", "scope",
		"--head", tip, "--boundary", tip, "--boundary-ref", "main")
	requireOK(t, none)
	wantNone := fmt.Sprintf("promotion-scope: kind=no-scope head=%s boundary=%s boundary_ref=main stacked=false integration=main\n", tip, tip)
	wantNone += "promotion-scope: no ID-scoped delivery; pass is not a bypass of R2/R3/R4 " +
		"because arm land promotes only done leaves whose tip is in this range and there are none\n"
	require.Equal(t, wantNone, none.Stdout)
	t.Logf("no-scope stdout:\n%s", none.Stdout)

	recordAssessment(t, h, wt, "THIN-SCOPE", base, tip2, "scope.go")
	assessed := armHuman(h, h.WorkDir, "promotion-ready", "scope",
		"--head", tip2, "--boundary", base, "--boundary-ref", "main")
	requireOK(t, assessed)
	require.Contains(t, assessed.Stdout, fmt.Sprintf("delivery base=%s issues=THIN-SCOPE,THIN-SCOPE-B assessed=true", base))
	require.Contains(t, assessed.Stdout, fmt.Sprintf("delivery base=%s issues=THIN-SCOPE-C assessed=false", tip))
	t.Logf("assessed stdout:\n%s", assessed.Stdout)
}

func recordDeliveryAtTip(t *testing.T, h *harness.Harness, id, base, tip string) {
	t.Helper()
	wt := claimWorktree(t, h, id)
	gitOK(t, wt, "merge", "--ff-only", tip)
	require.Equal(t, tip, gitHead(t, wt))
	requireOK(t, armHuman(h, wt, "delivery", "record", "--issue", id, "--base", base, "--tip", tip))
}

func assertScopeDeliveryOrder(t *testing.T, stdout, baseA, baseB string) {
	t.Helper()
	lineA := strings.Index(stdout, "delivery base="+baseA+" ")
	lineB := strings.Index(stdout, "delivery base="+baseB+" ")
	require.NotEqual(t, -1, lineA)
	require.NotEqual(t, -1, lineB)
	if baseA < baseB {
		require.Less(t, lineA, lineB)
		return
	}
	require.Less(t, lineB, lineA)
}
