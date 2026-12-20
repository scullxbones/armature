package adapters

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/scullxbones/armature/internal/gitparse"
	"github.com/scullxbones/armature/internal/gitrun"
	"github.com/scullxbones/armature/internal/ports"
	"github.com/scullxbones/armature/internal/redact"
)

type Client struct {
	repoPath       string
	isolateEnv     bool
	environ        []string
	networkTimeout time.Duration
}

const (
	gitContentionMaxAttempts = 3
	gitContentionBackoff     = 100 * time.Millisecond

	// defaultGitNetworkTimeout bounds short remote probes (ops-backup,
	// FetchBranchToRef, CreateOrphanBranch's single-ref fetch) so a stalled
	// origin fail-closes instead of hanging the CLI.
	defaultGitNetworkTimeout = 15 * time.Second

	// defaultGitPublishNetworkTimeout bounds Push and FetchAndRebase's
	// `git fetch origin`. Those transfer whatever history origin has; the 15s
	// probe budget would fail a healthy slow link. Thirty minutes still
	// fail-closes a blackholed origin and stays above a normal push or fetch
	// that succeeds today. WithNetworkTimeout overrides it.
	defaultGitPublishNetworkTimeout = 30 * time.Minute

	// gitNetworkWaitDelay bounds how long Wait may block on stuck pipes after
	// Cancel kills the network git process group (git-remote-http children).
	gitNetworkWaitDelay = 1 * time.Second

	// armatureTmpNS holds per-call restore-plan staging refs inside the user's
	// clone. Network ops run here so git resolves clone config natively; the
	// namespace is never refs/remotes/origin/* or a user branch.
	armatureTmpNS = "refs/armature-tmp"

	actionsBotName  = "github-actions[bot]"
	actionsBotEmail = "41898282+github-actions[bot]@users.noreply.github.com"
)

func New(repoPath string) *Client {
	return &Client{repoPath: repoPath}
}

// NewIsolated is like New but the child git process binds to the checkout
// at repoPath: env overrides (GIT_DIR / GIT_WORK_TREE / …) are stripped and
// --git-dir/--work-tree are pinned from the filesystem .git (not
// core.worktree or rev-parse --show-toplevel).
func NewIsolated(repoPath string) *Client {
	return &Client{repoPath: repoPath, isolateEnv: true}
}

// WithEnviron overlays the git child environment (including PATH for LookPath).
// A nil/empty slice leaves the process environment in place.
func (c *Client) WithEnviron(environ []string) *Client {
	if c == nil {
		return nil
	}
	cp := *c
	cp.environ = append([]string(nil), environ...)
	return &cp
}

// WithNetworkTimeout sets the deadline for network git calls (ops-backup remote
// probes, FetchBranchToRef, Push, FetchAndRebase). Zero restores each call's
// default (probe budget or the longer publish budget).
func (c *Client) WithNetworkTimeout(d time.Duration) *Client {
	if c == nil {
		return nil
	}
	cp := *c
	cp.networkTimeout = d
	return &cp
}

func (c *Client) effectiveNetworkTimeout() time.Duration {
	if c != nil && c.networkTimeout > 0 {
		return c.networkTimeout
	}
	return defaultGitNetworkTimeout
}

func (c *Client) cmd(args ...string) *exec.Cmd {
	return c.cmdContext(context.Background(), args...)
}

// CommandGit builds a git command. A nil/empty environ, or an environ whose
// PATH matches the process PATH, uses exec.Command("git") (ErrDot protected).
// Custom PATH resolution runs only when PATH is an explicit overlay.
func CommandGit(ctx context.Context, environ []string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", args...) //nolint:gosec // G204: git plus caller-built args
	if len(environ) == 0 {
		return cmd
	}
	cmd.Env = append([]string(nil), environ...)
	path := envValFold(environ, "PATH")
	if path == "" || path == envValFold(os.Environ(), "PATH") {
		return cmd
	}
	applyOverlayLookPath(cmd, environ, path)
	return cmd
}

func applyOverlayLookPath(cmd *exec.Cmd, environ []string, pathList string) {
	lp, err := lookPathOnConfig(pathList, "git", lookPathConfig{
		windows: runtime.GOOS == "windows",
		pathext: envValFold(environ, "PATHEXT"),
	})
	if lp != "" {
		cmd.Path = lp
	}
	if err != nil {
		cmd.Err = err
	}
}

// GIT_TERMINAL_PROMPT=0 prevents git from blocking on credential prompts.
func (c *Client) cmdContext(ctx context.Context, args ...string) *exec.Cmd {
	// maintenance.auto=false (and gc.auto=0 for older git) prevent git from
	// forking "git maintenance run --auto --detach" on commit-like commands.
	// That detached process can outlive this git invocation and still be
	// writing under .git when a caller (e.g. a test's t.TempDir() cleanup)
	// tries to remove the repo, causing intermittent "directory not empty"
	// failures.
	prefix := []string{"-C", c.repoPath, "-c", "maintenance.auto=false", "-c", "gc.auto=0"}
	if c.isolateEnv {
		if gitDir, workTree, err := resolveIsolatedGitDirs(c.repoPath); err == nil {
			prefix = []string{
				"--git-dir=" + gitDir,
				"--work-tree=" + workTree,
				"-C", c.repoPath,
				"-c", "maintenance.auto=false",
				"-c", "gc.auto=0",
			}
		}
	}
	prefix = append(prefix, args...)
	cmd := CommandGit(ctx, c.environ, prefix...)
	env := cmd.Env
	if len(env) == 0 {
		env = os.Environ()
	} else {
		env = append([]string(nil), env...)
	}
	if c.isolateEnv {
		env = gitrun.StripOverrides(env)
	}
	env = append(env,
		"LC_ALL=C",
		"LANG=C",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_EDITOR=true",
		"GIT_ASKPASS=true",
	)
	cmd.Env = env
	if len(args) > 0 && args[0] == "commit" {
		c.applyActionsBotIdentity(ctx, cmd)
	}
	return cmd
}

