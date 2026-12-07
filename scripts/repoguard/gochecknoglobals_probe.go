package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	probeHookVar   = "requireOwnerHook"
	probeHookPkg   = "hookprobe"
	probeHookSrc   = "package " + probeHookPkg + "\n\nvar " + probeHookVar + " func(string) error\n"
	probeGoMod     = "module " + probeHookPkg + "\n\ngo 1.22\n"
	gocheckLinter  = "gochecknoglobals"
	golangciBinary = "golangci-lint"
)

// checkGochecknoglobalsProbe proves .golangci.yml enables gochecknoglobals and
// that a reintroduced package-level mutable func hook fails that linter. The
// probe module is written outside the source tree so make lint / go test never
// shell golangci-lint from a *_test.go file.
func checkGochecknoglobalsProbe(root string, stdout, stderr io.Writer) error {
	if err := requireGoMod(root); err != nil {
		fmt.Fprintf(stderr, "FAIL: %v\n", err)
		return err
	}
	cfg, err := os.ReadFile(filepath.Join(root, ".golangci.yml"))
	if err != nil {
		fmt.Fprintf(stderr, "FAIL: read .golangci.yml: %v\n", err)
		return err
	}
	if err := golangciLinterEnabled(cfg, gocheckLinter); err != nil {
		fmt.Fprintf(stderr, "FAIL: %v\n", err)
		return err
	}

	lintPath, err := exec.LookPath(golangciBinary)
	if err != nil {
		fmt.Fprintf(stderr, "FAIL: %s not found on PATH: %v (install via make install-check-tools)\n", golangciBinary, err)
		return err
	}

	dir, err := os.MkdirTemp("", "armature-gochecknoglobals-probe-*")
	if err != nil {
		fmt.Fprintf(stderr, "FAIL: mkdir probe: %v\n", err)
		return err
	}
	defer func() {
		if remErr := os.RemoveAll(dir); remErr != nil {
			fmt.Fprintf(stderr, "WARN: cleanup probe dir: %v\n", remErr)
		}
	}()

	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(probeGoMod), 0o600); err != nil {
		fmt.Fprintf(stderr, "FAIL: write probe go.mod: %v\n", err)
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "hook.go"), []byte(probeHookSrc), 0o600); err != nil {
		fmt.Fprintf(stderr, "FAIL: write probe hook.go: %v\n", err)
		return err
	}

	// Per-probe cache dir: parallel make lint / go test must not share one
	// XDG_CACHE_HOME (flake: TestGochecknoglobalsProbe_selftestPasses_REQ_REPOGUARD).
	cacheDir := filepath.Join(dir, ".cache")
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		fmt.Fprintf(stderr, "FAIL: mkdir probe cache: %v\n", err)
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, lintPath, "run",
		"--enable-only="+gocheckLinter,
		"--max-issues-per-linter=0",
		"--max-same-issues=0",
		"./...")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "XDG_CACHE_HOME="+cacheDir)
	out, err := cmd.CombinedOutput()
	joined := string(out)
	if err == nil {
		fmt.Fprintf(stderr, "FAIL: mutable %s must fail %s; out=\n%s\n", probeHookVar, gocheckLinter, joined)
		return fmt.Errorf("%s probe did not fail", gocheckLinter)
	}
	if !strings.Contains(joined, gocheckLinter) || !strings.Contains(joined, probeHookVar) {
		fmt.Fprintf(stderr, "FAIL: expected %s hit for %s; err=%v out=\n%s\n", gocheckLinter, probeHookVar, err, joined)
		return fmt.Errorf("%s probe missing findings: %w", gocheckLinter, err)
	}
	fmt.Fprintf(stdout, "OK: %s rejects reintroduced mutable %s\n", gocheckLinter, probeHookVar)
	return nil
}

// golangciLinterEnabled reports whether name is on the parsed linters.enable
// list. A mention in a comment or under settings does not count.
func golangciLinterEnabled(cfg []byte, name string) error {
	var root map[string]any
	if err := yaml.Unmarshal(cfg, &root); err != nil {
		return fmt.Errorf("parse .golangci.yml: %w", err)
	}
	linters, ok := root["linters"].(map[string]any)
	if !ok {
		return fmt.Errorf(".golangci.yml linters block missing; %s is not enabled", name)
	}
	list, ok := linters["enable"].([]any)
	if !ok {
		return fmt.Errorf(".golangci.yml linters.enable missing; %s is not enabled", name)
	}
	for _, item := range list {
		if item == name {
			return nil
		}
	}
	return fmt.Errorf(".golangci.yml must enable %s", name)
}
