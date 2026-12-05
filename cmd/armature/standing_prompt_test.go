package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestStandingPromptStaysMinimal_REQ_INSTR_ABLATION(t *testing.T) {
	t.Parallel()

	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok)
	repoRoot := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "../.."))

	agents, err := os.ReadFile(filepath.Join(repoRoot, "AGENTS.md"))
	require.NoError(t, err)
	text := string(agents)
	require.LessOrEqual(t, len(agents), 200)
	require.Contains(t, text, "make check")
	require.NotContains(t, text, "repoguard")
	require.NotContains(t, text, "check-fast")
	require.NotContains(t, text, "Enforced agent rules")

	for _, rel := range []string{
		"docs/agents/quality-gates.md",
		"docs/agents/workflow.md",
		"docs/agents/skills.md",
		"docs/agents/dogfood-findings.md",
		"docs/agents/n1-host-settings.md",
		".cursor/skills/verify-armature",
		".cursor/skills/capturing-dogfood-findings",
	} {
		_, statErr := os.Stat(filepath.Join(repoRoot, rel))
		require.True(t, os.IsNotExist(statErr), rel)
	}
}