// applyActionsBotIdentity supplies the GitHub Actions bot author only when
// this process is Actions and git has no author ident. A configured name
// or GIT_AUTHOR_* is left alone, and nothing is written to git config.
func (c *Client) applyActionsBotIdentity(ctx context.Context, cmd *exec.Cmd) {
	if c == nil || cmd == nil || !strings.EqualFold(strings.TrimSpace(envValFold(cmd.Env, "GITHUB_ACTIONS")), "true") {
		return
	}
	if identFromEnv(cmd.Env) || c.authorIdentConfigured(ctx) {
		return
	}
	cmd.Env = stripEnvKeys(cmd.Env, "GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL")
	cmd.Env = append(cmd.Env,
		"GIT_AUTHOR_NAME="+actionsBotName,
		"GIT_AUTHOR_EMAIL="+actionsBotEmail,
		"GIT_COMMITTER_NAME="+actionsBotName,
		"GIT_COMMITTER_EMAIL="+actionsBotEmail,
	)
}

func identFromEnv(env []string) bool {
	return strings.TrimSpace(envValFold(env, "GIT_AUTHOR_NAME")) != "" &&
		strings.TrimSpace(envValFold(env, "GIT_AUTHOR_EMAIL")) != ""
}

func (c *Client) authorIdentConfigured(ctx context.Context) bool {
	out, err := c.cmdContext(ctx, "var", "GIT_AUTHOR_IDENT").Output()
	return err == nil && strings.TrimSpace(string(out)) != ""
}

func resolveIsolatedGitDirs(start string) (gitDir, workTree string, err error) {
	abs, err := filepath.Abs(start)
	if err != nil {
		return "", "", err
	}
	cur := abs
	for {
		gd, wt, ok, walkErr := gitDirAt(cur)
		if walkErr != nil {
			return "", "", walkErr
		}
		if ok {
			return gd, wt, nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", "", fmt.Errorf("no .git above %s", abs)
		}
		cur = parent
	}
}

func gitDirAt(dir string) (gitDir, workTree string, ok bool, err error) {
	p := filepath.Join(dir, ".git")
	info, err := os.Lstat(p)
	if err != nil {
		if os.IsNotExist(err) {
			return "", "", false, nil
		}
		return "", "", false, err
	}
	if info.IsDir() {
		return p, dir, true, nil
	}
	data, err := readStateFile(p)
	if err != nil {
		return "", "", false, err
	}
	line := strings.TrimSpace(string(data))
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = strings.TrimSpace(line[:i])
	}
	const prefix = "gitdir: "
	if !strings.HasPrefix(line, prefix) {
		return "", "", false, fmt.Errorf("invalid .git file at %s", p)
	}
	raw := strings.TrimSpace(strings.TrimPrefix(line, prefix))
	if raw == "" {
		return "", "", false, fmt.Errorf("empty gitdir in %s", p)
	}
	if !filepath.IsAbs(raw) {
		raw = filepath.Join(dir, raw)
	}
	return filepath.Clean(raw), dir, true, nil
}

// Toplevel returns the top-level working directory of the git repository (or
// worktree) containing the client's repoPath, via `git rev-parse
// --show-toplevel`. Unlike a manual .git-file stat, this resolves correctly
// even when repoPath is a subdirectory of the worktree: git itself walks up
// parent directories to find the enclosing repository, so this works from
// any nesting depth.
func (c *Client) Toplevel() (string, error) {
	cmd := c.cmd("rev-parse", "--show-toplevel")
	output, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("failed to resolve worktree top level: %w", err)
	}
	return strings.TrimSpace(string(output)), nil
}

func (c *Client) IsWorkingTreeDirty() (bool, error) {
	entries, err := c.DirtyEntries()
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if !entry.Untracked && !entry.Ignored {
			return true, nil
		}
	}
	return false, nil
}

func (c *Client) DirtyEntriesIncludingSubmodules() ([]DirtyEntry, error) {
	return c.dirtyEntriesRecursive("")
}

func (c *Client) dirtyEntriesRecursive(prefix string) ([]DirtyEntry, error) {
	entries, err := c.dirtyEntries("-c", "diff.ignoreSubmodules=none", "status", "--porcelain", "--ignored", "--ignore-submodules=none", "--untracked-files=all")
	if err != nil {
		return nil, err
	}
	if prefix != "" {
		for i := range entries {
			entries[i].Path = filepath.Join(prefix, entries[i].Path)
			if entries[i].OldPath != "" {
				entries[i].OldPath = filepath.Join(prefix, entries[i].OldPath)
			}
		}
	}
	if err := c.eachGitlink(prefix, func(sub *Client, childPrefix, subDir string) error {
		if !populatedSubmodule(subDir) {
			if nonEmptyDir(subDir) {
				entries = append(entries, DirtyEntry{Path: childPrefix})
			}
			return nil
		}
		inner, err := sub.dirtyEntriesRecursive(childPrefix)
		if err != nil {
			return err
		}
		entries = append(entries, inner...)
		return nil
	}); err != nil {
		return nil, err
	}
	return entries, nil
}

func (c *Client) dirtyEntries(args ...string) ([]DirtyEntry, error) {
	cmd := c.cmd(args...)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git status: %w", err)
	}
	return gitparse.DirtyPorcelain(out), nil
}

// IndexConcealmentEntries returns tracked paths whose index flags hide
// worktree mutations from `git status`: skip-worktree (tag S) or
// assume-unchanged (lowercase tag under `ls-files -v`). Populated
// submodules are walked so an inner skip-worktree file is not invisible
// behind a superproject gitlink.
func (c *Client) IndexConcealmentEntries() ([]string, error) {
	return c.indexConcealmentRecursive("")
}

func (c *Client) indexConcealmentRecursive(prefix string) ([]string, error) {
	cmd := c.cmd("ls-files", "-v")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git ls-files -v: %w", err)
	}
	var paths []string
	for line := range strings.SplitSeq(strings.TrimRight(string(out), "\n"), "\n") {
		if len(line) < 3 || line[1] != ' ' {
			continue
		}
		tag := line[0]
		if tag != 'S' && (tag < 'a' || tag > 'z') {
			continue
		}
		rel := line[2:]
		if prefix != "" {
			rel = filepath.Join(prefix, rel)
		}
		paths = append(paths, rel)
	}
	if err := c.eachGitlink(prefix, func(sub *Client, childPrefix, subDir string) error {
		if !populatedSubmodule(subDir) {
			return nil
		}
		inner, err := sub.indexConcealmentRecursive(childPrefix)
		if err != nil {
			return err
		}
		paths = append(paths, inner...)
		return nil
	}); err != nil {
		return nil, err
	}
	return paths, nil
}

