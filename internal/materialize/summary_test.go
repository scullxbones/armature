package materialize

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"github.com/scullxbones/armature/internal/traceability"
	"github.com/stretchr/testify/require"
)

func TestSummarizeEmpty_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	cov := traceability.Coverage{}
	var buf bytes.Buffer

	err := Summarize(&buf, nil, cov, "", true, false, false, nil, nil)
	require.NoError(t, err)
	require.Equal(t, "No draft nodes found.\n", buf.String())

	buf.Reset()
	err = Summarize(&buf, NewState(), cov, "missing", true, false, true, nil, nil)
	require.NoError(t, err)
	require.Equal(t, emptySummaryJSON(true), buf.String())

	buf.Reset()
	err = Summarize(&buf, NewState(), cov, "", false, true, false, nil, nil)
	require.NoError(t, err)
	require.Equal(t, emptySummaryJSON(false), buf.String())
}

func TestSummarizeBatchListsSortedDrafts_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	state := draftState()
	var buf bytes.Buffer
	err := Summarize(&buf, state, traceability.Coverage{}, "", false, true, true, nil, nil)
	require.NoError(t, err)
	require.Equal(t, `{
  "approve_all": false,
  "count": 3,
  "pending_dag_confirmation": [
    {
      "issue_id": "a",
      "title": "Alpha",
      "status": "open"
    },
    {
      "issue_id": "b",
      "title": "Beta",
      "status": "open"
    },
    {
      "issue_id": "c",
      "title": "Child",
      "status": "claimed"
    }
  ]
}
`, buf.String())
}

func TestSummarizeSubtreeAndDuplicates_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	state := NewState()
	state.Issues["root"] = &Issue{
		ID: "root", Title: "Root", Status: "open",
		Provenance: Provenance{Confidence: traceability.ConfidenceDraft},
		Children:   []string{"child-1", "child-2", "child-1", "missing"},
	}
	state.Issues["child-1"] = &Issue{
		ID: "child-1", Title: "One", Status: "open",
		Provenance: Provenance{Confidence: traceability.ConfidenceDraft},
	}
	state.Issues["child-2"] = &Issue{
		ID: "child-2", Title: "Verified", Status: "open",
		Provenance: Provenance{Confidence: traceability.ConfidenceVerified},
		Children:   []string{"leaf"},
	}
	state.Issues["leaf"] = &Issue{
		ID: "leaf", Title: "Leaf", Status: "open",
		Provenance: Provenance{Confidence: traceability.ConfidenceDraft},
	}
	state.Issues["outside"] = &Issue{
		ID: "outside", Title: "Out", Status: "open",
		Provenance: Provenance{Confidence: traceability.ConfidenceDraft},
	}

	var buf bytes.Buffer
	err := Summarize(&buf, state, traceability.Coverage{}, "root", false, false, true, nil, nil)
	require.NoError(t, err)
	require.Equal(t, `{
  "approve_all": false,
  "count": 4,
  "pending_dag_confirmation": [
    {
      "issue_id": "child-1",
      "title": "One",
      "status": "open"
    },
    {
      "issue_id": "child-1",
      "title": "One",
      "status": "open"
    },
    {
      "issue_id": "leaf",
      "title": "Leaf",
      "status": "open"
    },
    {
      "issue_id": "root",
      "title": "Root",
      "status": "open"
    }
  ]
}
`, buf.String())

	buf.Reset()
	err = Summarize(&buf, state, traceability.Coverage{}, "gone", false, true, false, nil, nil)
	require.NoError(t, err)
	require.Equal(t, emptySummaryJSON(false), buf.String())
}

func TestSummarizeApproveAllBeforeJSON_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	state := draftState()
	cov := traceability.Coverage{CoveragePct: 75, CitedNodes: 3, TotalNodes: 4}
	var buf bytes.Buffer
	var gotIDs []string
	var body string
	when := time.Date(2020, 1, 2, 3, 4, 5, 0, time.FixedZone("X", 3600))
	signOff := func(ids []string, artifact func(time.Time) string) {
		require.Empty(t, buf.String())
		gotIDs = append([]string(nil), ids...)
		body = artifact(when)
	}

	err := Summarize(&buf, state, cov, "", true, false, true, nil, signOff)
	require.NoError(t, err)
	require.Equal(t, []string{"a", "b", "c"}, gotIDs)
	require.Contains(t, buf.String(), `"approve_all": true`)
	require.Contains(t, buf.String(), `"count": 3`)
	require.Equal(t, summaryFixture(when.UTC()), body)
}

