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
		assert.Contains(t, defaultPlatforms, row.platform)
	}
}

func TestBuildPlanUnknownPlatform(t *testing.T) {
	t.Parallel()
	req := planRequest{
		Platforms: []platform{"unknown_platform"},
		Target:    "local",
		WithHooks: false,
	}
	_, err := buildPlan(req)
	assert.Error(t, err)
}

func TestBuildPlanWithHooks(t *testing.T) {
	t.Parallel()
	req := planRequest{
		Platforms: []platform{platformClaude},
		Target:    "local",
		WithHooks: true,
	}
	plan, err := buildPlan(req)
	assert.NoError(t, err)
	assert.Equal(t, targetLocal, plan.Target)
	assert.Equal(t, 1, len(plan.Rows))
	row := plan.Rows[0]
	assert.Equal(t, platformClaude, row.platform)
	assert.Equal(t, actionInstall, row.Skills)
	assert.Equal(t, actionInstall, row.PluginMetadata)
	assert.Equal(t, actionInstall, row.HarnessHookConfig)
}

func TestBuildPlanCodexRow(t *testing.T) {
	t.Parallel()
	req := planRequest{
		Platforms: []platform{platformCodex},
		Target:    "local",
		WithHooks: true,
	}
	plan, err := buildPlan(req)
	assert.NoError(t, err)
	assert.Equal(t, 1, len(plan.Rows))
	row := plan.Rows[0]
	assert.Equal(t, actionUnsupported, row.Skills)
	assert.Equal(t, actionUnsupported, row.PluginMetadata)
	assert.Equal(t, actionInstall, row.HarnessHookConfig)
}

func TestBuildPlanWithoutHooks(t *testing.T) {
	t.Parallel()
	req := planRequest{
		Platforms: []platform{platformClaude},
		Target:    "global",
		WithHooks: false,
	}
	plan, err := buildPlan(req)
	assert.NoError(t, err)
	assert.Equal(t, targetGlobal, plan.Target)
	assert.Equal(t, 1, len(plan.Rows))
	row := plan.Rows[0]
	assert.Equal(t, platformClaude, row.platform)
	assert.Equal(t, actionInstall, row.Skills)
	assert.Equal(t, actionInstall, row.PluginMetadata)
	assert.Equal(t, actionSkip, row.HarnessHookConfig)
}

func TestHarnessArtifactResultIncludesAction(t *testing.T) {
	t.Parallel()
	result := HarnessArtifactResult{
		platform: "claude",
		artifact: "skills",
		status:   "ok",
		action:   "install",
	}
	assert.Equal(t, actionInstall, result.action)
}

func TestHarnessArtifactResultActionSkipped(t *testing.T) {
	t.Parallel()
	result := HarnessArtifactResult{
		platform: "claude",
		artifact: "harness_hook_config",
		status:   "skipped",
		action:   "install",
	}
	assert.Equal(t, actionInstall, result.action)
}

func TestHarnessArtifactResultActionUnsupported(t *testing.T) {
	t.Parallel()
	result := HarnessArtifactResult{
		platform: "devin",
		artifact: "skills",
		status:   "unsupported",
		action:   "unsupported",
	}
	assert.Equal(t, actionUnsupported, result.action)
}

func TestHarnessArtifactResultJSONEnvelope_REQ_NOCOMMENTS(t *testing.T) {
	t.Parallel()
	result := HarnessArtifactResult{
		platform: "claude",
		artifact: "skills",
		status:   "ok",
		action:   "install",
		note:     "Deployed to .claude/skills",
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
	failed := HarnessArtifactResult{
		platform: "codex",
		artifact: "harness_hook_config",
		status:   "error",
		action:   "install",
		failure:  "write broke",
	}
	data, err = json.Marshal(failed)
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"platform": "codex",
		"artifact": "harness_hook_config",
		"status": "error",
		"action": "install",
		"error": "write broke"
	}`, string(data))
}

func TestBuildPlanTarget_REQ_NOCOMMENTS(t *testing.T) {
	t.Parallel()
	claude := []platform{platformClaude}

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
	claude := []platform{platformClaude}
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
		Platforms: []platform{"codxe"},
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
		"action": "nope",
		"note": "kept",
		"error": "boom"
	}`), &result))
	assert.Equal(t, "mystery", string(result.platform))
	assert.Equal(t, "not-an-artifact", string(result.artifact))
	assert.Equal(t, "weird", string(result.status))
	assert.Equal(t, "nope", string(result.action))
	assert.Equal(t, "kept", result.note)
	assert.Equal(t, "boom", result.failure)
}