func (c *Client) eachGitlink(prefix string, visit func(sub *Client, childPrefix, subDir string) error) error {
	gitlinks, err := c.gitlinkPaths()
	if err != nil {
		return err
	}
	for _, gl := range gitlinks {
		childPrefix := gl
		if prefix != "" {
			childPrefix = filepath.Join(prefix, gl)
		}
		subDir := filepath.Join(c.repoPath, gl)
		if err := visit(c.child(subDir), childPrefix, subDir); err != nil {
			return err
		}
	}
	return nil
}

func (c *Client) gitlinkPaths() ([]string, error) {
	cmd := c.cmd("ls-files", "-s")
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git ls-files -s: %w", err)
	}
	var paths []string
	for line := range strings.SplitSeq(strings.TrimRight(string(out), "\n"), "\n") {
		if !strings.HasPrefix(line, "160000 ") {
			continue
		}
		tab := strings.IndexByte(line, '\t')
		if tab < 0 || tab+1 >= len(line) {
			continue
		}
		paths = append(paths, line[tab+1:])
	}
	return paths, nil
}

func populatedSubmodule(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

func nonEmptyDir(dir string) bool {
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return false
	}
	f, err := openState(dir)
	if err != nil {
		return false
	}
	names, err := f.Readdirnames(1)
	closeErr := f.Close()
	return err == nil && closeErr == nil && len(names) > 0
}

func (c *Client) child(repoPath string) *Client {
	return &Client{repoPath: repoPath, isolateEnv: c.isolateEnv, environ: c.environ}
}

// CheckIgnoreSource reports whether path is ignored and, if so, the
// check-ignore -v source (e.g. ".gitignore" or an absolute exclude file).
func (c *Client) CheckIgnoreSource(path string) (string, bool, error) {
	cmd := c.cmd("check-ignore", "-v", "--no-index", "--", path)
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == 1 {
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

func isBenignEmptyRepoRmError(output []byte) bool {
	return strings.Contains(string(output), "did not match any files")
}

// CreateOrphanBranch creates an orphan branch (no parent commits) with a single empty commit.
// If the branch already exists locally, this is a no-op.
// If the branch exists on origin but not locally, creates a local tracking branch from origin.
// Otherwise, creates a new orphan branch with an empty commit.
func (c *Client) CreateOrphanBranch(branch string) error {
	check := c.cmd("rev-parse", "--verify", branch+"^{commit}")
	if err := check.Run(); err == nil {
		return nil
	}

	// Fetch after git clone --single-branch so origin/<branch> exists locally.
	// Failure is non-fatal: the orphan path below still runs.
	fetchCmd, _, cancelFetch := c.networkCmd("fetch", "origin", "+refs/heads/"+branch+":refs/remotes/origin/"+branch)
	defer cancelFetch()
	if fetchErr := fetchCmd.Run(); fetchErr != nil {
		cancelFetch()
	}

	remoteBranch := "origin/" + branch
	remoteCheck := c.cmd("rev-parse", "--verify", remoteBranch+"^{commit}")
	if err := remoteCheck.Run(); err == nil {
		createCmd := c.cmd("branch", branch, remoteBranch)
		if out, err := createCmd.CombinedOutput(); err != nil {
			return fmt.Errorf("git branch %s from %s: %w\n%s", branch, remoteBranch, err, out)
		}
		return nil
	}

	dirty, err := c.IsWorkingTreeDirty()
	if err != nil {
		return fmt.Errorf("check working tree: %w", err)
	}
	if dirty {
		return fmt.Errorf("working tree is dirty (contains uncommitted changes): please commit or stash your changes before running bootstrap")
	}

	// On detached HEAD, --abbrev-ref returns the literal string "HEAD".
	headCmd := c.cmd("rev-parse", "--abbrev-ref", "HEAD")
	headOut, err := headCmd.Output()
	if err != nil {
		return fmt.Errorf("get current branch: %w", err)
	}
	priorBranch := strings.TrimSpace(string(headOut))

	if priorBranch == "HEAD" {
		shaCmd := c.cmd("rev-parse", "HEAD")
		shaOut, err := shaCmd.Output()
		if err != nil {
			return fmt.Errorf("get current commit SHA: %w", err)
		}
		priorBranch = strings.TrimSpace(string(shaOut))
	}

	orphanCmd := c.cmd("checkout", "--orphan", branch)
	if out, err := orphanCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git checkout --orphan %s: %w\n%s", branch, err, out)
	}
	// Clear the index. On an empty repo there's nothing tracked to remove and
	// git reports "pathspec '.' did not match any files" — that's expected and
	// safe to ignore. Any other failure means the index may still hold stale
	// entries, which would get committed onto the new orphan branch, so treat
	// it as fatal and restore the prior branch.
	rmCmd := c.cmd("rm", "-rf", "--quiet", ".")
	if rmOut, rmErr := rmCmd.CombinedOutput(); rmErr != nil && !isBenignEmptyRepoRmError(rmOut) {
		return c.failAfterOrphanOp(priorBranch, rmErr, rmOut, "git rm -rf . on orphan branch")
	}
	commitCmd := c.cmd("commit", "--no-verify", "--allow-empty", "-m", "chore: init armature issues branch")
	if out, err := commitCmd.CombinedOutput(); err != nil {
		return c.failAfterOrphanOp(priorBranch, err, out, "git commit on orphan branch")
	}

	// Return to the original branch by name (not `checkout -` which may fail on fresh repos)
	restore := c.cmd("checkout", priorBranch)
	if out, err := restore.CombinedOutput(); err != nil {
		return fmt.Errorf("git checkout %s: %w\n%s", priorBranch, err, out)
	}
	return nil
}

func (c *Client) failAfterOrphanOp(priorBranch string, opErr error, out []byte, op string) error {
	if restoreErr := c.cmd("checkout", priorBranch).Run(); restoreErr != nil {
		return fmt.Errorf("%s failed: %w; then failed to restore to %s: %w\n%s", op, opErr, priorBranch, restoreErr, out)
	}
	return fmt.Errorf("%s: %w\n%s", op, opErr, out)
}

// AddWorktree adds a linked worktree for an existing branch at the given path.
// A live worktree at that path is a no-op. A stale .git pointer left behind by a
// failed rollback is removed so Git can register a usable replacement.
func (c *Client) AddWorktree(branch, path string) error {
	gitFile := filepath.Join(path, ".git")
	if _, err := os.Stat(gitFile); err == nil {
		check := c.cmd("-C", path, "rev-parse", "--is-inside-work-tree")
		if err := check.Run(); err == nil {
			return nil
		}
		if err := os.Remove(gitFile); err != nil {
			return fmt.Errorf("remove stale worktree pointer %s: %w", gitFile, err)
		}
	}
	cmd := c.cmd("worktree", "add", path, branch)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git worktree add: %w\n%s", err, out)
	}
	return nil
}

