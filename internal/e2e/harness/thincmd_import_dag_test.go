package harness_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestImportRejectsBadFilesAndDryRunWritesNothing_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)

	missing := armHuman(h, h.WorkDir, "import", filepath.Join(h.TempDir, "missing.csv"))
	requireFail(t, missing)
	requireText(t, missing, "read file:")

	txt := filepath.Join(h.TempDir, "notes.txt")
	require.NoError(t, os.WriteFile(txt, []byte("hello"), 0o600))
	badExt := armHuman(h, h.WorkDir, "import", txt)
	requireFail(t, badExt)
	requireText(t, badExt, `unsupported file extension ".txt"`)

	badCSV := filepath.Join(h.TempDir, "bad.csv")
	require.NoError(t, os.WriteFile(badCSV, []byte("id,title\n\"unterminated,x\n"), 0o600))
	parsed := armHuman(h, h.WorkDir, "import", badCSV)
	requireFail(t, parsed)
	requireText(t, parsed, "parse file:")

	badType := filepath.Join(h.TempDir, "type.csv")
	require.NoError(t, os.WriteFile(badType, []byte("id,title,type\nTHIN-TYPE,Title,nope\n"), 0o600))
	typed := armHuman(h, h.WorkDir, "import", badType)
	requireFail(t, typed)
	requireText(t, typed, `invalid type "nope"`)

	okCSV := filepath.Join(h.TempDir, "ok.csv")
	require.NoError(t, os.WriteFile(okCSV, []byte("id,title,type,scope\nTHIN-IMP,Imported title,story,imp.go\n"), 0o600))
	dry := armHuman(h, h.WorkDir, "import", "--dry-run", okCSV)
	requireOK(t, dry)
	requireText(t, dry, "dry-run: would import 1 items")
	unknown := armHuman(h, h.WorkDir, "show", "THIN-IMP")
	requireFail(t, unknown)
	requireText(t, unknown, "not found")

	jsonDry := armFormat(h, h.WorkDir, "json", "import", "--dry-run", okCSV)
	requireOK(t, jsonDry)
	requireText(t, jsonDry, `"dry_run":true`)
	requireText(t, jsonDry, "THIN-IMP")
}

func TestImportWritesIssue_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	okCSV := filepath.Join(h.TempDir, "ok.csv")
	require.NoError(t, os.WriteFile(okCSV, []byte("id,title,type,scope\nTHIN-IMP2,Imported title,story,imp.go\n"), 0o600))

	res := armHuman(h, h.WorkDir, "import", okCSV)
	requireOK(t, res)
	requireText(t, res, "imported 1 items")
	require.Equal(t, "Imported title", showField(t, h, h.WorkDir, "THIN-IMP2", "title"))
	entries, err := os.ReadDir(filepath.Join(h.WorkDir, ".armature", "ops"))
	require.NoError(t, err)
	require.NotEmpty(t, entries)
}

func TestDecomposeApplyExampleSchemaDryRunAndGenerateIDs_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)

	example := armHuman(h, h.WorkDir, "dag", "apply", "--example")
	requireOK(t, example)
	requireText(t, example, "TASK-001")
	requireText(t, example, `"version"`)

	schema := armHuman(h, h.WorkDir, "dag", "apply", "--schema")
	requireOK(t, schema)
	requireText(t, schema, `"properties"`)

	missing := armHuman(h, h.WorkDir, "dag", "apply")
	requireFail(t, missing)
	requireText(t, missing, `required flag "plan" not set`)

	broken := filepath.Join(h.TempDir, "broken.json")
	require.NoError(t, os.WriteFile(broken, []byte("{"), 0o600))
	bad := armHuman(h, h.WorkDir, "dag", "apply", "--plan", broken)
	requireFail(t, bad)

	issues := []map[string]any{taskIssue("THIN-DAG", "dag.go")}
	plan := writePlan(t, h.TempDir, issues)
	dry := armHuman(h, h.WorkDir, "dag", "apply", "--plan", plan, "--dry-run")
	requireOK(t, dry)
	requireText(t, dry, "would create: THIN-DAG")
	requireText(t, dry, "dry-run: 1 issues would be created")
	notYet := armHuman(h, h.WorkDir, "show", "THIN-DAG")
	requireFail(t, notYet)

	require.NoError(t, os.MkdirAll(filepath.Join(h.TempDir, "gen"), 0o750))
	genIssue := taskIssue("THIN-GEN", "gen.go")
	genIssue["title"] = "generated task"
	genPlan := writePlan(t, filepath.Join(h.TempDir, "gen"), []map[string]any{genIssue})
	generated := armFormat(h, h.WorkDir, "json", "dag", "apply", "--plan", genPlan, "--generate-ids")
	requireOK(t, generated)
	require.NotContains(t, generated.Combined(), "THIN-GEN")
	requireText(t, generated, `"action":"created"`)
	stillMissing := armHuman(h, h.WorkDir, "show", "THIN-GEN")
	requireFail(t, stillMissing)
	requireText(t, stillMissing, "not found")
}

func TestDAGSummaryListsDraftsAndApproveAll_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := openProject(t)
	story := taskIssue("THIN-SUM-STORY", "sum-story.go")
	story["type"] = "story"
	child := taskIssue("THIN-SUM-CHILD", "sum-child.go")
	child["parent"] = "THIN-SUM-STORY"
	other := taskIssue("THIN-SUM-OTHER", "sum-other.go")
	applyPlan(t, h, []map[string]any{story, child, other})

	pending := armHuman(h, h.WorkDir, "dag", "summary")
	requireOK(t, pending)
	requireText(t, pending, "THIN-SUM-CHILD")
	requireText(t, pending, "THIN-SUM-OTHER")

	filtered := armHuman(h, h.WorkDir, "dag", "summary", "--issue", "THIN-SUM-STORY")
	requireOK(t, filtered)
	requireText(t, filtered, "THIN-SUM-CHILD")
	require.NotContains(t, filtered.Combined(), "THIN-SUM-OTHER")

	approved := armHuman(h, h.WorkDir, "dag", "summary", "--approve-all")
	requireOK(t, approved)
	empty := armHuman(h, h.WorkDir, "dag", "summary")
	requireOK(t, empty)
	requireText(t, empty, `"count": 0`)
}

func TestDAGSummaryBeforeWorkerInit_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := freshRepo(t)
	requireOK(t, armHuman(h, h.WorkDir, "bootstrap"))
	gitOK(t, h.WorkDir, "config", "--worktree", "--unset", "armature.worker-id")
	res := armHuman(h, h.WorkDir, "dag", "summary")
	requireFail(t, res)
	requireText(t, res, "worker not initialized")
}
