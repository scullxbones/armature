package bootstrap

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefaultPlatformsIncludesClaude(t *testing.T) {
	t.Parallel()
	platforms := defaultPlatforms()
	assert.Contains(t, platforms, platformClaude)
}

func TestDefaultPlatformsDoesNotIncludeUnverified(t *testing.T) {
	t.Parallel()
	platforms := defaultPlatforms()
	assert.NotContains(t, platforms, platformAntigravity)
}

func TestDefaultPlatformsExcludesHooksOnlyPlatform(t *testing.T) {
	t.Parallel()
	platforms := defaultPlatforms()
	assert.NotContains(t, platforms, platformCodex)
}

func TestBuildPlanDefaults(t *testing.T) {
	t.Parallel()
	req := planRequest{}
	plan, err := buildPlan(req)
	assert.NoError(t, err)
	assert.Equal(t, targetLocal, plan.Target)
	assert.Greater(t, len(plan.Rows), 0)
	defaultPlatforms := defaultPlatforms()
	assert.Equal(t, len(defaultPlatforms), len(plan.Rows))
	for _, row := range plan.Rows {
		assert.Contains(t, defaultPlatforms, row.Platform)
	}
}

func TestBuildPlanUnknownPlatform(t *testing.T) {
	t.Parallel()
	req := planRequest{
		Platforms: []Platform{"unknown_platform"},
		Target:    "local",
		WithHooks: false,
	}
	_, err := buildPlan(req)
	assert.Error(t, err)
}

func TestBuildPlanWithHooks(t *testing.T) {
	t.Parallel()
	req := planRequest{
		Platforms: []Platform{platformClaude},
		Target:    "local",
		WithHooks: true,
	}
	plan, err := buildPlan(req)
	assert.NoError(t, err)
	assert.Equal(t, targetLocal, plan.Target)
	assert.Equal(t, 1, len(plan.Rows))
	row := plan.Rows[0]
	assert.Equal(t, platformClaude, row.Platform)
	assert.Equal(t, ActionInstall, row.Skills)
	assert.Equal(t, ActionInstall, row.PluginMetadata)
	assert.Equal(t, ActionInstall, row.HarnessHookConfig)
}

func TestBuildPlanCodexRow(t *testing.T) {
	t.Parallel()
	req := planRequest{
		Platforms: []Platform{platformCodex},
		Target:    "local",
		WithHooks: true,
	}
	plan, err := buildPlan(req)
	assert.NoError(t, err)
	assert.Equal(t, 1, len(plan.Rows))
	row := plan.Rows[0]
	assert.Equal(t, ActionUnsupported, row.Skills)
	assert.Equal(t, ActionUnsupported, row.PluginMetadata)
	assert.Equal(t, ActionInstall, row.HarnessHookConfig)
}

func TestBuildPlanWithoutHooks(t *testing.T) {
	t.Parallel()
	req := planRequest{
		Platforms: []Platform{platformClaude},
		Target:    "global",
		WithHooks: false,
	}
	plan, err := buildPlan(req)
	assert.NoError(t, err)
	assert.Equal(t, targetGlobal, plan.Target)
	assert.Equal(t, 1, len(plan.Rows))
	row := plan.Rows[0]
	assert.Equal(t, platformClaude, row.Platform)
	assert.Equal(t, ActionInstall, row.Skills)
	assert.Equal(t, ActionInstall, row.PluginMetadata)
	assert.Equal(t, ActionSkip, row.HarnessHookConfig)
}

func TestHarnessArtifactResultIncludesAction(t *testing.T) {
	t.Parallel()
	result := HarnessArtifactResult{
		Platform: "claude",
		Artifact: "skills",
		Status:   "ok",
		Action:   "install",
	}
	assert.Equal(t, ActionInstall, result.Action)
}

func TestHarnessArtifactResultActionSkipped(t *testing.T) {
	t.Parallel()
	result := HarnessArtifactResult{
		Platform: "claude",
		Artifact: "harness_hook_config",
		Status:   "skipped",
		Action:   "install",
	}
	assert.Equal(t, ActionInstall, result.Action)
}

func TestHarnessArtifactResultActionUnsupported(t *testing.T) {
	t.Parallel()
	result := HarnessArtifactResult{
		Platform: "devin",
		Artifact: "skills",
		Status:   "unsupported",
		Action:   "unsupported",
	}
	assert.Equal(t, ActionUnsupported, result.Action)
}

func TestHarnessArtifactResultJSONEnvelope_REQ_NOCOMMENTS(t *testing.T) {
	t.Parallel()
	result := HarnessArtifactResult{
		Platform: "claude",
		Artifact: "skills",
		Status:   "ok",
		Action:   "install",
		Note:     "Deployed to .claude/skills",
	}
	data, err := json.Marshal(result)
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"platform": "claude",
		"artifact": "skills",
		"status": "ok",
		"action": "install",
		"note": "Deployed to .claude/skills"
	}`, string(data))
}

func TestBuildPlanTarget_REQ_NOCOMMENTS(t *testing.T) {
	t.Parallel()
	claude := []Platform{platformClaude}

	t.Run("empty defaults to local", func(t *testing.T) {
		t.Parallel()
		plan, err := buildPlan(planRequest{Platforms: claude})
		require.NoError(t, err)
		assert.Equal(t, targetLocal, plan.Target)
	})

	t.Run("local", func(t *testing.T) {
		t.Parallel()
		plan, err := buildPlan(planRequest{
			Platforms: claude,
			Target:    targetLocal,
		})
		require.NoError(t, err)
		assert.Equal(t, targetLocal, plan.Target)
	})

	t.Run("global", func(t *testing.T) {
		t.Parallel()
		plan, err := buildPlan(planRequest{
			Platforms: claude,
			Target:    targetGlobal,
		})
		require.NoError(t, err)
		assert.Equal(t, targetGlobal, plan.Target)
	})
}

func TestBuildPlanUnknownTargetRejected_REQ_NOCOMMENTS(t *testing.T) {
	t.Parallel()
	claude := []Platform{platformClaude}
	for _, unknown := range []deployTarget{"locl", "elsewhere"} {
		t.Run(string(unknown), func(t *testing.T) {
			t.Parallel()
			_, err := buildPlan(planRequest{
				Platforms: claude,
				Target:    unknown,
			})
			require.EqualError(t, err, fmt.Sprintf(
				"unknown target %q: allowed values are %q, %q",
				unknown, targetLocal, targetGlobal,
			))
		})
	}
}

func TestBuildPlanUnknownPlatformError_REQ_NOCOMMENTS(t *testing.T) {
	t.Parallel()
	_, err := buildPlan(planRequest{
		Platforms: []Platform{"codxe"},
	})
	require.Error(t, err)
	assert.Equal(t, "unknown platform: codxe", err.Error())
}

func TestParseUnknownArtifactJSON_REQ_NOCOMMENTS(t *testing.T) {
	t.Parallel()
	var result HarnessArtifactResult
	require.NoError(t, json.Unmarshal([]byte(`{
		"platform": "mystery",
		"artifact": "not-an-artifact",
		"status": "weird",
		"action": "nope"
	}`), &result))
	assert.Equal(t, "mystery", string(result.Platform))
	assert.Equal(t, "not-an-artifact", string(result.Artifact))
	assert.Equal(t, "weird", string(result.Status))
	assert.Equal(t, "nope", string(result.Action))
}
