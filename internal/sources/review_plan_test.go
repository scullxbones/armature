package sources

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPlanStaleReview_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	cacheErr := errors.New("unreadable")
	stopped, err := planStaleReview([]verifyResult{
		{ID: "later", Status: verifyChanged, Stored: "aaaaaaaa", Current: "bbbbbbbb"},
		{ID: "bad", Status: verifyError, Error: cacheErr},
		{ID: "after", Status: verifyError, Error: errors.New("second")},
	}, nil)
	require.ErrorIs(t, err, cacheErr)
	require.EqualError(t, err, "read cache for bad: unreadable")
	require.Zero(t, stopped)
	require.Empty(t, changeSummary(verifyResult{Status: verifyOK}))

	cites := []cite{
		{ID: "B", Title: "Second", Sources: []string{"src-b", "src-b"}},
		{ID: "A", Title: "First", Sources: []string{"src-a", "src-b"}},
		{ID: "C", Title: "Unrelated", Sources: nil},
		{ID: "D", Title: "Elsewhere", Sources: []string{"other"}},
	}
	plan, err := planStaleReview([]verifyResult{
		{ID: "src-b", Status: verifyStale, Stored: "stale-fp"},
		{ID: "ok", Status: verifyOK, Stored: "same", Current: "same"},
		{ID: "src-a", Status: verifyChanged, Stored: "123456789", Current: "abcdefghi"},
		{ID: "src-m", Status: verifyMissing, Stored: "short"},
		{ID: "weird", Status: verifyStatus("NOPE")},
	}, cites)
	require.NoError(t, err)
	require.Empty(t, plan.Message)
	require.Equal(t, []reviewItem{
		{
			SourceID: "src-a",
			Summary:  "fingerprint changed (stored: 12345678, current: abcdefgh)",
			Issues:   []cited{{ID: "A", Title: "First"}},
		},
		{
			SourceID: "src-b",
			Summary:  "last sync failed; cached content may be stale",
			Issues: []cited{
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

	empty, err := planStaleReview(nil, cites)
	require.NoError(t, err)
	require.Equal(t, "No stale sources detected.", empty.Message)
	require.Nil(t, empty.Items)

	fresh, err := planStaleReview([]verifyResult{
		{ID: "ok", Status: verifyOK, Stored: "abc", Current: "abc"},
	}, nil)
	require.NoError(t, err)
	require.Equal(t, "No stale sources detected.", fresh.Message)
	require.Nil(t, fresh.Items)

	short, err := planStaleReview([]verifyResult{
		{ID: "src-s", Status: verifyChanged, Stored: "abc", Current: "12345678"},
	}, nil)
	require.NoError(t, err)
	require.Equal(t, "fingerprint changed (stored: abc, current: 12345678)", short.Items[0].Summary)
}

func TestPlanReviewNotes_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	items := []reviewItem{
		{
			SourceID: "src-a",
			Summary:  "no cache found",
			Issues: []cited{
				{ID: "Z", Title: "Last"},
				{ID: "M", Title: "Mid"},
			},
		},
		{SourceID: "src-skip", Summary: "skipped", Issues: []cited{{ID: "S", Title: "Skip"}}},
		{SourceID: "src-b", Summary: "last sync failed; cached content may be stale", Issues: []cited{{ID: "A", Title: "First"}}},
		{SourceID: "src-empty", Summary: "fingerprint changed (stored: a, current: b)"},
	}
	notes := planReviewNotes(items, []int{1, 0, 2, 3}, "worker-1", 1_700_000_000)
	require.Equal(t, []note{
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

	require.Nil(t, planReviewNotes(nil, nil, "worker-1", 1))
	require.Nil(t, planReviewNotes(items[:1], []int{3}, "worker-1", 1))
}

func TestReviewCompleteLine_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	require.Equal(t, "Stale review complete. Confirmed: 0/2", ReviewCompleteLine(0, 2))
	require.Equal(t, "Stale review complete. Confirmed: 1/1", ReviewCompleteLine(1, 1))
}