func (c *Client) CommitWorktreeOp(relPath, message string) error {
	if out, err := c.runMutatingWithRetry("git add "+relPath, "add", relPath); err != nil {
		return fmt.Errorf("%s", enhanceGitLockfileError(
			fmt.Sprintf("git add %s: %v\n%s", relPath, err, out),
			string(out),
		))
	}

	diff := c.cmd("diff", "--cached", "--quiet")
	if err := diff.Run(); err == nil {
		return nil
	}

	if out, err := c.runMutatingWithRetry("git commit", "commit", "-m", message); err != nil {
		return fmt.Errorf("git commit: %w\n%s", err, out)
	}
	return nil
}

func (c *Client) runMutatingWithRetry(label string, args ...string) ([]byte, error) {
	var lastOut []byte
	var lastErr error
	for attempt := 1; attempt <= gitContentionMaxAttempts; attempt++ {
		cmd := c.cmd(args...)
		out, err := cmd.CombinedOutput()
		if err == nil {
			return out, nil
		}
		lastOut, lastErr = out, err
		if !isGitContentionError(string(out)) || attempt == gitContentionMaxAttempts {
			break
		}
		time.Sleep(gitContentionBackoff)
	}
	if isGitContentionError(string(lastOut)) {
		return lastOut, fmt.Errorf("%s failed after %d contention retries: %w\n"+
			"Action: another process updated git state concurrently; retry the arm command or run lanes with distinct slots",
			label, gitContentionMaxAttempts, lastErr)
	}
	return lastOut, lastErr
}

func isGitContentionError(out string) bool {
	lower := strings.ToLower(out)
	return strings.Contains(lower, "index.lock") ||
		strings.Contains(lower, "cannot lock ref") ||
		strings.Contains(lower, "another git process seems to be running") ||
		(strings.Contains(lower, "is at") && strings.Contains(lower, "expected"))
}

func enhanceGitLockfileError(base, out string) string {
	if strings.Contains(out, "index.lock") && strings.Contains(strings.ToLower(out), "read-only file system") {
		return base + "\nHint: sandbox blocked git lockfile writes (.git/worktrees/*/index.lock). Re-run this arm command with elevated permissions/approval."
	}
	return base
}

func (c *Client) Push(branch string) error {
	if branch == "" || strings.HasPrefix(branch, "-") || strings.ContainsAny(branch, " \t\r\n") {
		return fmt.Errorf("refusing unsafe push refspec")
	}
	cmd, ctx, cancel := c.withPublishDeadline().networkCmd("push", "origin", branch)
	defer cancel()
	out, err := cmd.CombinedOutput()
	out, err = networkResult(ctx, out, err)
	if err != nil {
		return safeNetworkErr(err, "git push origin %s: %v\n%s", branch, err, out)
	}
	return nil
}

func (c *Client) FetchAndRebase(branch string) error {
	fetch, ctx, cancel := c.withPublishDeadline().networkCmd("fetch", "origin")
	defer cancel()
	out, err := fetch.CombinedOutput()
	out, err = networkResult(ctx, out, err)
	if err != nil {
		return safeNetworkErr(err, "git fetch origin: %v\n%s", err, out)
	}
	rebase := c.cmd("rebase", "origin/"+branch)
	out, err = rebase.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git rebase origin/%s: %w\n%s", branch, err, out)
	}
	return nil
}

type safeNetworkErrValue struct {
	safe  string
	cause error
}

func (e safeNetworkErrValue) Error() string { return e.safe }
func (e safeNetworkErrValue) Unwrap() error { return e.cause }

func safeNetworkErr(cause error, format string, args ...any) error {
	return safeNetworkErrValue{
		safe:  redact.Secrets(fmt.Sprintf(format, args...)),
		cause: cause,
	}
}

func remoteRefMissingText(s string) bool {
	return ports.IsRemoteRefMissing(errors.New(s))
}

// FetchTrackingRefWithoutMovingHEAD updates refs/remotes/origin/<branch> from origin without
// moving the local branch.
func (c *Client) FetchTrackingRefWithoutMovingHEAD(branch string) error {
	return c.FetchBranchToRef(branch, "refs/remotes/origin/"+branch)
}

// FetchBranchToRef force-fetches origin refs/heads/<branch> into dstRef without
// moving HEAD. dstRef is the full destination ref (caller-chosen) so concurrent
// ops-backup runs can avoid sharing refs/remotes/origin/_armature.
//
// Empty --refmap= disables the remote's configured refspec: without it,
// `git fetch origin +refs/heads/_armature:<per-run>` also updates
// refs/remotes/origin/_armature and races under concurrency ("cannot lock ref").
// The explicit refspec still writes dstRef (including when dstRef is the
// conventional tracking tip via FetchTrackingRefWithoutMovingHEAD).
func (c *Client) FetchBranchToRef(branch, dstRef string) error {
	branch = strings.TrimSpace(branch)
	dstRef = strings.TrimSpace(dstRef)
	if branch == "" || dstRef == "" {
		return fmt.Errorf("fetch branch to ref: branch and destination ref are required")
	}
	return c.fetchOriginRefSpec("+refs/heads/"+branch+":"+dstRef, branch)
}

