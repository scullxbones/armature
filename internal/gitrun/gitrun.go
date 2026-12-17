// Package gitrun starts git without prompts and without inherited repository
// selection. Adapters and test fixtures both call it so those rules cannot drift.
package gitrun

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Command is a git process in repoPath. Inherited GIT_DIR, GIT_WORK_TREE,
// GIT_INDEX_FILE, GIT_OBJECT_DIRECTORY, and GIT_COMMON_DIR are removed.
// Prompts, the editor, and askpass are disabled.
func Command(repoPath string, args ...string) *exec.Cmd {
	fullArgs := append([]string{"-C", repoPath}, args...)
	cmd := exec.CommandContext(context.Background(), "git", fullArgs...) //nolint:gosec // G204: "git" is constant; args are internal
	cmd.Env = append(StripOverrides(os.Environ()), "GIT_TERMINAL_PROMPT=0", "GIT_EDITOR=true", "GIT_ASKPASS=true")
	return cmd
}

// StripOverrides removes inherited repository-selection variables from env.
func StripOverrides(env []string) []string {
	out := make([]string, 0, len(env))
	for _, e := range env {
		if !overrideKey(e) {
			out = append(out, e)
		}
	}
	return out
}

func overrideKey(e string) bool {
	for _, p := range overridePrefixes() {
		if strings.HasPrefix(e, p) {
			return true
		}
	}
	return false
}

func overridePrefixes() []string {
	return []string{
		"GIT_DIR=",
		"GIT_WORK_TREE=",
		"GIT_INDEX_FILE=",
		"GIT_OBJECT_DIRECTORY=",
		"GIT_COMMON_DIR=",
	}
}

// Init creates a repository at dir with HEAD on refs/heads/main.
// bare uses git init --bare. extraEnv entries are KEY=VALUE overlays applied
// after the inherited overrides are removed. Global and system git config are
// set to /dev/null unless extraEnv names those keys later in the list.
func Init(dir string, bare bool, extraEnv ...string) error {
	isolated := append([]string{
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
	}, extraEnv...)
	env := overlay(StripOverrides(os.Environ()), isolated)
	var initCmd *exec.Cmd
	if bare {
		initCmd = exec.CommandContext(context.Background(), "git", "init", "--bare", dir) //nolint:gosec // G204: git is constant
	} else {
		initCmd = exec.CommandContext(context.Background(), "git", "init", dir) //nolint:gosec // G204: git is constant
	}
	initCmd.Env = env
	if err := runCombined(initCmd, "git init"); err != nil {
		return err
	}
	cmd := Command(dir, "symbolic-ref", "HEAD", "refs/heads/main")
	cmd.Env = overlay(cmd.Env, isolated)
	return runCombined(cmd, "git symbolic-ref HEAD")
}

func runCombined(cmd *exec.Cmd, what string) error {
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %w: %s", what, err, out)
	}
	return nil
}

func overlay(base, extra []string) []string {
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
	out := make([]string, 0, len(base))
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
