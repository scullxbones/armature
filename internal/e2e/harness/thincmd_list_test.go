package harness_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestListFiltersSortAndRejectsBadRef_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)

	empty := armFormat(h, h.WorkDir, "json", "list")
	requireOK(t, empty)
	emptyEnv := decodeListEnv(t, empty.Stdout)
	require.Equal(t, 0, emptyEnv.Count)
	require.Empty(t, emptyEnv.Issues)
	require.Equal(t, []string{
		"no issues in the repository",
		"arm show <id> for outcome, scope, and acceptance",
	}, emptyEnv.Help)
	_, hasGroups := emptyEnv.raw["groups"]
	require.False(t, hasGroups, "ungrouped list must not carry groups")

	story := taskIssue("THIN-LIST-STORY", "story.go")
	story["type"] = "story"
	story["title"] = "list story"
	taskA := taskIssue("THIN-LIST-A", "a.go")
	taskA["title"] = "alpha task"
	taskA["parent"] = "THIN-LIST-STORY"
	taskB := taskIssue("THIN-LIST-B", "b.go")
	taskB["title"] = "beta task"
	taskB["parent"] = "THIN-LIST-STORY"
	applyVerified(t, h, []map[string]any{story, taskA, taskB})

	all := armFormat(h, h.WorkDir, "json", "list")
	requireOK(t, all)
	allEnv := decodeListEnv(t, all.Stdout)
	require.Equal(t, 3, allEnv.Count)
	require.Equal(t, []string{"THIN-LIST-A", "THIN-LIST-B", "THIN-LIST-STORY"}, allEnv.ids())
	require.Equal(t, []string{"arm show <id> for outcome, scope, and acceptance"}, allEnv.Help)
	require.Equal(t, "task", allEnv.Issues[0].Type)
	require.Equal(t, "open", allEnv.Issues[0].Status)
	require.Equal(t, "alpha task", allEnv.Issues[0].Title)

	tasks := armFormat(h, h.WorkDir, "json", "list", "--type", "task")
	requireOK(t, tasks)
	require.Equal(t, []string{"THIN-LIST-A", "THIN-LIST-B"}, decodeListEnv(t, tasks.Stdout).ids())

	stories := armFormat(h, h.WorkDir, "json", "list", "--type", "story")
	requireOK(t, stories)
	require.Equal(t, []string{"THIN-LIST-STORY"}, decodeListEnv(t, stories.Stdout).ids())

	children := armFormat(h, h.WorkDir, "json", "list", "--parent", "THIN-LIST-STORY")
	requireOK(t, children)
	require.Equal(t, []string{"THIN-LIST-A", "THIN-LIST-B"}, decodeListEnv(t, children.Stdout).ids())

	open := armFormat(h, h.WorkDir, "json", "list", "--status", "open")
	requireOK(t, open)
	require.Equal(t, []string{"THIN-LIST-A", "THIN-LIST-B", "THIN-LIST-STORY"}, decodeListEnv(t, open.Stdout).ids())

	none := armFormat(h, h.WorkDir, "json", "list", "--status", "merged")
	requireOK(t, none)
	noneEnv := decodeListEnv(t, none.Stdout)
	require.Equal(t, 0, noneEnv.Count)
	require.Empty(t, noneEnv.Issues)
	require.Equal(t, []string{
		"no issues match the filter",
		"arm show <id> for outcome, scope, and acceptance",
	}, noneEnv.Help)

	human := armHuman(h, h.WorkDir, "list")
	requireOK(t, human)
	require.Less(t, strings.Index(human.Stdout, "THIN-LIST-A"), strings.Index(human.Stdout, "THIN-LIST-B"))
	require.Less(t, strings.Index(human.Stdout, "THIN-LIST-B"), strings.Index(human.Stdout, "THIN-LIST-STORY"))
	require.Contains(t, human.Stdout, "alpha task")
	require.NotContains(t, human.Stdout, `"count"`)

	board := armHuman(h, h.WorkDir, "list", "--parent", "THIN-LIST-STORY")
	requireOK(t, board)
	require.Contains(t, board.Stdout, "CLAIMED")
	require.Contains(t, board.Stdout, "OUTCOME")
	require.NotContains(t, board.Stdout, "THIN-LIST-STORY")
	require.Less(t, strings.Index(board.Stdout, "THIN-LIST-A"), strings.Index(board.Stdout, "THIN-LIST-B"))

	grouped := armFormat(h, h.WorkDir, "json", "list", "--group")
	requireOK(t, grouped)
	groupedEnv := decodeListEnv(t, grouped.Stdout)
	require.Equal(t, []string{"THIN-LIST-A", "THIN-LIST-B", "THIN-LIST-STORY"}, groupedEnv.ids())
	require.NotEmpty(t, groupedEnv.Groups)
	require.Equal(t, "open", groupedEnv.Groups[0].Status)
	require.Equal(t, []string{"THIN-LIST-A", "THIN-LIST-B", "THIN-LIST-STORY"}, groupedEnv.Groups[0].IDs)

	claimWorktree(t, h, "THIN-LIST-A")
	inProgress := armHuman(h, h.WorkDir, "transition", "THIN-LIST-A", "--to", "in-progress")
	requireOK(t, inProgress)
	inProgressList := armFormat(h, h.WorkDir, "json", "list", "--status", "in-progress")
	requireOK(t, inProgressList)
	require.Equal(t, []string{"THIN-LIST-A", "THIN-LIST-STORY"}, decodeListEnv(t, inProgressList.Stdout).ids())

	claimWorktree(t, h, "THIN-LIST-B")
	cancelled := armHuman(h, h.WorkDir, "transition", "THIN-LIST-B", "--to", "cancelled")
	requireOK(t, cancelled)
	terminal := armFormat(h, h.WorkDir, "json", "list", "--terminal")
	requireOK(t, terminal)
	require.Equal(t, []string{"THIN-LIST-B"}, decodeListEnv(t, terminal.Stdout).ids())
	stillOpen := armFormat(h, h.WorkDir, "json", "list", "--status", "open")
	requireOK(t, stillOpen)
	require.Empty(t, decodeListEnv(t, stillOpen.Stdout).ids())

	humanGroup := armHuman(h, h.WorkDir, "list", "--group")
	requireOK(t, humanGroup)
	require.Less(t, strings.Index(humanGroup.Stdout, "=== in-progress ==="), strings.Index(humanGroup.Stdout, "=== cancelled ==="))
	require.NotContains(t, humanGroup.Stdout, "=== open ===")

	const hostURL = "https://github.com/scullxbones/armature/issues/560"
	const messyURL = "https://GitHub.com/Scullxbones/Armature/issues/0560?utm=1#frag"
	named := armHuman(h, h.WorkDir, "ref", "THIN-LIST-A", hostURL, "--role", "engineering")
	requireOK(t, named)
	byRef := armFormat(h, h.WorkDir, "json", "list", "--external-ref", hostURL)
	requireOK(t, byRef)
	require.Equal(t, []string{"THIN-LIST-A"}, decodeListEnv(t, byRef.Stdout).ids())
	byMessy := armFormat(h, h.WorkDir, "json", "list", "--external-ref", messyURL)
	requireOK(t, byMessy)
	require.Equal(t, []string{"THIN-LIST-A"}, decodeListEnv(t, byMessy.Stdout).ids())
	otherRef := armFormat(h, h.WorkDir, "json", "list", "--external-ref", "https://github.com/scullxbones/armature/issues/999")
	requireOK(t, otherRef)
	otherEnv := decodeListEnv(t, otherRef.Stdout)
	require.Equal(t, 0, otherEnv.Count)
	require.Equal(t, "no issues match the filter", otherEnv.Help[0])

	humanRef := armHuman(h, h.WorkDir, "list", "--external-ref", hostURL)
	requireOK(t, humanRef)
	require.Contains(t, humanRef.Stdout, "THIN-LIST-A")
	require.Contains(t, humanRef.Stdout, hostURL)
	require.Contains(t, humanRef.Stdout, "role=engineering")
	require.Contains(t, humanRef.Stdout, "current")
	require.NotContains(t, humanRef.Stdout, "THIN-LIST-B")
	require.NotContains(t, humanRef.Stdout, "THIN-LIST-STORY")

	bad := armHuman(h, h.WorkDir, "list", "--external-ref", "https://linear.app/team/issue/ABC-1")
	requireExit(t, bad, 1)
	requireText(t, bad, "parse --external-ref: invalid GitHub issue URL")
	require.NotContains(t, bad.Stdout, "THIN-LIST-A")
}

type listEnv struct {
	Count  int         `json:"count"`
	Issues []listIssue `json:"issues"`
	Help   []string    `json:"help"`
	Groups []listGroup `json:"groups"`
	raw    map[string]json.RawMessage
}

type listIssue struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Status string `json:"status"`
	Title  string `json:"title"`
}

type listGroup struct {
	Status string   `json:"status"`
	IDs    []string `json:"ids"`
}

func (e listEnv) ids() []string {
	out := make([]string, 0, len(e.Issues))
	for _, issue := range e.Issues {
		out = append(out, issue.ID)
	}
	return out
}

func decodeListEnv(t *testing.T, stdout string) listEnv {
	t.Helper()
	raw := strings.TrimSpace(stdout)
	require.True(t, json.Valid([]byte(raw)), "stdout must be one JSON value, got %q", stdout)
	var env listEnv
	require.NoError(t, json.Unmarshal([]byte(raw), &env))
	require.NoError(t, json.Unmarshal([]byte(raw), &env.raw))
	require.Equal(t, len(env.Issues), env.Count)
	return env
}
