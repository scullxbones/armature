package harness_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAmendUpdatesFieldsAndRejectsBadInput_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	applyPlan(t, h, []map[string]any{taskIssue("THIN-AMEND", "amend.go")})

	missing := armHuman(h, h.WorkDir, "amend", "--dod", "x")
	requireFail(t, missing)
	require.Equal(t, "Error [AMEND-1]: issue ID is required (via --issue flag or positional argument)\nTry: arm list\nTry: arm show\n", missing.Stdout)

	none := armHuman(h, h.WorkDir, "amend", "THIN-AMEND")
	requireFail(t, none)
	require.Equal(t,
		"Error [AMEND-1]: at least one of --type, --scope, --context-file, "+
			"--clear-context-files, --acceptance, --dod must be provided\nTry: arm doctor\n",
		none.Stdout)

	badType := armHuman(h, h.WorkDir, "amend", "THIN-AMEND", "--type", "nonsense")
	requireFail(t, badType)
	require.Equal(t, "Error [AMEND-1]: invalid type \"nonsense\": valid types are epic, story, feature, task, bug\nTry: arm doctor\n", badType.Stdout)
	require.Equal(t, "task", showField(t, h, h.WorkDir, "THIN-AMEND", "type"))

	both := armHuman(h, h.WorkDir, "amend", "--issue", "THIN-AMEND", "--clear-context-files", "--context-file", "docs/x.md")
	requireFail(t, both)
	require.Equal(t, "Error [AMEND-1]: cannot use --clear-context-files and --context-file together\nTry: arm doctor\n", both.Stdout)

	badJSON := armHuman(h, h.WorkDir, "amend", "THIN-AMEND", "--acceptance", "{")
	requireFail(t, badJSON)
	require.Equal(t, "Error [AMEND-1]: invalid --acceptance JSON: unexpected end of JSON input\nTry: arm doctor\n", badJSON.Stdout)

	human := armHuman(h, h.WorkDir, "amend", "THIN-AMEND", "--dod", "amended done")
	requireOK(t, human)
	require.Equal(t, "Amended THIN-AMEND\n", human.Stdout)

	typed := armFormat(h, h.WorkDir, "json", "amend", "--issue", "THIN-AMEND", "--type", "story")
	requireOK(t, typed)
	require.Equal(t, "{\"issue\":\"THIN-AMEND\",\"status\":\"amended\"}\n", typed.Stdout)
	require.Equal(t, "story", showField(t, h, h.WorkDir, "THIN-AMEND", "type"))

	scoped := armHuman(h, h.WorkDir, "amend", "THIN-AMEND", "--scope", "only.go")
	requireOK(t, scoped)
	require.Equal(t, "Amended THIN-AMEND\n", scoped.Stdout)
	require.Equal(t, "only.go", showField(t, h, h.WorkDir, "THIN-AMEND", "scope"))

	accepted := armHuman(h, h.WorkDir, "amend", "THIN-AMEND", "--acceptance", `[{"type":"manual"}]`)
	requireOK(t, accepted)
	shown := armFormat(h, h.WorkDir, "json", "show", "--issue", "THIN-AMEND")
	requireOK(t, shown)
	requireText(t, shown, `"definition_of_done":"amended done"`)
	requireText(t, shown, `"type":"manual"`)
	requireText(t, shown, `"scope":["only.go"]`)

	replaced := armHuman(h, h.WorkDir, "amend", "THIN-AMEND", "--context-file", "docs/replaced.md", "--context-file", "docs/extra.md")
	requireOK(t, replaced)
	requireOK(t, armHuman(h, h.WorkDir, "materialize"))
	issuePath := issueJSON(t, h.WorkDir, "THIN-AMEND")
	body, err := os.ReadFile(issuePath)
	require.NoError(t, err)
	require.Contains(t, string(body), "docs/replaced.md")
	require.Contains(t, string(body), "docs/extra.md")

	cleared := armHuman(h, h.WorkDir, "amend", "THIN-AMEND", "--clear-context-files")
	requireOK(t, cleared)
	require.Equal(t, "Amended THIN-AMEND\n", cleared.Stdout)
	requireOK(t, armHuman(h, h.WorkDir, "materialize"))
	body, err = os.ReadFile(issuePath)
	require.NoError(t, err)
	require.NotContains(t, string(body), "docs/replaced.md")
	require.NotContains(t, string(body), "context_files")
}

func TestAmendTypeBeforeWorkerInit_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := freshRepo(t)
	requireOK(t, armHuman(h, h.WorkDir, "bootstrap"))
	gitOK(t, h.WorkDir, "config", "--worktree", "--unset", "armature.worker-id")

	badType := armHuman(h, h.WorkDir, "amend", "THIN-AMEND", "--type", "nonsense")
	requireFail(t, badType)
	require.Equal(t, "Error [AMEND-1]: invalid type \"nonsense\": valid types are epic, story, feature, task, bug\nTry: arm doctor\n", badType.Stdout)
	require.NotContains(t, badType.Combined(), "worker not initialized")

	noWorker := armHuman(h, h.WorkDir, "amend", "THIN-AMEND", "--dod", "later")
	requireFail(t, noWorker)
	require.Equal(t, "Error [AMEND-1]: worker not initialized: WORKER-ID-MISSING\nTry: arm bootstrap\nTry: arm worker-init\n", noWorker.Stdout)
}

func issueJSON(t *testing.T, root, id string) string {
	t.Helper()
	var found string
	err := filepath.WalkDir(filepath.Join(root, ".armature"), func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.Name() == id+".json" {
			found = path
		}
		return nil
	})
	require.NoError(t, err)
	require.NotEmpty(t, found, "materialized %s.json", id)
	return found
}
