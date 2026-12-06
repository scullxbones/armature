package gittest

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/scullxbones/armature/internal/ports"
)

func gitOverrideEnvPrefixes() []string {
	return []string{
		"GIT_DIR=",
		"GIT_WORK_TREE=",
		"GIT_INDEX_FILE=",
		"GIT_OBJECT_DIRECTORY=",
		"GIT_COMMON_DIR=",
	}
}

func stripGitOverrideEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, e := range env {
		drop := false
		for _, p := range gitOverrideEnvPrefixes() {
			if strings.HasPrefix(e, p) {
				drop = true
				break
			}
		}
		if !drop {
			out = append(out, e)
		}
	}
	return out
}

func overlayEnv(base, extra []string) []string {
	if len(extra) == 0 {
		return base
	}
	drop := make(map[string]struct{}, len(extra))
	for _, e := range extra {
		k, _, ok := strings.Cut(e, "=")
		if ok {
			drop[k] = struct{}{}
		}
	}
	out := make([]string, 0, len(base)+len(extra))
	for _, e := range base {
		k, _, ok := strings.Cut(e, "=")
		if ok {
			if _, skip := drop[k]; skip {
				continue
			}
		}
		out = append(out, e)
	}
	return append(out, extra...)
}

func nonInteractiveGitCommand(repoPath string, args ...string) *exec.Cmd {
	fullArgs := append([]string{"-C", repoPath}, args...)
	cmd := exec.CommandContext(context.Background(), "git", fullArgs...) //nolint:gosec // G204: git is constant; test fixture args
	cmd.Env = append(stripGitOverrideEnv(os.Environ()), "GIT_TERMINAL_PROMPT=0", "GIT_EDITOR=true", "GIT_ASKPASS=true")
	return cmd
}

func gitInitMain(dir string, bare bool, extraEnv ...string) error {
	isolated := append([]string{
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
	}, extraEnv...)
	env := overlayEnv(stripGitOverrideEnv(os.Environ()), isolated)
	var initCmd *exec.Cmd
	if bare {
		initCmd = exec.CommandContext(context.Background(), "git", "init", "--bare", dir) //nolint:gosec // G204: git is constant
	} else {
		initCmd = exec.CommandContext(context.Background(), "git", "init", dir) //nolint:gosec // G204: git is constant
	}
	initCmd.Env = env
	if out, err := initCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git init: %w: %s", err, out)
	}
	cmd := nonInteractiveGitCommand(dir, "symbolic-ref", "HEAD", "refs/heads/main")
	cmd.Env = overlayEnv(cmd.Env, isolated)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git symbolic-ref HEAD: %w: %s", err, out)
	}
	return nil
}

func detectGitVersion() (ports.Version, error) {
	cmd := exec.CommandContext(context.Background(), "git", "--version")
	out, err := cmd.Output()
	if err != nil {
		return ports.Version{}, fmt.Errorf("git --version: %w", err)
	}
	return ports.ParseGitVersionOutput(string(bytes.TrimSpace(out)))
}
