package harness_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBootstrapUntracksCommittedSidecars_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := freshRepo(t)
	requireOK(t, armHuman(h, h.WorkDir, "bootstrap"))

	ops := filepath.Join(h.WorkDir, ".armature")
	gate := filepath.Join(ops, "gates", "full-1.log")
	require.NoError(t, os.MkdirAll(filepath.Dir(gate), 0o750))
	require.NoError(t, os.WriteFile(gate, []byte("ok\n"), 0o600))
	gitOK(t, ops, "add", "--force", "gates")
	gitOK(t, ops, "commit", "--no-verify", "-m", "chore: legacy committed sidecar")

	res := armHuman(h, h.WorkDir, "bootstrap")
	requireOK(t, res)
	requireText(t, res, "Armature already initialized")
	requireText(t, res, "Bootstrap complete.")
	require.FileExists(t, gate)
	tree := gitOK(t, ops, "ls-tree", "-r", "--name-only", "HEAD")
	require.NotContains(t, tree, "gates/full-1.log")
}

func TestBootstrapRefusesUntrackWhenUnrelatedOpsChangesAreStaged_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := freshRepo(t)
	requireOK(t, armHuman(h, h.WorkDir, "bootstrap"))

	ops := filepath.Join(h.WorkDir, ".armature")
	gate := filepath.Join(ops, "gates", "full-1.log")
	require.NoError(t, os.MkdirAll(filepath.Dir(gate), 0o750))
	require.NoError(t, os.WriteFile(gate, []byte("ok\n"), 0o600))
	gitOK(t, ops, "add", "--force", "gates")
	gitOK(t, ops, "commit", "--no-verify", "-m", "chore: legacy committed sidecar")
	require.NoError(t, os.WriteFile(filepath.Join(ops, "extra.txt"), []byte("keep\n"), 0o600))
	gitOK(t, ops, "add", "extra.txt")

	res := armHuman(h, h.WorkDir, "bootstrap")
	requireExit(t, res, 1)
	requireText(t, res, "refusing to untrack local-only ops paths: unrelated staged changes in the ops worktree would be swept into the cleanup commit: extra.txt")
	require.FileExists(t, gate)
	tree := gitOK(t, ops, "ls-tree", "-r", "--name-only", "HEAD")
	require.Contains(t, tree, "gates/full-1.log")
}

func TestBootstrapSkipsUnownedCodexHook_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	h := freshRepo(t)
	codexDir := filepath.Join(h.WorkDir, ".codex")
	require.NoError(t, os.MkdirAll(codexDir, 0o750))
	original := "# Some other config\nkey = \"value\"\n"
	require.NoError(t, os.WriteFile(filepath.Join(codexDir, "config.toml"), []byte(original), 0o600))

	res := armHuman(h, h.WorkDir, "bootstrap", "--platform", "codex", "--with-hooks")
	requireOK(t, res)
	stdout := res.Stdout
	skip := strings.Index(stdout, "Skipped harness hook config for codex (not managed by Armature)\n")
	summary := strings.Index(stdout, "  harness_hook_config (codex): existing config not managed by Armature\n")
	done := strings.Index(stdout, "Bootstrap complete.\n")
	require.GreaterOrEqual(t, skip, 0)
	require.Greater(t, summary, skip)
	require.Greater(t, done, summary)
	skills := strings.Index(stdout, "  skills (codex): unsupported\n")
	plugin := strings.Index(stdout, "  plugin_metadata (codex): unsupported\n")
	require.Greater(t, skills, skip)
	require.Greater(t, plugin, skills)
	require.Greater(t, summary, plugin)
	kept, err := os.ReadFile(filepath.Join(codexDir, "config.toml"))
	require.NoError(t, err)
	require.Equal(t, original, string(kept))

	jsonRes := armFormat(h, h.WorkDir, "json", "bootstrap", "--platform", "codex", "--with-hooks")
	requireOK(t, jsonRes)
	require.NotContains(t, jsonRes.Stdout, "Skipped harness hook config")
	requireText(t, jsonRes, `"artifact": "skills"`)
	requireText(t, jsonRes, `"artifact": "plugin_metadata"`)
	requireText(t, jsonRes, `"artifact": "harness_hook_config"`)
	requireText(t, jsonRes, `"note": "existing config not managed by Armature"`)
	require.Less(t, strings.Index(jsonRes.Stdout, `"artifact": "skills"`), strings.Index(jsonRes.Stdout, `"artifact": "plugin_metadata"`))
	require.Less(t, strings.Index(jsonRes.Stdout, `"artifact": "plugin_metadata"`), strings.Index(jsonRes.Stdout, `"artifact": "harness_hook_config"`))
}
