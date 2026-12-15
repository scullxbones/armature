package promotion

import (
	"strings"
	"testing"
	"time"

	"github.com/scullxbones/armature/internal/ops"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDoctorD14Guidance_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	expl, sug := DoctorD14Guidance(nil, nil, PlanOpts{})
	assert.Contains(t, expl, "done→merged")
	assert.Equal(t, []string{fallbackGuidance}, sug)

	_, sug = DoctorD14Guidance([]string{"R -> P"}, nil, PlanOpts{})
	assert.Equal(t, []string{fallbackGuidance}, sug)

	// A subject the graph does not contain has an empty plan, so the
	// explanation stays the standing text.
	unknown := Graph{"P": {Status: ops.StatusMerged}}
	expl, sug = DoctorD14Guidance([]string{"missing -> P"}, unknown, PlanOpts{})
	assert.Equal(t, d14ExplanationText(), expl)
	assert.NotContains(t, expl, treeRepairGuidance)
	assert.Equal(t, findingHeaderPrefix+"missing -> P", sug[0])

	allMerged := Graph{
		"P": {Status: "merged", Children: []string{"R"}},
		"R": {Status: "done", Parent: "P", Children: []string{"C"}},
		"C": {Status: "merged", Parent: "R"},
	}
	expl, sug = DoctorD14Guidance([]string{"R -> P"}, allMerged, PlanOpts{})
	assert.NotContains(t, expl, "children are merged")
	assert.Equal(t, findingHeaderPrefix+"R -> P", sug[0])
	assert.Equal(t, "arm reopen --issue P", sug[1])
	assert.NotContains(t, sug, "Option B:")

	repair := Graph{
		"E": {Status: "merged", Children: []string{"R"}},
		"R": {Status: "done", Parent: "E", Children: []string{"O"}},
		"O": {Status: "open", Parent: "R"},
	}
	expl, sug = DoctorD14Guidance([]string{"R -> E"}, repair, PlanOpts{})
	assert.Contains(t, expl, treeRepairGuidance)
	assert.Equal(t, findingHeaderPrefix+"R -> E", sug[0])
	assert.Equal(t, "arm reopen --issue E", sug[1])
	assert.Contains(t, sug, "arm claim --issue O --worktree")
	assert.NotContains(t, sug, "arm claim --issue R")

	_, sugO := DoctorD14Guidance([]string{"O under merged E (open)"}, repair, PlanOpts{})
	assert.Equal(t, "Option A:", sugO[1])
	assert.Equal(t, "arm reopen --issue E", sugO[2])
	assert.Equal(t, "Option B:", sugO[3])
	assert.Equal(t, "arm transition --issue O --to cancelled --force", sugO[4])
}

func TestDoctorD14GuidanceDedupesLiveLease_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	now := time.Unix(1_700_000_000, 0).UTC()
	g := Graph{
		"E": {Status: ops.StatusMerged, Children: []string{"C"}},
		"C": {
			Status: ops.StatusClaimed, Parent: "E", ClaimedBy: "worker-other",
			ClaimToken: "tok", ClaimedAt: now.Unix() - 30, LastActivity: now.Unix() - 30, TTLMinutes: 60,
		},
	}
	opts := PlanOpts{Viewer: "me", Now: now.Unix()}
	_, sug := DoctorD14Guidance([]string{"C -> E", "C under merged E (claimed)"}, g, opts)
	joined := strings.Join(sug, "\n")
	assert.Equal(t, 1, strings.Count(joined, "live claimed lease on C held by worker-other"))
	assert.Contains(t, joined, findingHeaderPrefix+"C -> E")
	assert.Contains(t, joined, findingHeaderPrefix+"C under merged E (claimed)")
}

func TestDedupeLiveLease_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	lease := "live claimed lease on C held by worker-other — wait"
	first := dedupeLiveLease([]string{"  arm reopen --issue E  ", "", "   ", lease, "Option A:"}, seen)
	assert.Equal(t, []string{"arm reopen --issue E", lease, "Option A:"}, first)
	second := dedupeLiveLease([]string{lease, "Option A:", "hello lease on there", "hello lease on there"}, seen)
	assert.Equal(t, []string{"Option A:", "hello lease on there", "hello lease on there"}, second)
	require.True(t, seen[lease])
}
