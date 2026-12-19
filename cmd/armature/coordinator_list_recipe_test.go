package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestWorkerSkillOmitsCoordinatorCeremony_REQ_AOC_S2_T2(t *testing.T) {
	t.Parallel()
	root := projectRootDir(t)
	path := filepath.Join(root, "internal", "skillsembed", "skills", "armature-worker", "SKILL.md")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	skill := string(data)
	require.Contains(t, skill, "arm ready --format agent --non-interactive")
	require.Contains(t, skill, "arm merged --issue ISSUE-ID")
	require.NotContains(t, skill, "armature-coordinator")
	require.NotContains(t, skill, "render-context")
	require.NotContains(t, skill, "arm review")
}
