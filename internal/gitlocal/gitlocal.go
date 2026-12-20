// Package gitlocal implements the local git port methods shared by the
// production adapter and the test double. Callers inject process start so
// environment, PATH, and isolation stay at the composition root.
package gitlocal

import (
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"

	"github.com/scullxbones/armature/internal/gitparse"
	"github.com/scullxbones/armature/internal/ports"
)

// Runner starts git in one checkout.
type Runner interface {
	Output(args ...string) ([]byte, error)
	CombinedOutput(args ...string) ([]byte, error)
	Run(args ...string) error
	OutputStdin(stdin io.Reader, args ...string) ([]byte, error)
	Start(args ...string) (Proc, error)
}

// Proc is an unstarted git process used by cat-file batch sessions.
type Proc interface {
	StdinPipe() (io.WriteCloser, error)
	StdoutPipe() (io.ReadCloser, error)
	Start() error
	Wait() error
}

// Repo is a local git port bound to one checkout.
type Repo struct {
	dir string
	run Runner
}

// Open binds run to dir.
func Open(dir string, run Runner) *Repo {
	return &Repo{dir: dir, run: run}
}

func (r *Repo) CurrentBranch() (string, error) {
	output, err := r.run.Output("rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", fmt.Errorf("failed to get current branch: %w", err)
	}
	return strings.TrimSpace(string(output)), nil
}

func (r *Repo) MergeBase(rev1, rev2 string) (string, error) {
	output, err := r.run.Output("merge-base", rev1, rev2)
	if err != nil {
		return "", fmt.Errorf("failed to find merge-base of %s and %s: %w", rev1, rev2, err)
	}
	return strings.TrimSpace(string(output)), nil
}

func (r *Repo) DirtyEntries() ([]ports.DirtyEntry, error) {
	out, err := r.run.Output("status", "--porcelain", "--ignored")
	if err != nil {
		return nil, fmt.Errorf("git status: %w", err)
	}
	return gitparse.DirtyPorcelain(out), nil
}

func (r *Repo) SetGitConfig(key, value string) error {
	return r.setGitConfig("--local", key, value, "git config set")
}

func (r *Repo) SetGitConfigWorktree(key, value string) error {
	return r.setGitConfig("--worktree", key, value, "git config --worktree set")
}

func (r *Repo) setGitConfig(scope, key, value, errLabel string) error {
	if out, err := r.run.CombinedOutput("config", scope, key, value); err != nil {
		return fmt.Errorf("%s %s: %w\n%s", errLabel, key, err, out)
	}
	return nil
}

func (r *Repo) ReadGitConfigWorktree(key string) (string, error) {
	return r.getGitConfig([]string{"--worktree", "--get", key}, "git config --worktree get", key)
}

func (r *Repo) ReadGitConfig(key string) (string, error) {
	return r.getGitConfig([]string{"--local", key}, "git config get", key)
}

