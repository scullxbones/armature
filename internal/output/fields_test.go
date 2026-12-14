package output

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestExtractIssueFieldsScalars_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	issue := IssueFacts{
		ID:             "T1",
		Title:          "Title",
		Type:           "task",
		Status:         "open",
		Parent:         "S1",
		Outcome:        "Fixed the bug",
		Priority:       "high",
		Scope:          []string{"a.go", "b.go"},
		AssignedWorker: "ada",
		ClaimedBy:      "grace",
	}

	got := issueFields(issue, "id,title,type,status,parent,outcome,priority,scope,assigned_worker,claimed_by")
	require.Equal(t, []string{
		"T1", "Title", "task", "open", "S1", "Fixed the bug", "high", "a.go,b.go", "ada", "grace",
	}, got)

	spaced := issueFields(issue, " status , title ")
	require.Equal(t, []string{"open", "Title"}, spaced)
	require.Equal(t, []string{""}, issueFields(issue, ""))
	require.Equal(t, []string{""}, issueFields(IssueFacts{}, "scope"))
}

func TestExtractIssueFieldsUnknown_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	issue := IssueFacts{Status: "open", Title: "Title"}

	require.Equal(t, []string{""}, issueFields(issue, "unknown"))
	require.Equal(t, []string{"open", "", "Title"}, issueFields(issue, "status,unknown,title"))
	require.Equal(t, []string{"", ""}, issueFields(issue, ","))
}

func TestExtractIssueFieldsListsAndDerived_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	issue := IssueFacts{
		BlockedBy:         []string{`say "hi"`},
		Blocks:            []string{"C1", "C2"},
		Branch:            "task/T1",
		Base:              "aaa",
		Tip:               "bbb",
		PR:                "7",
		IntegrationBranch: "main",
		TargetSHA:         "ccc",
		CombinedPatchID:   "ddd",
		MatchedCommit:     "eee",
		Derived:           true,
	}

	got := issueFields(issue, "blocked_by,blocks,branch,base,tip,pr,integration_branch,target_sha,combined_patch_id,matched_commit,derived")
	require.Equal(t, []string{
		`["say \"hi\""]`,
		`["C1","C2"]`,
		"task/T1", "aaa", "bbb", "7", "main", "ccc", "ddd", "eee", "true",
	}, got)

	absent := issueFields(IssueFacts{}, "blocked_by,blocks,derived")
	require.Equal(t, []string{"[]", "[]", ""}, absent)

	empty := issueFields(IssueFacts{BlockedBy: []string{}, Blocks: []string{}}, "blocked_by,blocks")
	require.Equal(t, []string{"[]", "[]"}, empty)
}

func TestRenderIssueWritesFieldLines_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	var buf bytes.Buffer
	require.NoError(t, RenderIssue(&buf, IssueFacts{ID: "T1", Status: "open", Title: "Title"}, "status,title"))
	require.Equal(t, "open\nTitle\n", buf.String())
}