// FetchPullHead force-fetches origin refs/pull/<pr>/head into
// refs/armature/pull/<pr>/head and returns its SHA (ADR 0026 R1). After a
// squash merge the tip may exist only on that pull ref.
func (c *Client) FetchPullHead(pr string) (string, error) {
	pr = strings.TrimSpace(pr)
	if pr == "" {
		return "", fmt.Errorf("fetch pull head: PR number is required")
	}
	for _, r := range pr {
		if r < '0' || r > '9' {
			return "", fmt.Errorf("fetch pull head: PR number %q must be digits", pr)
		}
	}
	src := "refs/pull/" + pr + "/head"
	dst := "refs/armature/pull/" + pr + "/head"
	if err := c.fetchOriginRefSpec("+"+src+":"+dst, src); err != nil {
		return "", err
	}
	sha, err := c.ResolveRevision(dst)
	if err != nil {
		return "", fmt.Errorf("resolve fetched pull head %s: %w", dst, err)
	}
	return sha, nil
}

func (c *Client) fetchOriginRefSpec(spec, label string) error {
	// Fail-fast if origin has no URL; fetch addresses the named remote so
	// remote.origin.* (proxy, tagOpt, …) applies and multi-valued URLs stay
	// first-wins (git fetch by name). Do not -c remote.origin.url= — that
	// appends a value and does not override.
	remoteURL, err := c.firstRemoteURL("origin")
	if err != nil {
		return fmt.Errorf("fetch origin ref: %w", err)
	}
	return c.withStagingLock(func() error {
		cmd, ctx, cancel := c.networkCmd("fetch", "--no-tags", "--no-write-fetch-head", "--refmap=", "origin", spec)
		defer cancel()
		out, fetchErr := cmd.CombinedOutput()
		out, fetchErr = networkResult(ctx, out, fetchErr)
		if fetchErr != nil {
			outStr := string(out)
			missing := remoteRefMissingText(outStr) || remoteRefMissingText(fetchErr.Error())
			wrapped := safeNetworkErr(fetchErr,
				"git fetch origin %s (first-url %s): %v\n%s", label, remoteURL, fetchErr, outStr)
			if missing {
				return fmt.Errorf("%w: %w", ErrRemoteRefMissing, wrapped)
			}
			return wrapped
		}
		return nil
	})
}

func (c *Client) withPublishDeadline() *Client {
	if c == nil || c.networkTimeout > 0 {
		return c
	}
	return c.WithNetworkTimeout(defaultGitPublishNetworkTimeout)
}

// networkCmd is the only owner of remote-network git (fetch, push, ls-remote,
// pull, clone, and probes of a named remote). It applies the deadline,
// process-group cancel, and WaitDelay. Pass the remote by name so
// remote.<name>.* applies inside the clone; do not -c remote.<name>.url=
// (git appends a value and does not override). When GITHUB_TOKEN is set and
// origin is https://github.com/…, auth is appended for that command only via
// GIT_CONFIG_COUNT / KEY_N / VALUE_N at the next free index (Git ≥2.31;
// never -c, never .git/config; never overwrite inherited GIT_CONFIG_*).
// Caller must defer cancel().
func (c *Client) networkCmd(args ...string) (*exec.Cmd, context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(context.Background(), c.effectiveNetworkTimeout())
	cmd := c.cmdContext(ctx, args...)
	c.applyEphemeralGitHubHTTPAuth(cmd)
	configureNetworkCmd(cmd)
	return cmd, ctx, cancel
}

// applyEphemeralGitHubHTTPAuth appends GIT_CONFIG_* on cmd so git sees a
// host-scoped http.extraHeader for github.com only. GitHub's git HTTPS
// endpoint rejects Authorization: Bearer ("invalid credentials"); the value
// is basic base64(x-access-token:TOKEN), the same scheme actions/checkout
// uses. The raw token is removed from the child env and is never placed in
// cmd.Args or .git/config. Inherited GIT_CONFIG_KEY_N / VALUE_N entries are
// preserved: COUNT is read and the auth pair is written at the next free index.
func (c *Client) applyEphemeralGitHubHTTPAuth(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	token := c.githubToken()
	if token == "" {
		return
	}
	remoteURL, err := c.firstRemoteURL("origin")
	if err != nil {
		return
	}
	host, ok := httpsGitHubHost(remoteURL)
	if !ok {
		return
	}
	key := "http.https://" + host + "/.extraHeader"
	val := gitHubHTTPAuthHeader(token)
	env := cmd.Env
	if len(env) == 0 {
		env = os.Environ()
	} else {
		env = append([]string(nil), env...)
	}
	idx := nextGitConfigIndex(env)
	env = stripEnvKeys(env, "GIT_CONFIG_COUNT", "GITHUB_TOKEN")
	env = append(env,
		"GIT_CONFIG_COUNT="+strconv.Itoa(idx+1),
		"GIT_CONFIG_KEY_"+strconv.Itoa(idx)+"="+key,
		"GIT_CONFIG_VALUE_"+strconv.Itoa(idx)+"="+val,
	)
	cmd.Env = env
}

// nextGitConfigIndex returns the next free GIT_CONFIG_* slot from environ's
// GIT_CONFIG_COUNT (0 when unset/invalid). Callers append KEY_N/VALUE_N at
// that index and set COUNT to index+1 so inherited entries survive.
func nextGitConfigIndex(environ []string) int {
	raw := strings.TrimSpace(envValFold(environ, "GIT_CONFIG_COUNT"))
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func httpsGitHubHost(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil {
		return "", false
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return "", false
	}
	host := strings.ToLower(u.Hostname())
	if host != "github.com" {
		return "", false
	}
	return "github.com", true
}

func stripEnvKeys(environ []string, keys ...string) []string {
	drop := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		drop[k] = struct{}{}
	}
	out := make([]string, 0, len(environ))
	for _, e := range environ {
		name, _, ok := strings.Cut(e, "=")
		if ok {
			if _, skip := drop[name]; skip {
				continue
			}
		}
		out = append(out, e)
	}
	return out
}

func gitHubHTTPAuthHeader(token string) string {
	return "AUTHORIZATION: basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token))
}

func (c *Client) githubToken() string {
	if c != nil && len(c.environ) > 0 {
		if v := strings.TrimSpace(envValFold(c.environ, "GITHUB_TOKEN")); v != "" {
			return v
		}
	}
	return strings.TrimSpace(envValFold(os.Environ(), "GITHUB_TOKEN"))
}

