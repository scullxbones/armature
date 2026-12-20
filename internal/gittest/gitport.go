package gittest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/scullxbones/armature/internal/gitrun"
	"github.com/scullxbones/armature/internal/ports"
)

// Opener opens a git port for domain tests. It shells out to git the same way
// a repository-bound client does, without importing the concrete adapter.
type Opener struct{}

func (Opener) Open(repoPath string) ports.Git { return Open(repoPath) }

// Open returns a git port for repoPath.
func Open(repoPath string) *Repo { return &Repo{dir: repoPath} }

// GitCommand is a non-interactive git command for tests that inspect a repo.
func GitCommand(dir string, args ...string) *exec.Cmd {
	return gitrun.Command(dir, args...)
}

// GitInitMain initializes dir with HEAD on main.
func GitInitMain(dir string, extraEnv ...string) error {
	return gitrun.Init(dir, false, extraEnv...)
}

// Exec is the unbound git command port for domain tests.
type Exec struct{}

func (Exec) CommandOutput(environ []string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(context.Background(), "git", args...) //nolint:gosec // G204: git plus test-built args
	if len(environ) == 0 {
		return cmd.Output()
	}
	cmd.Env = append([]string(nil), environ...)
	path := envVal(environ, "PATH")
	if path != "" && path != envVal(os.Environ(), "PATH") {
		lp, err := lookPathIn(path, "git")
		if err != nil {
			return nil, err
		}
		cmd.Path = lp
	}
	return cmd.Output()
}

func envVal(environ []string, key string) string {
	prefix := key + "="
	for _, e := range environ {
		if strings.HasPrefix(e, prefix) {
			return e[len(prefix):]
		}
	}
	return ""
}

func lookPathIn(pathList, name string) (string, error) {
	for _, dir := range filepath.SplitList(pathList) {
		if dir == "" || !filepath.IsAbs(dir) {
			return "", fmt.Errorf("git: %w", exec.ErrDot)
		}
		candidate := filepath.Join(dir, name)
		info, err := os.Stat(candidate)
		if err != nil || info.IsDir() {
			continue
		}
		return candidate, nil
	}
	return "", fmt.Errorf("git: executable not found in PATH")
}

func (Exec) NonInteractiveOutput(repoPath string, args ...string) ([]byte, error) {
	cmd := gitrun.Command(repoPath, args...)
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (Exec) GitConfig(repoPath, key string) (string, error) {
	cmd := gitrun.Command(repoPath, "config", "--local", key)
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git config %s: %w", key, err)
	}
	return strings.TrimSpace(string(out)), nil
}

func (Exec) GitLog(repoPath string, args ...string) (string, error) {
	cmd := gitrun.Command(repoPath, append([]string{"log"}, args...)...)
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git log: %w", err)
	}
	return string(out), nil
}

// Repo is a test git port bound to one checkout.
type Repo struct {
	dir   string
	calls atomic.Int64
}

// Calls reports how many git processes this port has started.
func (r *Repo) Calls() int {
	if r == nil {
		return 0
	}
	return int(r.calls.Load())
}

func (r *Repo) cmd(args ...string) *exec.Cmd {
	r.calls.Add(1)
	prefix := append([]string{"-C", r.dir, "-c", "maintenance.auto=false", "-c", "gc.auto=0"}, args...)
	cmd := exec.CommandContext(context.Background(), "git", prefix...) //nolint:gosec // G204: git plus port args
	env := append(append([]string{}, os.Environ()...),
		"LC_ALL=C", "LANG=C", "GIT_TERMINAL_PROMPT=0", "GIT_EDITOR=true", "GIT_ASKPASS=true")
	cmd.Env = env
	return cmd
}

func (r *Repo) output(args ...string) ([]byte, error) {
	return r.cmd(args...).Output()
}

func (r *Repo) FetchTrackingRefWithoutMovingHEAD(branch string) error {
	return r.FetchBranchToRef(branch, "refs/remotes/origin/"+branch)
}

func (r *Repo) FetchBranchToRef(branch, dstRef string) error {
	branch = strings.TrimSpace(branch)
	dstRef = strings.TrimSpace(dstRef)
	if branch == "" || dstRef == "" {
		return fmt.Errorf("fetch branch to ref: branch and destination ref are required")
	}
	spec := "+refs/heads/" + branch + ":" + dstRef
	unlock, err := r.acquireStagingLock()
	if err != nil {
		return err
	}
	// gitnetallow: gittest-fetch-branch-to-ref test double of the adapter origin fetch
	out, err := r.cmd("fetch", "--no-tags", "--no-write-fetch-head", "--refmap=", "origin", spec).CombinedOutput()
	unlock()
	if err != nil {
		wrapped := fmt.Errorf("git fetch origin %s: %w\n%s", branch, err, out)
		if ports.IsRemoteRefMissing(wrapped) || ports.IsRemoteRefMissing(errors.New(string(out))) {
			return fmt.Errorf("%w: %w", ports.ErrRemoteRefMissing, wrapped)
		}
		return wrapped
	}
	return nil
}
