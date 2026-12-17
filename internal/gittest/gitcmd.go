package gittest

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"

	"github.com/scullxbones/armature/internal/ports"
)

func detectGitVersion() (ports.Version, error) {
	cmd := exec.CommandContext(context.Background(), "git", "--version")
	out, err := cmd.Output()
	if err != nil {
		return ports.Version{}, fmt.Errorf("git --version: %w", err)
	}
	return ports.ParseGitVersionOutput(string(bytes.TrimSpace(out)))
}