// networkResult keeps a deadline visible when process-group kill turns it into
// "signal: killed". Successful runs (nil err) are unchanged.
func networkResult(ctx context.Context, out []byte, err error) ([]byte, error) {
	if err != nil && ctx != nil && ctx.Err() != nil {
		return out, fmt.Errorf("%w: %v", ctx.Err(), err)
	}
	return out, err
}

func (c *Client) LogBranch(branch string, n int) ([]LogEntry, error) {
	if strings.HasPrefix(branch, "-") {
		return nil, fmt.Errorf("invalid branch %q", branch)
	}
	args := []string{"log", branch, "--format=" + gitparse.LogPretty}
	if n > 0 {
		args = append(args, fmt.Sprintf("-n%d", n))
	}
	// git log BRANCH -- disambiguates a branch name that collides with a path
	// ("ambiguous argument").
	args = append(args, "--")
	return c.gitLogEntries("git log "+branch, args...)
}

func (c *Client) gitLogEntries(errPrefix string, args ...string) ([]LogEntry, error) {
	out, err := c.cmd(args...).Output()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", errPrefix, err)
	}
	return gitparse.Log(out), nil
}

func (c *Client) MoveWorktree(oldPath, newPath string) error {
	cmd := c.cmd("worktree", "move", oldPath, newPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git worktree move %s %s: %w\n%s", oldPath, newPath, err, out)
	}
	return nil
}

// RemoveWorktree removes a linked worktree at the given path without forcing
// deletion. Git therefore rejects dirty tracked or untracked content, which
// preserves work until an operator deliberately resolves it.
func (c *Client) RemoveWorktree(path string) error {
	cmd := c.cmd("worktree", "remove", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git worktree remove %s: %w\n%s", path, err, out)
	}
	return nil
}

// RemovePartiallyProvisionedWorktree forcibly removes the exact worktree path
// that claim created while rolling back a failed provision. Lifecycle teardown
// must use RemoveWorktree so it cannot discard worker changes.
func (c *Client) RemovePartiallyProvisionedWorktree(path string) error {
	cmd := c.cmd("worktree", "remove", "--force", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("force-remove partial worktree %s: %w\n%s", path, err, out)
	}
	return nil
}

func (c *Client) ResetHard(ref string) error {
	cmd := c.cmd("reset", "--hard", ref)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git reset --hard %s: %w\n%s", ref, err, out)
	}
	return nil
}

func (c *Client) AddPaths(paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	args := append([]string{"add", "--"}, paths...)
	out, err := c.runMutatingWithRetry("git add -- <paths>", args...)
	if err != nil {
		return fmt.Errorf("git add paths: %w\n%s", err, out)
	}
	return nil
}

// RemoveTree removes a path from both the git index and the working tree using
// "git rm -r". Unlike RemoveFromIndex (which uses --cached to preserve the
// working-tree copy), this deletes the files on disk too — used to clear a
// stale tracked subtree whose contents have already been copied elsewhere.
// Returns nil (no-op) if the path is not tracked.
func (c *Client) RemoveTree(path string) error {
	cmd := c.cmd("rm", "-r", "--quiet", "--", path)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if strings.Contains(string(out), "did not match any files") ||
			strings.Contains(string(out), "pathspec") {
			return nil
		}
		return fmt.Errorf("git rm -r %s: %w\n%s", path, err, out)
	}
	return nil
}

// RemoveFromIndex removes a path from the git index using "git rm --cached".
// This is used to mark tracked files/directories for deletion without deleting
// the working tree files. An untracked path is a no-op (--ignore-unmatch), but
// any other failure — a locked or unwritable index, say — is returned, so a
// caller cannot mistake a still-tracked path for a successful untrack.
func (c *Client) RemoveFromIndex(path string) error {
	cmd := c.cmd("rm", "-r", "--cached", "--quiet", "--ignore-unmatch", "--", path)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("git rm -r --cached %s: %w\n%s", path, err, out)
	}
	return nil
}

// RestoreIndexFromHEAD puts the given repository-relative paths back into the
// index as they are at HEAD, without touching the working tree. Used to undo
// a `git rm --cached` when the follow-up commit fails, so a retry still sees
// the paths as tracked instead of as dangling staged deletions.
func (c *Client) RestoreIndexFromHEAD(paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	args := append([]string{"reset", "-q", "HEAD", "--"}, paths...)
	out, err := c.cmd(args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("git reset HEAD -- <paths>: %w\n%s", err, out)
	}
	return nil
}

func (c *Client) StagedPaths() ([]string, error) {
	out, err := c.cmd("diff", "--cached", "--name-only", "-z").Output()
	if err != nil {
		return nil, fmt.Errorf("git diff --cached --name-only: %w", err)
	}
	return gitparse.SplitNUL(out), nil
}

func (c *Client) IsTracked(path string) bool {
	cmd := c.cmd("ls-files", path)
	out, err := cmd.Output()
	return err == nil && len(out) > 0
}

func (c *Client) CommitPathsNoVerify(message string, paths ...string) error {
	args := append([]string{"commit", "--no-verify", "-m", message, "--"}, paths...)
	cmd := c.cmd(args...)
	out, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	if strings.Contains(string(out), "nothing to commit") ||
		strings.Contains(string(out), "nothing added to commit") {
		return nil
	}
	return fmt.Errorf("git commit: %w\n%s", err, out)
}

// CommitWithMessage creates a commit with the given message. Returns an error
// if there is nothing staged to commit.
func (c *Client) CommitWithMessage(message string) error {
	diff := c.cmd("diff", "--cached", "--quiet")
	if err := diff.Run(); err == nil {
		return fmt.Errorf("nothing to commit: index is clean")
	}
	out, err := c.runMutatingWithRetry("git commit", "commit", "-m", message)
	if err != nil {
		return fmt.Errorf("git commit: %w\n%s", err, out)
	}
	return nil
}

