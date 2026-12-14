package sources

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPlanStaleReview_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	cacheErr := errors.New("unreadable")
	stopped, err := PlanStaleReview([]verifyResult{
		{ID: "later", Status: VerifyChanged, Stored: "aaaaaaaa", Current: "bbbbbbbb"},
		{ID: "bad", Status: VerifyError, Error: cacheErr},
		{ID: "after", Status: VerifyError, Error: errors.New("second")},
	}, nil)
	require.ErrorIs(t, err, cacheErr)
	require.EqualError(t, err, "read cache for bad: unreadable")
	require.Zero(t, stopped)
	require.Empty(t, changeSummary(verifyResult{Status: VerifyOK}))

	cites := []Cite{
		{ID: "B", Title: "Second", Sources: []string{"src-b", "src-b"}},
		{ID: "A", Title: "First", Sources: []string{"src-a", "src-b"}},
		{ID: "C", Title: "Unrelated", Sources: nil},
		{ID: "D", Title: "Elsewhere", Sources: []string{"other"}},
	}
	plan, err := PlanStaleReview([]verifyResult{
		{ID: "src-b", Status: VerifyStale, Stored: "stale-fp"},
		{ID: "ok", Status: VerifyOK, Stored: "same", Current: "same"},
		{ID: "src-a", Status: VerifyChanged, Stored: "123456789", Current: "abcdefghi"},
		{ID: "src-m", Status: VerifyMissing, Stored: "short"},
		{ID: "weird", Status: verifyStatus("NOPE")},
	}, cites)
	require.NoError(t, err)
	require.Empty(t, plan.Message)
	require.Equal(t, []ReviewItem{
		{
			SourceID: "src-a",
			Summary:  "fingerprint changed (stored: 12345678, current: abcdefgh)",
			Issues:   []Cited{{ID: "A", Title: "First"}},
		},
		{
			SourceID: "src-b",
			Summary:  "last sync failed; cached content may be stale",
			Issues: []Cited{
				{ID: "A", Title: "First"},
				{ID: "B", Title: "Second"},
			},
		},
		{
			SourceID: "src-m",
			Summary:  "no cache found",
			Issues:   nil,
		},
	}, plan.Items)

	empty, err := PlanStaleReview(nil, cites)
	require.NoError(t, err)
	require.Equal(t, "No stale sources detected.", empty.Message)
	require.Nil(t, empty.Items)

	fresh, err := PlanStaleReview([]verifyResult{
		{ID: "ok", Status: VerifyOK, Stored: "abc", Current: "abc"},
	}, nil)
	require.NoError(t, err)
	require.Equal(t, "No stale sources detected.", fresh.Message)
	require.Nil(t, fresh.Items)

	short, err := PlanStaleReview([]verifyResult{
		{ID: "src-s", Status: VerifyChanged, Stored: "abc", Current: "12345678"},
	}, nil)
	require.NoError(t, err)
	require.Equal(t, "fingerprint changed (stored: abc, current: 12345678)", short.Items[0].Summary)
}

func TestPlanReviewNotes_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	items := []ReviewItem{
		{
			SourceID: "src-a",
			Summary:  "no cache found",
			Issues: []Cited{
				{ID: "Z", Title: "Last"},
				{ID: "M", Title: "Mid"},
			},
		},
		{SourceID: "src-skip", Summary: "skipped", Issues: []Cited{{ID: "S", Title: "Skip"}}},
		{SourceID: "src-b", Summary: "last sync failed; cached content may be stale", Issues: []Cited{{ID: "A", Title: "First"}}},
		{SourceID: "src-empty", Summary: "fingerprint changed (stored: a, current: b)"},
	}
	notes := PlanReviewNotes(items, []int{1, 0, 2, 3}, "worker-1", 1_700_000_000)
	require.Equal(t, []Note{
		{
			IssueID:   "Z",
			Message:   "stale-review: source src-a confirmed — no cache found",
			Timestamp: 1_700_000_000,
			WorkerID:  "worker-1",
		},
		{
			IssueID:   "M",
			Message:   "stale-review: source src-a confirmed — no cache found",
			Timestamp: 1_700_000_000,
			WorkerID:  "worker-1",
		},
		{
			IssueID:   "A",
			Message:   "stale-review: source src-b flagged — last sync failed; cached content may be stale",
			Timestamp: 1_700_000_000,
			WorkerID:  "worker-1",
		},
	}, notes)

	require.Nil(t, PlanReviewNotes(nil, nil, "worker-1", 1))
	require.Nil(t, PlanReviewNotes(items[:1], []int{3}, "worker-1", 1))
}

func TestReviewCompleteLine_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	require.Equal(t, "Stale review complete. Confirmed: 0/2", ReviewCompleteLine(0, 2))
	require.Equal(t, "Stale review complete. Confirmed: 1/1", ReviewCompleteLine(1, 1))
}
