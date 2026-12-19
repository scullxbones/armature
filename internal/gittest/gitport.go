package gittest

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/scullxbones/armature/internal/gitoid"
	"github.com/scullxbones/armature/internal/gitparse"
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

func (r *Repo) CurrentBranch() (string, error) {
	output, err := r.output("rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", fmt.Errorf("failed to get current branch: %w", err)
	}
	return strings.TrimSpace(string(output)), nil
}

func (r *Repo) MergeBase(rev1, rev2 string) (string, error) {
	output, err := r.output("merge-base", rev1, rev2)
	if err != nil {
		return "", fmt.Errorf("failed to find merge-base of %s and %s: %w", rev1, rev2, err)
	}
	return strings.TrimSpace(string(output)), nil
}

func (r *Repo) DirtyEntries() ([]ports.DirtyEntry, error) {
	out, err := r.output("status", "--porcelain", "--ignored")
	if err != nil {
		return nil, fmt.Errorf("git status: %w", err)
	}
	return gitparse.DirtyPorcelain(out), nil
}

func (r *Repo) CheckIgnoreSource(path string) (string, bool, error) {
	out, err := r.output("check-ignore", "-v", "--no-index", "--", path)
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return "", false, nil
		}
		return "", false, fmt.Errorf("git check-ignore: %w", err)
	}
	return parseCheckIgnoreSource(string(out)), true, nil
}

func parseCheckIgnoreSource(raw string) string {
	line := strings.TrimSpace(raw)
	if i := strings.IndexByte(line, '\t'); i >= 0 {
		line = line[:i]
	}
	for i := 0; i < len(line)-2; i++ {
		if line[i] != ':' || line[i+1] < '0' || line[i+1] > '9' {
			continue
		}
		j := i + 1
		for j < len(line) && line[j] >= '0' && line[j] <= '9' {
			j++
		}
		if j < len(line) && line[j] == ':' {
			return line[:i]
		}
	}
	return line
}

func (r *Repo) SetGitConfig(key, value string) error {
	return r.setGitConfig("--local", key, value, "git config set")
}

func (r *Repo) SetGitConfigWorktree(key, value string) error {
	return r.setGitConfig("--worktree", key, value, "git config --worktree set")
}

