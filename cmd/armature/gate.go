package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/scullxbones/armature/internal/adapters"
	"github.com/scullxbones/armature/internal/config"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/spf13/cobra"
)

func newGateCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "gate",
		Short: "Run configured quality-gate profiles and record evidence",
	}
	cmd.AddCommand(newGateRunCmd())
	return cmd
}

func newGateRunCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "run <profile>",
		Short: "Execute a configured gate profile and append evidence",
		Long: `Execute the command declared for <profile> in the tracked gates.json
at the invoking checkout root, stream output to a log file, and append a
gate-evidence op to the invoking worker's own log.

Profile name "full" is reserved as the publish profile. The command, HEAD,
and cleanliness checks use the invoking checkout (--repo or the current
directory), not the parent repo. A working tree that is dirty before the
command, or that the command dirties, still runs but records the result as
uncommitted (not citable). Repos with no gates.json (or an empty map) get
a clear error — armature does not infer make/Go.

The command is taken from the blob at HEAD:gates.json, not the worktree
file, so skip-worktree cannot substitute a different command.

A porcelain !! path is exempt only when git check-ignore names a source
that is a tracked file at HEAD (typically a committed .gitignore). Local
excludes (.git/info/exclude, core.excludesFile, XDG/global gitignore)
are not in Delivery.Diff and mark the run uncommitted.

The dirty check recurses into populated submodules with
--ignore-submodules=none --untracked-files=all. A gitlink directory that
has files but no .git is dirty. skip-worktree and assume-unchanged
(ls-files -v tags S or lowercase) are walked in the superproject and
populated submodules. The gate git client pins --work-tree/--git-dir
from the filesystem .git so GIT_WORK_TREE, GIT_DIR, and core.worktree
cannot point the check at a clean export.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runGateProfile(cmd, args[0])
		},
	}
}

// runGateProfile prints the lines RunGate returns. The session methods are the
// effects; RunGate decides the order and the messages.
func runGateProfile(cmd *cobra.Command, profile string) error {
	s := &gateSession{cmd: cmd}
	env := envFrom(cmd)
	stdout, stderr, err, skip := ops.RunGate(
		profile,
		config.GatesFileName,
		envLookup(env, "GITHUB_ACTIONS"),
		envLookup(env, "GITHUB_RUN_ID"),
		envLookup(env, "GITHUB_REPOSITORY"),
		s.now,
		s.head,
		s.show,
		s.dirty,
		s.worker,
		s.openLog,
		s.run,
		s.readLog,
		s.record,
	)
	if stdout != "" {
		_, _ = fmt.Fprint(cmd.OutOrStdout(), stdout)
	}
	if stderr != "" {
		_, _ = fmt.Fprint(cmd.ErrOrStderr(), stderr)
	}
	if skip {
		return skipCommandFailure(err)
	}
	return err
}

type gateSession struct {
	cmd      *cobra.Command
	ctx      *config.Context
	checkout string
	git      *adapters.Client
	logFile  *os.File
	ready    bool
}

func (s *gateSession) ensure() {
	if s.ready {
		return
	}
	s.ctx = currentCtx(s.cmd)
	s.checkout = invocationRepoPath(s.cmd)
	s.git = gitIsolatedAt(s.cmd, s.checkout)
	s.ready = true
}

func (s *gateSession) now() int64 {
	return time.Now().Unix()
}

func (s *gateSession) head() (string, error) {
	s.ensure()
	return s.git.ResolveRevision("HEAD")
}

func (s *gateSession) show(sha string) ([]byte, bool, error) {
	s.ensure()
	blob, err := s.git.ShowFileAtCommit(sha, config.GatesFileName)
	if err != nil {
		if isAbsentAtCommit(err) {
			return nil, true, nil
		}
		return nil, false, err
	}
	return blob, false, nil
}

func (s *gateSession) dirty() (bool, error) {
	s.ensure()
	return gateTreeUncommitted(s.git)
}

func (s *gateSession) worker() (string, string, error) {
	s.ensure()
	return resolveWorkerAndLogCmd(s.cmd)
}

func (s *gateSession) openLog(profile string) (string, io.WriteCloser, error) {
	s.ensure()
	f, path, err := createGateLog(s.ctx.IssuesDir, profile)
	if err != nil {
		return "", nil, err
	}
	s.logFile = f
	return path, f, nil
}

func (s *gateSession) run(command []string) error {
	stdout := io.MultiWriter(s.cmd.OutOrStdout(), s.logFile)
	stderr := io.MultiWriter(s.cmd.ErrOrStderr(), s.logFile)
	_, err := adapters.RunProcess(s.cmd.Context(), s.checkout, command, stdout, stderr)
	return err
}

func (s *gateSession) readLog(path string) ([]byte, string, error) {
	if err := s.logFile.Sync(); err != nil {
		return nil, "", fmt.Errorf("flush gate log: %w", err)
	}
	logBytes, err := os.ReadFile(path) //nolint:gosec // path is the gate log this command just created
	if err != nil {
		return nil, "", fmt.Errorf("read gate log: %w", err)
	}
	absLog, err := filepath.Abs(path)
	if err != nil {
		return nil, "", fmt.Errorf("resolve gate log path: %w", err)
	}
	return logBytes, absLog, nil
}

func (s *gateSession) record(workerID, logPath string, ev ops.GateEvidence) error {
	var gc ops.GitCommitter
	if s.ctx.WorktreePath != "" {
		gc = gitIsolatedAt(s.cmd, s.ctx.WorktreePath)
	}
	return ops.AppendGateEvidenceAndCommit(armIO(), logPath, s.ctx.WorktreePath, workerID, ev, gc)
}

func gateTreeUncommitted(git *adapters.Client) (bool, error) {
	entries, err := git.DirtyEntriesIncludingSubmodules()
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if isArmatureStatePath(entry.Path) && (entry.OldPath == "" || isArmatureStatePath(entry.OldPath)) {
			continue
		}
		if entry.Ignored {
			exempt, err := ignoreSourceTrackedAtHEAD(git, entry.Path)
			if err != nil {
				return false, err
			}
			if exempt {
				continue
			}
		}
		return true, nil
	}
	concealed, err := git.IndexConcealmentEntries()
	if err != nil {
		return false, err
	}
	for _, path := range concealed {
		if isArmatureStatePath(path) {
			continue
		}
		return true, nil
	}
	return false, nil
}

func isArmatureStatePath(path string) bool {
	return path == ".armature" || strings.HasPrefix(path, ".armature/")
}

func ignoreSourceTrackedAtHEAD(git *adapters.Client, path string) (bool, error) {
	src, ignored, err := git.CheckIgnoreSource(path)
	if err != nil {
		return false, err
	}
	if !ignored || src == "" || strings.HasPrefix(src, ".git/") || filepath.IsAbs(src) {
		return false, nil
	}
	_, err = git.ShowFileAtCommit("HEAD", src)
	if err != nil {
		if isAbsentAtCommit(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func isAbsentAtCommit(err error) bool {
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		return false
	}
	msg := string(ee.Stderr)
	return strings.Contains(msg, "does not exist") || strings.Contains(msg, "exists on disk, but not in")
}

func createGateLog(issuesDir, profile string) (*os.File, string, error) {
	dir := filepath.Join(issuesDir, "gates")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, "", fmt.Errorf("create gate log dir: %w", err)
	}
	name := fmt.Sprintf("%s-%d.log", profile, time.Now().UnixNano())
	path := filepath.Join(dir, name)
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600) //nolint:gosec // path is under issuesDir/gates; profile is charset-validated
	if err != nil {
		return nil, "", fmt.Errorf("create gate log: %w", err)
	}
	return f, path, nil
}
