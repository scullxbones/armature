package reposetup

import (
	"testing"

	"github.com/scullxbones/armature/internal/bootstrap"
)

func TestRowHasRequestedArtifact_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	unsupported := bootstrap.ActionUnsupported
	if rowHasRequestedArtifact(unsupported, unsupported, unsupported, false) {
		t.Fatal("all unsupported, hooks off")
	}
	if rowHasRequestedArtifact(unsupported, unsupported, unsupported, true) {
		t.Fatal("all unsupported, hooks on")
	}
	if !rowHasRequestedArtifact(bootstrap.ActionInstall, unsupported, unsupported, false) {
		t.Fatal("install skills")
	}
	if !rowHasRequestedArtifact(bootstrap.ActionSkip, unsupported, unsupported, false) {
		t.Fatal("skip skills still counts as supported")
	}
	if !rowHasRequestedArtifact(unsupported, bootstrap.ActionInstall, unsupported, false) {
		t.Fatal("install plugin")
	}
	if rowHasRequestedArtifact(unsupported, unsupported, bootstrap.ActionInstall, false) {
		t.Fatal("hooks install is ignored when hooks were not requested")
	}
	if !rowHasRequestedArtifact(unsupported, unsupported, bootstrap.ActionInstall, true) {
		t.Fatal("hooks install counts when hooks were requested")
	}
}