func (r *Repo) setGitConfig(scope, key, value, errLabel string) error {
	if out, err := r.cmd("config", scope, key, value).CombinedOutput(); err != nil {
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
	out, err := r.cmd(append([]string{"config"}, args...)...).Output()
	if err != nil {
		return "", fmt.Errorf("%s %s: %w", errLabel, key, err)
	}
	return strings.TrimSpace(string(out)), nil
}

func (r *Repo) UnsetGitConfig(key string) error {
	out, err := r.cmd("config", "--local", "--unset", key).CombinedOutput()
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
	out, err := r.output("rev-parse", "--git-common-dir")
	if err != nil {
		return "", fmt.Errorf("git rev-parse --git-common-dir: %w", err)
	}
	return gitparse.CommonDir(r.dir, out)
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

func (r *Repo) RevListCount(rangeSpec string) (int, error) {
	out, err := r.output("rev-list", "--count", rangeSpec)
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
	out, err := r.output("log", base+".."+head, "--format="+gitparse.LogPretty, "--")
	if err != nil {
		return nil, fmt.Errorf("git log %s..%s: %w", base, head, err)
	}
	return gitparse.Log(out), nil
}

func (r *Repo) ListFilesAtCommit(sha string) ([]string, error) {
	out, err := r.output("ls-tree", "-r", "--name-only", sha)
	if err != nil {
		return nil, fmt.Errorf("git ls-tree %s: %w", sha, err)
	}
	return gitparse.Lines(out), nil
}

func (r *Repo) ShowFileAtCommit(sha, path string) ([]byte, error) {
	out, err := r.output("show", sha+":"+path)
	if err != nil {
		return nil, fmt.Errorf("git show %s:%s: %w", sha, path, err)
	}
	return out, nil
}

func (r *Repo) BlobExists(rev, path string) bool {
	return r.cmd("cat-file", "-e", rev+":"+path).Run() == nil
}

func (r *Repo) HeadSHA() (string, error) {
	out, err := r.output("rev-parse", "HEAD")
	if err != nil {
		return "", fmt.Errorf("git rev-parse HEAD: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

func (r *Repo) DiffNameStatusRange(baseSHA, head string) ([]ports.DiffStatusEntry, error) {
	out, err := r.output("diff", "--name-status", "-M", "-z", baseSHA, head)
	if err != nil {
		return nil, fmt.Errorf("git diff --name-status -M %s %s: %w", baseSHA, head, err)
	}
	return gitparse.NameStatusZ(out), nil
}

func (r *Repo) ResolveRevision(rev string) (string, error) {
	output, err := r.output("rev-parse", "--verify", rev+"^{object}")
	if err != nil {
		return "", fmt.Errorf("failed to resolve revision %s: %w", rev, err)
	}
	return strings.TrimSpace(string(output)), nil
}

func (r *Repo) DiffNameOnlyRange(base, head string) ([]string, error) {
	output, err := r.output("diff", "--name-only", "-z", base+"..."+head, "--")
	if err != nil {
		return nil, fmt.Errorf("failed to diff --name-only %s...%s: %w", base, head, err)
	}
	return gitparse.SplitNUL(output), nil
}

func (r *Repo) RevListReverse(rev string) ([]string, error) {
	out, err := r.output("rev-list", "--reverse", rev)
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
	out, err := r.output("log", "--format=%ct", rangeSpec)
	if err != nil {
		return nil, fmt.Errorf("git log committer range %s: %w", rangeSpec, err)
	}
	return gitparse.CommitterUnix(rangeSpec, out)
}

func (r *Repo) IsAncestor(anc, desc string) (bool, error) {
	err := r.cmd("merge-base", "--is-ancestor", anc, desc).Run()
	if err == nil {
		return true, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return false, nil
	}
	return false, fmt.Errorf("git merge-base --is-ancestor %s %s: %w", anc, desc, err)
}

func (r *Repo) UpdateRef(ref, sha string) error {
	out, err := r.cmd("update-ref", ref, sha).CombinedOutput()
	if err != nil {
		return fmt.Errorf("git update-ref %s %s: %w\n%s", ref, sha, err, out)
	}
	return nil
}

func (r *Repo) DeleteRef(ref string) error {
	if _, err := r.ResolveRevision(ref); err != nil {
		return nil
	}
	out, err := r.cmd("update-ref", "-d", ref).CombinedOutput()
	if err != nil {
		return fmt.Errorf("git update-ref -d %s: %w\n%s", ref, err, out)
	}
	return nil
}

func (r *Repo) FirstParentAfter(base, head string) ([]string, error) {
	out, err := r.output("rev-list", "--first-parent", "--reverse", base+".."+head)
	if err != nil {
		return nil, fmt.Errorf("git rev-list --first-parent %s..%s: %w", base, head, err)
	}
	return gitparse.Lines(out), nil
}

func (r *Repo) DiffTwoDot(base, tip string) (string, error) {
	output, err := r.output("diff", "--no-ext-diff", "--no-color", "--no-renames", base, tip, "--")
	if err != nil {
		return "", fmt.Errorf("failed to diff %s %s: %w", base, tip, err)
	}
	return string(output), nil
}

func (r *Repo) DiffNameOnlyTwoDot(base, tip string) ([]string, error) {
	output, err := r.output("diff", "--name-only", "--no-renames", "-z", base, tip, "--")
	if err != nil {
		return nil, fmt.Errorf("failed to diff --name-only %s %s: %w", base, tip, err)
	}
	return gitparse.SplitNUL(output), nil
}

func (r *Repo) StablePatchID(diff string) (string, error) {
	if strings.TrimSpace(diff) == "" {
		return "", nil
	}
	cmd := r.cmd("patch-id", "--stable")
	cmd.Stdin = strings.NewReader(diff)
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git patch-id --stable: %w", err)
	}
	fields := strings.Fields(string(out))
	if len(fields) == 0 {
		return "", nil
	}
	return fields[0], nil
}

func (r *Repo) firstParent(sha string) (string, bool, error) {
	out, runErr := r.cmd("rev-parse", "--verify", sha+"^").Output()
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

func (r *Repo) CommitDiff(sha string) (string, error) {
	parent, ok, err := r.firstParent(sha)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fmt.Errorf("commit %s has no first parent", sha)
	}
	return r.DiffTwoDot(parent, sha)
}

func (r *Repo) TreeEntry(rev, path string) (string, string, error) {
	out, runErr := r.output("ls-tree", "-z", rev, "--", path)
	if runErr != nil {
		return "", "", fmt.Errorf("git ls-tree %s -- %s: %w", rev, path, runErr)
	}
	return gitparse.TreeEntry(rev, path, out)
}

func (r *Repo) CommitWalkReverse(rev string) ([]ports.CommitWalkEntry, error) {
	rev = strings.TrimSpace(rev)
	if rev == "" {
		return nil, fmt.Errorf("git log commit walk: rev is required")
	}
	args := []string{
		"-c", "log.diffMerges=separate",
		"-c", "log.showRoot=true",
		"-c", "core.quotePath=false",
		"-c", "color.ui=never",
		"-c", "color.diff=never",
		"-c", "log.decorate=false",
		"-c", "diff.renames=true",
		"-c", "diff.noprefix=false",
		"-c", "diff.relative=false",
		"log", "-z", "--reverse", "--diff-merges=separate", "--root", "--name-only",
		"--format=" + gitparse.WalkFormat,
		rev,
	}
	out, err := r.output(args...)
	if err != nil {
		return nil, fmt.Errorf("git log commit walk %s: %w", rev, err)
	}
	entries, parseErr := gitparse.CommitWalk(out)
	if parseErr != nil {
		return nil, fmt.Errorf("parse commit walk %s: %w", rev, parseErr)
	}
	return entries, nil
}

func (r *Repo) BeginFilesBatch() (ports.BlobBatch, error) {
	cmd := r.cmd("cat-file", "--batch")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("git cat-file --batch stdin: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close() //nolint:errcheck // best-effort abort before start
		return nil, fmt.Errorf("git cat-file --batch stdout: %w", err)
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close() //nolint:errcheck // best-effort abort before start
		return nil, fmt.Errorf("git cat-file --batch start: %w", err)
	}
	return &filesBatch{cmd: cmd, stdin: stdin, reader: bufio.NewReader(stdout)}, nil
}

type filesBatch struct {
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	reader *bufio.Reader
	closed bool
}

func (s *filesBatch) Read(ref ports.BlobRef) (ports.BlobResult, error) {
	if s == nil || s.closed {
		return ports.BlobResult{}, fmt.Errorf("git cat-file --batch: session closed")
	}
	line := ref.Rev + ":" + ref.Path + "\n"
	if _, err := io.WriteString(s.stdin, line); err != nil {
		return ports.BlobResult{}, fmt.Errorf("git cat-file --batch write %s:%s: %w", ref.Rev, ref.Path, err)
	}
	res, err := readCatFileBatchItem(s.reader)
	if err != nil {
		return ports.BlobResult{}, fmt.Errorf("git cat-file --batch read %s:%s: %w", ref.Rev, ref.Path, err)
	}
	return res, nil
}

func (s *filesBatch) Close() error {
	if s == nil || s.closed {
		return nil
	}
	s.closed = true
	_ = s.stdin.Close() //nolint:errcheck // closing writer signals EOF to cat-file
	if err := s.cmd.Wait(); err != nil {
		return fmt.Errorf("git cat-file --batch: %w", err)
	}
	return nil
}

func readCatFileBatchItem(rd *bufio.Reader) (ports.BlobResult, error) {
	header, err := rd.ReadBytes('\n')
	if err != nil {
		return ports.BlobResult{}, err
	}
	line := strings.TrimSuffix(string(header), "\n")
	if strings.HasSuffix(line, " missing") {
		return ports.BlobResult{OK: false}, nil
	}
	fields := strings.Fields(line)
	if len(fields) < 3 || !gitoid.Valid(fields[0]) {
		return ports.BlobResult{}, fmt.Errorf("bad cat-file header %q", line)
	}
	size, err := strconv.Atoi(fields[len(fields)-1])
	if err != nil || size < 0 {
		return ports.BlobResult{}, fmt.Errorf("bad cat-file size in %q: %w", line, err)
	}
	content := make([]byte, size)
	if _, err := io.ReadFull(rd, content); err != nil {
		return ports.BlobResult{}, err
	}
	if _, err := rd.ReadByte(); err != nil {
		return ports.BlobResult{}, err
	}
	return ports.BlobResult{Content: content, OK: true}, nil
}