func (r *Repo) getGitConfig(args []string, errLabel, key string) (string, error) {
	out, err := r.run.Output(append([]string{"config"}, args...)...)
	if err != nil {
		return "", fmt.Errorf("%s %s: %w", errLabel, key, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// UnsetGitConfig removes a local git config key. Exit 5 (key never set) is success.
func (r *Repo) UnsetGitConfig(key string) error {
	out, err := r.run.CombinedOutput("config", "--local", "--unset", key)
	if err == nil {
		return nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 5 {
		return nil
	}
	return fmt.Errorf("git config unset %s: %w\n%s", key, err, out)
}

func (r *Repo) CommonGitDir() (string, error) {
	out, err := r.run.Output("rev-parse", "--git-common-dir")
	if err != nil {
		return "", fmt.Errorf("git rev-parse --git-common-dir: %w", err)
	}
	return gitparse.CommonDir(r.dir, out)
}

func (r *Repo) RevListCount(rangeSpec string) (int, error) {
	out, err := r.run.Output("rev-list", "--count", rangeSpec)
	if err != nil {
		return 0, fmt.Errorf("git rev-list --count %s: %w", rangeSpec, err)
	}
	n, convErr := strconv.Atoi(strings.TrimSpace(string(out)))
	if convErr != nil {
		return 0, fmt.Errorf("git rev-list --count %s: parse %q: %w", rangeSpec, strings.TrimSpace(string(out)), convErr)
	}
	return n, nil
}

func (r *Repo) LogRange(base, head string) ([]ports.LogEntry, error) {
	out, err := r.run.Output("log", base+".."+head, "--format="+gitparse.LogPretty, "--")
	if err != nil {
		return nil, fmt.Errorf("git log %s..%s: %w", base, head, err)
	}
	return gitparse.Log(out), nil
}

func (r *Repo) ListFilesAtCommit(sha string) ([]string, error) {
	out, err := r.run.Output("ls-tree", "-r", "--name-only", sha)
	if err != nil {
		return nil, fmt.Errorf("git ls-tree %s: %w", sha, err)
	}
	return gitparse.Lines(out), nil
}

func (r *Repo) ShowFileAtCommit(sha, path string) ([]byte, error) {
	out, err := r.run.Output("show", sha+":"+path)
	if err != nil {
		return nil, fmt.Errorf("git show %s:%s: %w", sha, path, err)
	}
	return out, nil
}

func (r *Repo) BlobExists(rev, path string) bool {
	return r.run.Run("cat-file", "-e", rev+":"+path) == nil
}

func (r *Repo) HeadSHA() (string, error) {
	out, err := r.run.Output("rev-parse", "HEAD")
	if err != nil {
		return "", fmt.Errorf("git rev-parse HEAD: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

func (r *Repo) DiffNameStatusRange(baseSHA, head string) ([]ports.DiffStatusEntry, error) {
	out, err := r.run.Output("diff", "--name-status", "-M", "-z", baseSHA, head)
	if err != nil {
		return nil, fmt.Errorf("git diff --name-status -M %s %s: %w", baseSHA, head, err)
	}
	return gitparse.NameStatusZ(out), nil
}

func (r *Repo) ResolveRevision(rev string) (string, error) {
	output, err := r.run.Output("rev-parse", "--verify", rev+"^{object}")
	if err != nil {
		return "", fmt.Errorf("failed to resolve revision %s: %w", rev, err)
	}
	return strings.TrimSpace(string(output)), nil
}

func (r *Repo) DiffNameOnlyRange(base, head string) ([]string, error) {
	output, err := r.run.Output("diff", "--name-only", "-z", base+"..."+head, "--")
	if err != nil {
		return nil, fmt.Errorf("failed to diff --name-only %s...%s: %w", base, head, err)
	}
	return gitparse.SplitNUL(output), nil
}

func (r *Repo) RevListReverse(rev string) ([]string, error) {
	out, err := r.run.Output("rev-list", "--reverse", rev)
	if err != nil {
		return nil, fmt.Errorf("git rev-list --reverse %s: %w", rev, err)
	}
	return gitparse.Lines(out), nil
}

func (r *Repo) CommitterUnixRange(rangeSpec string) ([]int64, error) {
	rangeSpec = strings.TrimSpace(rangeSpec)
	if rangeSpec == "" {
		return nil, fmt.Errorf("git log committer range: range is required")
	}
	out, err := r.run.Output("log", "--format=%ct", rangeSpec)
	if err != nil {
		return nil, fmt.Errorf("git log committer range %s: %w", rangeSpec, err)
	}
	return gitparse.CommitterUnix(rangeSpec, out)
}

func commitWalkConfigPins() []string {
	return []string{
		"-c", "log.diffMerges=separate",
		"-c", "log.showRoot=true",
		"-c", "core.quotePath=false",
		"-c", "color.ui=never",
		"-c", "color.diff=never",
		"-c", "log.decorate=false",
		"-c", "diff.renames=true",
		"-c", "diff.noprefix=false",
		"-c", "diff.relative=false",
	}
}

func (r *Repo) CommitWalkReverse(rev string) ([]ports.CommitWalkEntry, error) {
	rev = strings.TrimSpace(rev)
	if rev == "" {
		return nil, fmt.Errorf("git log commit walk: rev is required")
	}
	args := make([]string, 0, len(commitWalkConfigPins())+8)
	args = append(args, commitWalkConfigPins()...)
	args = append(args,
		"log",
		"-z",
		"--reverse",
		"--diff-merges=separate",
		"--root",
		"--name-only",
		"--format="+gitparse.WalkFormat,
		rev,
	)
	out, err := r.run.Output(args...)
	if err != nil {
		return nil, fmt.Errorf("git log commit walk %s: %w", rev, err)
	}
	entries, parseErr := gitparse.CommitWalk(out)
	if parseErr != nil {
		return nil, fmt.Errorf("parse commit walk %s: %w", rev, parseErr)
	}
	return entries, nil
}

func (r *Repo) IsAncestor(anc, desc string) (bool, error) {
	err := r.run.Run("merge-base", "--is-ancestor", anc, desc)
	if err == nil {
		return true, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return false, nil
	}
	return false, fmt.Errorf("git merge-base --is-ancestor %s %s: %w", anc, desc, err)
}

// FirstParent returns the first parent of sha. ok is false for a root commit.
func (r *Repo) FirstParent(sha string) (parent string, ok bool, err error) {
	out, runErr := r.run.Output("rev-parse", "--verify", sha+"^")
	if runErr != nil {
		var exitErr *exec.ExitError
		if errors.As(runErr, &exitErr) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("git rev-parse %s^: %w", sha, runErr)
	}
	p := strings.TrimSpace(string(out))
	if p == "" {
		return "", false, nil
	}
	return p, true, nil
}

func (r *Repo) UpdateRef(ref, sha string) error {
	out, err := r.run.CombinedOutput("update-ref", ref, sha)
	if err != nil {
		return fmt.Errorf("git update-ref %s %s: %w\n%s", ref, sha, err, out)
	}
	return nil
}

func (r *Repo) DeleteRef(ref string) error {
	if _, err := r.ResolveRevision(ref); err != nil {
		return nil
	}
	out, err := r.run.CombinedOutput("update-ref", "-d", ref)
	if err != nil {
		return fmt.Errorf("git update-ref -d %s: %w\n%s", ref, err, out)
	}
	return nil
}

func (r *Repo) FirstParentAfter(base, head string) ([]string, error) {
	out, err := r.run.Output("rev-list", "--first-parent", "--reverse", base+".."+head)
	if err != nil {
		return nil, fmt.Errorf("git rev-list --first-parent %s..%s: %w", base, head, err)
	}
	return gitparse.Lines(out), nil
}

func (r *Repo) DiffTwoDot(base, tip string) (string, error) {
	output, err := r.run.Output("diff", "--no-ext-diff", "--no-color", "--no-renames", base, tip, "--")
	if err != nil {
		return "", fmt.Errorf("failed to diff %s %s: %w", base, tip, err)
	}
	return string(output), nil
}

func (r *Repo) DiffNameOnlyTwoDot(base, tip string) ([]string, error) {
	output, err := r.run.Output("diff", "--name-only", "--no-renames", "-z", base, tip, "--")
	if err != nil {
		return nil, fmt.Errorf("failed to diff --name-only %s %s: %w", base, tip, err)
	}
	return gitparse.SplitNUL(output), nil
}

func (r *Repo) StablePatchID(diff string) (string, error) {
	if strings.TrimSpace(diff) == "" {
		return "", nil
	}
	out, err := r.run.OutputStdin(strings.NewReader(diff), "patch-id", "--stable")
	if err != nil {
		return "", fmt.Errorf("git patch-id --stable: %w", err)
	}
	fields := strings.Fields(string(out))
	if len(fields) == 0 {
		return "", nil
	}
	return fields[0], nil
}

func (r *Repo) CommitDiff(sha string) (string, error) {
	parent, ok, err := r.FirstParent(sha)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fmt.Errorf("commit %s has no first parent", sha)
	}
	return r.DiffTwoDot(parent, sha)
}

func (r *Repo) TreeEntry(rev, path string) (mode, oid string, err error) {
	out, runErr := r.run.Output("ls-tree", "-z", rev, "--", path)
	if runErr != nil {
		return "", "", fmt.Errorf("git ls-tree %s -- %s: %w", rev, path, runErr)
	}
	return gitparse.TreeEntry(rev, path, out)
}