// CommitIndexNoVerify commits whatever is currently staged. It
// takes no pathspec, unlike CommitPathsNoVerify, because a path-scoped commit
// re-reads those paths from the working tree and so cannot record an index-only
// change such as a `git rm --cached` removal of a file that stays on disk.
// No-op (nil) when the index is clean.
func (c *Client) CommitIndexNoVerify(message string) error {
	if err := c.cmd("diff", "--cached", "--quiet").Run(); err == nil {
		return nil
	}
	out, err := c.runMutatingWithRetry("git commit", "commit", "--no-verify", "-m", message)
	if err != nil {
		return fmt.Errorf("git commit --no-verify: %w\n%s", err, out)
	}
	return nil
}

func (c *Client) DiffRange(base, head string) (string, error) {
	cmd := c.cmd("diff", base+"..."+head, "--")
	output, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("failed to diff range %s...%s: %w", base, head, err)
	}
	return string(output), nil
}

func (c *Client) initTempBare(errPrefix string) (bare string, bareClient *Client, release func(), err error) {
	workDir, releaseWork, err := c.beginArmatureWorkDir()
	if err != nil {
		return "", nil, nil, fmt.Errorf("%s: temp bare: %w", errPrefix, err)
	}
	bare = filepath.Join(workDir, "bare.git")
	if out, initErr := c.cmd("init", "--bare", bare).CombinedOutput(); initErr != nil {
		releaseWork()
		return "", nil, nil, fmt.Errorf("git init --bare: %w\n%s", initErr, out)
	}
	return bare, New(bare).WithEnviron(c.environ), releaseWork, nil
}

// BundleCreateAdvertised writes a git bundle at outputPath that advertises
// advertiseRef at tipSHA. Objects are pushed by tip SHA into a throwaway bare
// repo so the working repository never grows a shared staging ref (concurrent
// snapshots cannot cross-wire tips or delete mid-push).
func (c *Client) BundleCreateAdvertised(outputPath, tipSHA, advertiseRef string) error {
	outputPath = strings.TrimSpace(outputPath)
	tipSHA = strings.TrimSpace(tipSHA)
	advertiseRef = strings.TrimSpace(advertiseRef)
	if outputPath == "" || tipSHA == "" || advertiseRef == "" {
		return fmt.Errorf("bundle create: output, tip, and advertise ref are required")
	}
	absOut, err := filepath.Abs(outputPath)
	if err != nil {
		return fmt.Errorf("bundle create: abs output: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(absOut), 0o750); err != nil {
		return fmt.Errorf("bundle create: mkdir: %w", err)
	}

	bare, bareClient, releaseBare, err := c.initTempBare("bundle create")
	if err != nil {
		return err
	}
	defer releaseBare()

	spec := tipSHA + ":" + advertiseRef
	// gitnetallow: bundle-create-local-bare-push local bare path under armature-tmp-work, not a named remote
	if out, pushErr := c.cmd("push", bare, spec).CombinedOutput(); pushErr != nil {
		return fmt.Errorf("git push bare %s: %w\n%s", spec, pushErr, out)
	}

	if out, bundleErr := bareClient.cmd("bundle", "create", absOut, advertiseRef).CombinedOutput(); bundleErr != nil {
		return fmt.Errorf("git bundle create: %w\n%s", bundleErr, out)
	}
	return nil
}

// BundleListHeads returns ref names advertised by a git bundle (second field of
// git bundle list-heads).
func (c *Client) BundleListHeads(bundlePath string) ([]string, error) {
	bundlePath = strings.TrimSpace(bundlePath)
	if bundlePath == "" {
		return nil, fmt.Errorf("bundle list-heads: path required")
	}
	abs, err := filepath.Abs(bundlePath)
	if err != nil {
		return nil, fmt.Errorf("bundle list-heads: abs: %w", err)
	}
	out, err := c.cmd("bundle", "list-heads", abs).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("git bundle list-heads: %w\n%s", err, out)
	}
	lines := gitparse.Lines(out)
	refs := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		refs = append(refs, fields[1])
	}
	return refs, nil
}

