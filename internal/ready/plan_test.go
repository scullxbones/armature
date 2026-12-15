package ready

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type planFlags struct {
	workerID    string
	parent      string
	assignedTo  string
	explain     bool
	waves       bool
	structured  bool
	interactive bool
}

func (f planFlags) run(queue, claims map[string]Facts) (QueueScreen, []ReadyEntry, []ExpiredClaimEntry, [][]ReadyEntry, map[string]string) {
	return PlanQueue(queue, claims, f.workerID, f.parent, f.assignedTo, f.explain, f.waves, f.structured, f.interactive)
}

func TestPlanQueueScreens_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	queue, claims := planFixture()

	tests := []struct {
		name  string
		req   planFlags
		want  QueueScreen
		waves bool
	}{
		{name: "explain text", req: planFlags{explain: true, waves: true, interactive: true}, want: QueueExplainText},
		{name: "explain structured", req: planFlags{explain: true, structured: true, waves: true}, want: QueueExplainStructured},
		{name: "structured waves", req: planFlags{structured: true, waves: true, interactive: true}, want: QueueStructured, waves: true},
		{name: "structured without waves", req: planFlags{structured: true}, want: QueueStructured},
		{name: "interactive", req: planFlags{interactive: true, waves: true}, want: QueueInteractive},
		{name: "plain ignores waves", req: planFlags{waves: true}, want: QueuePlain},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			screen, _, _, waveRows, _ := tt.req.run(queue, claims)
			assert.Equal(t, tt.want, screen)
			if tt.waves {
				assert.NotNil(t, waveRows)
				assert.NotEmpty(t, waveRows)
			} else {
				assert.Nil(t, waveRows)
			}
		})
	}
}

func TestPlanQueueExplainIgnoresParent_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	queue, claims := planFixture()
	screen, entries, expired, _, notReady := planFlags{explain: true, parent: "STORY", assignedTo: "ada"}.run(queue, claims)
	assert.Equal(t, QueueExplainText, screen)
	assert.Contains(t, notReady, "BLOCKED")
	assert.NotContains(t, notReady, "CHILD")
	assert.Nil(t, entries)
	assert.Nil(t, expired)
}

func TestPlanQueueParentAndAssignee_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	queue, claims := planFixture()

	screen, entries, expired, _, _ := planFlags{}.run(queue, claims)
	assert.Equal(t, QueuePlain, screen)
	assert.Equal(t, []string{"B", "CHILD", "OTHER"}, issueIDs(entries))
	assert.Equal(t, []string{"STALE-CHILD", "STALE-OTHER"}, expiredIDs(expired))

	_, entries, expired, _, _ = planFlags{parent: "STORY"}.run(queue, claims)
	assert.Equal(t, []string{"CHILD"}, issueIDs(entries))
	assert.Equal(t, []string{"STALE-CHILD"}, expiredIDs(expired))

	_, entries, expired, _, _ = planFlags{assignedTo: "ada"}.run(queue, claims)
	assert.Equal(t, []string{"CHILD"}, issueIDs(entries))
	assert.Equal(t, []string{"STALE-CHILD"}, expiredIDs(expired))

	_, entries, expired, _, _ = planFlags{parent: "STORY", assignedTo: "ada"}.run(queue, claims)
	assert.Equal(t, []string{"CHILD"}, issueIDs(entries))
	assert.Equal(t, []string{"STALE-CHILD"}, expiredIDs(expired))

	_, entries, expired, _, _ = planFlags{assignedTo: "nobody"}.run(queue, claims)
	assert.Empty(t, entries)
	assert.Empty(t, expired)
}

func TestPlanQueueWorkerSort_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	queue, claims := planFixture()
	// B is critical and unassigned-to-ada, so it leads until workerID prefers ada's task.
	_, plain, _, _, _ := planFlags{}.run(queue, claims)
	require.Equal(t, "B", plain[0].Issue)
	_, mine, _, _, _ := planFlags{workerID: "ada"}.run(queue, claims)
	require.Equal(t, "CHILD", mine[0].Issue)
}

