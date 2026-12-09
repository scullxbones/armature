package bootstrap

import (
	"testing"
)

func TestRowHasRequestedArtifact_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	unsupported := ActionUnsupported
	if rowHasRequestedArtifact(unsupported, unsupported, unsupported, false) {
		t.Fatal("all unsupported, hooks off")
	}
	if rowHasRequestedArtifact(unsupported, unsupported, unsupported, true) {
		t.Fatal("all unsupported, hooks on")
	}
	if !rowHasRequestedArtifact(ActionInstall, unsupported, unsupported, false) {
		t.Fatal("install skills")
	}
	if !rowHasRequestedArtifact(ActionSkip, unsupported, unsupported, false) {
		t.Fatal("skip skills still counts as supported")
	}
	if !rowHasRequestedArtifact(unsupported, ActionInstall, unsupported, false) {
		t.Fatal("install plugin")
	}
	if rowHasRequestedArtifact(unsupported, unsupported, ActionInstall, false) {
		t.Fatal("hooks install is ignored when hooks were not requested")
	}
	if !rowHasRequestedArtifact(unsupported, unsupported, ActionInstall, true) {
		t.Fatal("hooks install counts when hooks were requested")
	}
}