// BundleVerifyRestorable confirms a bundle advertises wantRef and that its
// object pack is fetchable. list-heads / `git bundle verify` only read the
// header — a truncated pack can still look green there when the working repo
// already has the objects — so this fetches into a throwaway bare repo.
func (c *Client) BundleVerifyRestorable(bundlePath, wantRef string) error {
	bundlePath = strings.TrimSpace(bundlePath)
	wantRef = strings.TrimSpace(wantRef)
	if bundlePath == "" || wantRef == "" {
		return fmt.Errorf("bundle verify: path and advertise ref are required")
	}
	refs, err := c.BundleListHeads(bundlePath)
	if err != nil {
		return err
	}
	found := false
	for _, ref := range refs {
		if ref == wantRef {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("bundle verify: bundle does not advertise %s (got %v)", wantRef, refs)
	}

	abs, err := filepath.Abs(bundlePath)
	if err != nil {
		return fmt.Errorf("bundle verify: abs: %w", err)
	}
	_, bareClient, releaseBare, err := c.initTempBare("bundle verify")
	if err != nil {
		return err
	}
	defer releaseBare()
	spec := "+" + wantRef + ":" + wantRef
	// gitnetallow: bundle-verify-local-fetch absolute bundle file into a throwaway local bare, not a remote URL
	if out, fetchErr := bareClient.cmd("fetch", "--no-tags", abs, spec).CombinedOutput(); fetchErr != nil {
		return fmt.Errorf("git fetch bundle into verify bare %s: %w\n%s", spec, fetchErr, out)
	}
	return nil
}

// RestoreEvidence compares the published ops tip to a bundle tip inside the
// user's clone. Network probes (ls-remote + origin fetch) run with -C <clone>
// so git resolves scopes, worktree config, includes, insteadOf, and helpers
// natively. Isolation is per-call refs under refs/armature-tmp/<run-id>/
// (never refs/remotes/origin/* or user branches). Staging uses a live-pid
// lease. Crash leftovers are swept at the next run start without touching
// concurrent live nonces.
//
// Origin absence is structural: ls-remote reports no exact refname match →
// missing (git patterns can suffix-match peers like
// refs/heads/archive/refs/heads/_armature — those must not count as exists).
// Unreachable origin / other failures return err (fail-closed). Network probes
// address the named origin remote so remote.origin.* applies; multi-valued
// remote URLs stay first-wins (do not -c remote.origin.url= — that appends).
func (c *Client) RestoreEvidence(
	bundlePath, advertiseRef, opsBranch string,
) (originMissing bool, originTip, recovered string, originAncOfRecovered, recoveredAncOfOrigin bool, err error) {
	bundlePath = strings.TrimSpace(bundlePath)
	advertiseRef = strings.TrimSpace(advertiseRef)
	opsBranch = strings.TrimSpace(opsBranch)
	if bundlePath == "" || advertiseRef == "" || opsBranch == "" {
		return false, "", "", false, false, fmt.Errorf("restore evidence: bundle, advertise ref, and branch are required")
	}
	remoteRef := "refs/heads/" + opsBranch

	tmpNS, releaseTmp, tmpErr := c.beginArmatureTmpNS()
	if tmpErr != nil {
		return false, "", "", false, false, fmt.Errorf("restore evidence: temp ref ns: %w", tmpErr)
	}
	defer releaseTmp()
	bundleTmp := tmpNS + "/bundle"
	originTmp := tmpNS + "/origin"

	remoteURL, urlErr := c.firstRemoteURL("origin")
	if urlErr != nil {
		return false, "", "", false, false, fmt.Errorf("restore evidence: origin URL: %w", urlErr)
	}

	_, exists, lsErr := c.lsRemoteRef("origin", remoteRef)
	if lsErr != nil {
		return false, "", "", false, false, safeNetworkErr(lsErr,
			"restore evidence: ls-remote origin %s (first-url %s) failed (fail-closed): %v",
			remoteRef, remoteURL, lsErr)
	}

	absBundle, absErr := filepath.Abs(bundlePath)
	if absErr != nil {
		return false, "", "", false, false, fmt.Errorf("restore evidence: abs bundle: %w", absErr)
	}

	unlockStaging, lockErr := c.acquireStagingLock()
	if lockErr != nil {
		return false, "", "", false, false, fmt.Errorf("restore evidence: staging lock: %w", lockErr)
	}
	defer unlockStaging()

	bundleSpec := "+" + advertiseRef + ":" + bundleTmp
	// gitnetallow: restore-local-bundle-fetch absolute bundle file into refs/armature-tmp; origin fetch stays on networkCmd
	if out, fetchErr := c.cmd("fetch", "--no-tags", "--no-write-fetch-head", "--refmap=", absBundle, bundleSpec).CombinedOutput(); fetchErr != nil {
		return false, "", "", false, false, fmt.Errorf("restore evidence: load bundle: %w\n%s", fetchErr, out)
	}
	recovered, err = c.ResolveRevision(bundleTmp)
	if err != nil {
		return false, "", "", false, false, fmt.Errorf("restore evidence: resolve recovered tip: %w", err)
	}
	if recovered == "" {
		return false, "", "", false, false, fmt.Errorf("restore evidence: resolve recovered tip: empty SHA")
	}
	if !exists {
		return true, "", recovered, false, false, nil
	}

	originSpec := "+" + remoteRef + ":" + originTmp
	cmd, ctx, cancel := c.networkCmd("fetch", "--no-tags", "--no-write-fetch-head", "--refmap=", "origin", originSpec)
	defer cancel()
	out, fetchErr := cmd.CombinedOutput()
	out, fetchErr = networkResult(ctx, out, fetchErr)
	if fetchErr != nil {
		return false, "", "", false, false, safeNetworkErr(fetchErr,
			"restore evidence: fetch origin %s (first-url %s) failed (fail-closed): %v\n%s",
			remoteRef, remoteURL, fetchErr, out)
	}
	originTip, err = c.ResolveRevision(originTmp)
	if err != nil {
		return false, "", "", false, false, fmt.Errorf("restore evidence: resolve origin tip: %w", err)
	}
	if originTip == "" {
		return false, "", "", false, false, fmt.Errorf("restore evidence: resolve origin tip: empty SHA")
	}

	originAncOfRecovered, err = c.IsAncestor(originTip, recovered)
	if err != nil {
		return false, "", "", false, false, fmt.Errorf("restore evidence: ancestry: %w", err)
	}
	recoveredAncOfOrigin, err = c.IsAncestor(recovered, originTip)
	if err != nil {
		return false, "", "", false, false, fmt.Errorf("restore evidence: ancestry: %w", err)
	}
	return false, originTip, recovered, originAncOfRecovered, recoveredAncOfOrigin, nil
}

// lsRemoteRef reports whether the named remote advertises an exact refname.
// Exit 0 + no exact match (empty stdout, or only pattern/suffix peers) means
// reachable remote, ref absent. Non-zero exit (unreachable, auth, …) is an
// error. Parsing goes through exactRefFromPatternOutput — the shared class
// helper for every ls-remote / for-each-ref pattern existence probe. The
// remote operand is always the name so remote.<name>.* applies; multi-valued
// URLs stay first-wins.
func (c *Client) lsRemoteRef(name, ref string) (sha string, exists bool, err error) {
	cmd, ctx, cancel := c.networkCmd("ls-remote", "--refs", name, ref)
	defer cancel()
	out, runErr := cmd.CombinedOutput()
	out, runErr = networkResult(ctx, out, runErr)
	if runErr != nil {
		return "", false, safeNetworkErr(runErr, "git ls-remote %s %s: %v\n%s", name, ref, runErr, out)
	}
	sha, exists, err = exactRefFromPatternOutput(string(out), ref)
	if err != nil {
		return "", false, fmt.Errorf("git ls-remote %s %s: %w", name, ref, err)
	}
	return sha, exists, nil
}

// firstRemoteURL returns the first configured remote.<name>.url. Git fetch /
// ls-remote use the first URL when a remote has multiple; `git config --get`
// returns the last — callers that need one shared URL must use this.
func (c *Client) firstRemoteURL(name string) (string, error) {
	out, err := c.cmd("config", "--get-all", "remote."+name+".url").CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git config remote.%s.url: %w\n%s", name, err, out)
	}
	for _, line := range strings.Split(string(out), "\n") {
		url := strings.TrimSpace(line)
		if url != "" {
			return url, nil
		}
	}
	return "", fmt.Errorf("git config remote.%s.url: empty URL", name)
}