func TestPlanQueueEmptyWaves_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	screen, _, _, waveRows, _ := planFlags{structured: true, waves: true}.run(nil, nil)
	assert.Equal(t, QueueStructured, screen)
	assert.NotNil(t, waveRows)
	assert.Empty(t, waveRows)
}

func TestPlanQueueExpiredAssignedUsesAssigneeNotClaimant_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	claims := map[string]Facts{
		"task-01": staleClaim("worker-a", "worker-b"),
		"task-02": staleClaim("worker-c", "worker-a"),
	}
	_, _, expired, _, _ := planFlags{assignedTo: "worker-a"}.run(nil, claims)
	assert.Equal(t, []string{"task-01"}, expiredIDs(expired))
}

func TestPlanQueueExpiredAssignedMissingIssueExcluded_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	// The stale claim is present so expiredClaims emits it. The assignee is
	// unset: there is no assignee record. ClaimedBy must not keep it.
	claims := map[string]Facts{
		"task-missing": staleClaim("", "worker-a"),
	}
	_, _, expired, _, _ := planFlags{assignedTo: "worker-a"}.run(nil, claims)
	assert.Empty(t, expired)
}

func planFixture() (map[string]Facts, map[string]Facts) {
	queue := map[string]Facts{
		"STORY":       readyFact("story", "claimed", "", "", "", "", "", false, []string{"CHILD", "STALE-CHILD"}, nil),
		"ROOT-B":      readyFact("story", "claimed", "", "", "", "", "", false, []string{"B"}, nil),
		"CHILD":       readyFact("task", "open", "STORY", "child", "low", "ada", "", false, nil, nil),
		"OTHER":       readyFact("task", "open", "", "other", "low", "bea", "", false, nil, nil),
		"B":           readyFact("task", "open", "ROOT-B", "bee", "critical", "bea", "", false, nil, nil),
		"BLOCKED":     readyFact("task", "open", "", "blocked", "", "", "", false, nil, []string{"CHILD"}),
		"STALE-CHILD": readyFact("task", "claimed", "STORY", "", "", "ada", "someone", true, nil, nil),
		"STALE-OTHER": readyFact("task", "claimed", "", "", "", "bea", "ada", true, nil, nil),
	}
	claims := map[string]Facts{
		"STALE-CHILD": readyFact("", "claimed", "", "stale child", "", "ada", "someone", true, nil, nil),
		"STALE-OTHER": readyFact("", "claimed", "", "stale other", "", "bea", "ada", true, nil, nil),
		"CHILD":       readyFact("", "open", "", "", "", "ada", "", false, nil, nil),
		"OTHER":       readyFact("", "open", "", "", "", "bea", "", false, nil, nil),
		"B":           readyFact("", "open", "", "", "", "bea", "", false, nil, nil),
	}
	return queue, claims
}

func readyFact(kind, status, parent, title, priority, assigned, claimedBy string, stale bool, children, blockedBy []string) Facts {
	return NewFacts(
		kind, status, parent, title, priority, assigned, "", "", claimedBy,
		0, 0, 0, 0, stale,
		nil, children, blockedBy, nil,
	)
}

func staleClaim(assigned, claimedBy string) Facts {
	return readyFact("", "claimed", "", "", "", assigned, claimedBy, true, nil, nil)
}

func issueIDs(entries []ReadyEntry) []string {
	ids := make([]string, 0, len(entries))
	for _, e := range entries {
		ids = append(ids, e.Issue)
	}
	return ids
}

func expiredIDs(entries []ExpiredClaimEntry) []string {
	ids := make([]string, 0, len(entries))
	for _, e := range entries {
		ids = append(ids, e.Issue)
	}
	return ids
}
