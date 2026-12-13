package ready

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPlanQueueScreens_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	queue, claims := planFixture()

	tests := []struct {
		name  string
		req   QueueRequest
		want  QueueScreen
		waves bool
	}{
		{name: "explain text", req: QueueRequest{Explain: true, Waves: true, Interactive: true}, want: QueueExplainText},
		{name: "explain structured", req: QueueRequest{Explain: true, Structured: true, Waves: true}, want: QueueExplainStructured},
		{name: "structured waves", req: QueueRequest{Structured: true, Waves: true, Interactive: true}, want: QueueStructured, waves: true},
		{name: "structured without waves", req: QueueRequest{Structured: true}, want: QueueStructured},
		{name: "interactive", req: QueueRequest{Interactive: true, Waves: true}, want: QueueInteractive},
		{name: "plain ignores waves", req: QueueRequest{Waves: true}, want: QueuePlain},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			plan := PlanQueue(queue, claims, tt.req)
			assert.Equal(t, tt.want, plan.Screen)
			if tt.waves {
				assert.NotNil(t, plan.Waves)
				assert.NotEmpty(t, plan.Waves)
			} else {
				assert.Nil(t, plan.Waves)
			}
		})
	}
}

func TestPlanQueueExplainIgnoresParent_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	queue, claims := planFixture()
	plan := PlanQueue(queue, claims, QueueRequest{Explain: true, Parent: "STORY", AssignedTo: "ada"})
	assert.Equal(t, QueueExplainText, plan.Screen)
	assert.Contains(t, plan.NotReady, "BLOCKED")
	assert.NotContains(t, plan.NotReady, "CHILD")
	assert.Nil(t, plan.Entries)
	assert.Nil(t, plan.Expired)
}

func TestPlanQueueParentAndAssignee_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	queue, claims := planFixture()

	all := PlanQueue(queue, claims, QueueRequest{})
	assert.Equal(t, QueuePlain, all.Screen)
	assert.Equal(t, []string{"B", "CHILD", "OTHER"}, issueIDs(all.Entries))
	assert.Equal(t, []string{"STALE-CHILD", "STALE-OTHER"}, expiredIDs(all.Expired))

	parent := PlanQueue(queue, claims, QueueRequest{Parent: "STORY"})
	assert.Equal(t, []string{"CHILD"}, issueIDs(parent.Entries))
	assert.Equal(t, []string{"STALE-CHILD"}, expiredIDs(parent.Expired))

	assigned := PlanQueue(queue, claims, QueueRequest{AssignedTo: "ada"})
	assert.Equal(t, []string{"CHILD"}, issueIDs(assigned.Entries))
	assert.Equal(t, []string{"STALE-CHILD"}, expiredIDs(assigned.Expired))

	both := PlanQueue(queue, claims, QueueRequest{Parent: "STORY", AssignedTo: "ada"})
	assert.Equal(t, []string{"CHILD"}, issueIDs(both.Entries))
	assert.Equal(t, []string{"STALE-CHILD"}, expiredIDs(both.Expired))

	none := PlanQueue(queue, claims, QueueRequest{AssignedTo: "nobody"})
	assert.Empty(t, none.Entries)
	assert.Empty(t, none.Expired)
}

func TestPlanQueueWorkerSort_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	queue, claims := planFixture()
	// B is critical and unassigned-to-ada, so it leads until WorkerID prefers ada's task.
	plain := PlanQueue(queue, claims, QueueRequest{})
	require.Equal(t, "B", plain.Entries[0].Issue)
	mine := PlanQueue(queue, claims, QueueRequest{WorkerID: "ada"})
	require.Equal(t, "CHILD", mine.Entries[0].Issue)
}

func TestPlanQueueEmptyWaves_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	plan := PlanQueue(nil, nil, QueueRequest{Structured: true, Waves: true})
	assert.Equal(t, QueueStructured, plan.Screen)
	assert.NotNil(t, plan.Waves)
	assert.Empty(t, plan.Waves)
}

func TestPlanQueueExpiredAssignedUsesAssigneeNotClaimant_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	claims := map[string]Facts{
		"task-01": staleClaim("worker-a", "worker-b"),
		"task-02": staleClaim("worker-c", "worker-a"),
	}
	plan := PlanQueue(nil, claims, QueueRequest{AssignedTo: "worker-a"})
	assert.Equal(t, []string{"task-01"}, expiredIDs(plan.Expired))
}

func TestPlanQueueExpiredAssignedMissingIssueExcluded_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	// The stale claim is present so ExpiredClaims emits it. AssignedWorker is
	// unset: there is no assignee record. ClaimedBy must not keep it.
	claims := map[string]Facts{
		"task-missing": staleClaim("", "worker-a"),
	}
	plan := PlanQueue(nil, claims, QueueRequest{AssignedTo: "worker-a"})
	assert.Empty(t, plan.Expired)
}

func planFixture() (map[string]Facts, map[string]Facts) {
	queue := map[string]Facts{
		"STORY": {
			Type: "story", Status: "claimed",
			Children: []string{"CHILD", "STALE-CHILD"},
		},
		"ROOT-B": {
			Type: "story", Status: "claimed",
			Children: []string{"B"},
		},
		"CHILD": {
			Type: "task", Status: "open", Parent: "STORY", Title: "child",
			AssignedWorker: "ada", Priority: "low",
		},
		"OTHER": {
			Type: "task", Status: "open", Title: "other",
			AssignedWorker: "bea", Priority: "low",
		},
		"B": {
			Type: "task", Status: "open", Parent: "ROOT-B", Title: "bee",
			AssignedWorker: "bea", Priority: "critical",
		},
		"BLOCKED": {
			Type: "task", Status: "open", Title: "blocked",
			BlockedBy: []string{"CHILD"},
		},
		"STALE-CHILD": {
			Type: "task", Status: "claimed", Parent: "STORY",
			AssignedWorker: "ada", ClaimStale: true, ClaimedBy: "someone",
		},
		"STALE-OTHER": {
			Type: "task", Status: "claimed",
			AssignedWorker: "bea", ClaimStale: true, ClaimedBy: "ada",
		},
	}
	claims := map[string]Facts{
		"STALE-CHILD": {Status: "claimed", ClaimStale: true, AssignedWorker: "ada", ClaimedBy: "someone", Title: "stale child"},
		"STALE-OTHER": {Status: "claimed", ClaimStale: true, AssignedWorker: "bea", ClaimedBy: "ada", Title: "stale other"},
		"CHILD":       {Status: "open", AssignedWorker: "ada"},
		"OTHER":       {Status: "open", AssignedWorker: "bea"},
		"B":           {Status: "open", AssignedWorker: "bea"},
	}
	return queue, claims
}

func staleClaim(assigned, claimedBy string) Facts {
	return Facts{
		Status:         "claimed",
		ClaimStale:     true,
		AssignedWorker: assigned,
		ClaimedBy:      claimedBy,
	}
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
