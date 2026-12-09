package bootstrap

import "testing"

func TestPlatformHasRequestedArtifact_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	unsupported := platformRow{
		Skills:            ActionUnsupported,
		PluginMetadata:    ActionUnsupported,
		HarnessHookConfig: ActionUnsupported,
	}
	if platformHasRequestedArtifact(unsupported, false) {
		t.Fatal("all unsupported, hooks off")
	}
	if platformHasRequestedArtifact(unsupported, true) {
		t.Fatal("all unsupported, hooks on")
	}

	skillsOnly := unsupported
	skillsOnly.Skills = ActionInstall
	if !platformHasRequestedArtifact(skillsOnly, false) {
		t.Fatal("install skills")
	}
	skillsOnly.Skills = ActionSkip
	if !platformHasRequestedArtifact(skillsOnly, false) {
		t.Fatal("skip skills still counts as supported")
	}

	pluginOnly := unsupported
	pluginOnly.PluginMetadata = ActionInstall
	if !platformHasRequestedArtifact(pluginOnly, false) {
		t.Fatal("install plugin")
	}

	hooksOnly := unsupported
	hooksOnly.HarnessHookConfig = ActionInstall
	if platformHasRequestedArtifact(hooksOnly, false) {
		t.Fatal("hooks install is ignored when hooks were not requested")
	}
	if !platformHasRequestedArtifact(hooksOnly, true) {
		t.Fatal("hooks install counts when hooks were requested")
	}
}