func TestSummarizeInteractive_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	state := draftState()
	cov := traceability.Coverage{
		CoveragePct:  12.5,
		CitedNodes:   1,
		TotalNodes:   8,
		Uncited:      []string{"a"},
		DraftUncited: []string{"b"},
	}

	var buf bytes.Buffer
	var saw []bool
	err := Summarize(&buf, state, cov, "", true, false, false,
		func(drafts []*Issue, cited []bool) ([]string, bool, error) {
			require.Equal(t, []string{"a", "b", "c"}, draftIDs(drafts))
			require.Contains(t, buf.String(), "Traceability: 12.5% (1/8 nodes cited)\n\n")
			saw = append([]bool(nil), cited...)
			return nil, false, nil
		}, nil)
	require.NoError(t, err)
	require.Equal(t, []bool{false, false, true}, saw)
	require.Equal(t, "Traceability: 12.5% (1/8 nodes cited)\n\n", buf.String())

	buf.Reset()
	var signed []string
	var body string
	when := time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC)
	err = Summarize(&buf, state, cov, "", false, false, false,
		func(drafts []*Issue, cited []bool) ([]string, bool, error) {
			require.Equal(t, []bool{false, false, true}, cited)
			return []string{"b", "a"}, true, nil
		},
		func(ids []string, artifact func(time.Time) string) {
			signed = append([]string(nil), ids...)
			body = artifact(when)
		})
	require.NoError(t, err)
	require.Equal(t, []string{"b", "a"}, signed)
	require.Contains(t, body, "| b | Beta | approved |")
	require.Contains(t, body, "| a | Alpha | approved |")
	require.Contains(t, body, "| c | Child | skipped/rejected |")
	require.Contains(t, body, "**Date:** 2024-05-06T07:08:09Z")
	require.Contains(t, body, "**Traceability:** 12.5% (1/8 cited)")

	buf.Reset()
	boom := errors.New("tui failed")
	err = Summarize(&buf, state, cov, "", false, false, false,
		func([]*Issue, []bool) ([]string, bool, error) {
			return []string{"a"}, true, boom
		},
		func([]string, func(time.Time) string) {
			t.Fatal("sign-off after a review error")
		})
	require.ErrorIs(t, err, boom)
}

func TestSummarizeArtifactRows_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	reviewed := []*Issue{
		{ID: "T-001", Title: "First issue"},
		{ID: "T-002", Title: "Second issue"},
	}
	cov := traceability.Coverage{CoveragePct: 75.0, CitedNodes: 3, TotalNodes: 4}
	when := time.Date(2020, 1, 2, 3, 4, 5, 0, time.UTC)
	require.Equal(t, ""+
		"# DAG Summary Review\n\n"+
		"**Date:** 2020-01-02T03:04:05Z\n\n"+
		"**Traceability:** 75.0% (3/4 cited)\n\n"+
		"## Review Results\n\n"+
		"| ID | Title | Status |\n"+
		"|---|---|---|\n"+
		"| T-001 | First issue | approved |\n"+
		"| T-002 | Second issue | skipped/rejected |\n",
		summaryMarkdown(reviewed, []string{"T-001"}, cov, when))
}

func draftState() *State {
	state := NewState()
	state.Issues["b"] = &Issue{
		ID: "b", Title: "Beta", Status: "open",
		Provenance: Provenance{Confidence: traceability.ConfidenceDraft},
	}
	state.Issues["a"] = &Issue{
		ID: "a", Title: "Alpha", Status: "open",
		Provenance: Provenance{Confidence: traceability.ConfidenceDraft},
		Children:   []string{"c"},
	}
	state.Issues["c"] = &Issue{
		ID: "c", Title: "Child", Status: "claimed",
		Provenance: Provenance{Confidence: traceability.ConfidenceDraft},
	}
	state.Issues["v"] = &Issue{
		ID: "v", Title: "Verified", Status: "open",
		Provenance: Provenance{Confidence: traceability.ConfidenceVerified},
	}
	return state
}

func emptySummaryJSON(approveAll bool) string {
	if approveAll {
		return "{\n  \"approve_all\": true,\n  \"count\": 0,\n  \"pending_dag_confirmation\": []\n}\n"
	}
	return "{\n  \"approve_all\": false,\n  \"count\": 0,\n  \"pending_dag_confirmation\": []\n}\n"
}

func summaryFixture(when time.Time) string {
	return "# DAG Summary Review\n\n" +
		"**Date:** " + when.Format("2006-01-02T15:04:05Z") + "\n\n" +
		"**Traceability:** 75.0% (3/4 cited)\n\n" +
		"## Review Results\n\n" +
		"| ID | Title | Status |\n" +
		"|---|---|---|\n" +
		"| a | Alpha | approved |\n" +
		"| b | Beta | approved |\n" +
		"| c | Child | approved |\n"
}
