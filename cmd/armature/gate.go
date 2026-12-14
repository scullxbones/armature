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

// runGateProfile parses nothing beyond the profile argument. It loads checkout
// facts, asks ops.PlanGateRun what to do, and performs that one effect.
func runGateProfile(cmd *cobra.Command, profile string) error {
	session := &gateSession{
		cmd: cmd,
		facts: ops.GateRunFacts{
			Profile:   profile,
			GatesFile: config.GatesFileName,
		},
	}
	defer session.closeLog()
	for {
		done, err := session.apply(ops.PlanGateRun(session.facts))
		if done || err != nil {
			return err
		}
	}
}

type gateSession struct {
	cmd      *cobra.Command
	ctx      *config.Context
	checkout string
	git      *adapters.Client
	logFile  *os.File
	workerID string
	logPath  string
	ready    bool
	facts    ops.GateRunFacts
}

func (s *gateSession) apply(plan ops.GateRunPlan) (bool, error) {
	switch {
	case plan.ResolveHead:
		return false, s.resolveHead()
	case plan.LoadBlob:
		s.loadBlob()
		return false, nil
	case plan.CheckDirty:
		return false, s.markDirty(false)
	case plan.ResolveWorker:
		return false, s.resolveWorker()
	case plan.CreateLog:
		return false, s.createLog()
	case plan.Run:
		s.run(plan.Command)
		return false, nil
	case plan.RecheckDirty:
		return false, s.markDirty(true)
	case plan.RecheckHead:
		return false, s.recheckHead()
	case plan.ReadLog:
		return false, s.readLog()
	case plan.Record:
		return false, s.record(plan.Evidence)
	default:
		return true, s.finish(plan)
	}
}

func (s *gateSession) ensure() {
	if s.ready {
		return
	}
	s.ctx = currentCtx(s.cmd)
	s.checkout = invocationRepoPath(s.cmd)
	s.git = gitIsolatedAt(s.cmd, s.checkout)
	env := envFrom(s.cmd)
	s.facts.GitHubActions = envLookup(env, "GITHUB_ACTIONS")
	s.facts.ActionsRunID = envLookup(env, "GITHUB_RUN_ID")
	s.facts.ActionsRepository = envLookup(env, "GITHUB_REPOSITORY")
	s.ready = true
}

func (s *gateSession) resolveHead() error {
	s.ensure()
	sha, err := s.git.ResolveRevision("HEAD")
	if err != nil {
		return fmt.Errorf("resolve HEAD: %w", err)
	}
	s.facts.HeadSHA = sha
	s.facts.HeadResolved = true
	return nil
}

func (s *gateSession) loadBlob() {
	blob, err := s.git.ShowFileAtCommit(s.facts.HeadSHA, config.GatesFileName)
	s.facts.LoadAttempted = true
	if err != nil {
		if isAbsentAtCommit(err) {
			s.facts.Profiles = map[string][]string{}
			return
		}
		s.facts.LoadErr = err
		return
	}
	gates, err := config.ParseGates(blob)
	if err != nil {
		s.facts.LoadErr = err
		return
	}
	s.facts.Profiles = gateCommands(gates)
}

func gateCommands(gates map[string]config.GateConfig) map[string][]string {
	out := make(map[string][]string, len(gates))
	for name, gate := range gates {
		out[name] = append([]string(nil), gate.Command...)
	}
	return out
}

func (s *gateSession) markDirty(recheck bool) error {
	dirty, err := gateTreeUncommitted(s.git)
	if err != nil {
		if recheck {
			return fmt.Errorf("recheck working tree: %w", err)
		}
		return fmt.Errorf("check working tree: %w", err)
	}
	if recheck {
		s.facts.AfterDirty = dirty
		s.facts.DirtyRechecked = true
		return nil
	}
	s.facts.BeforeDirty = dirty
	s.facts.DirtyChecked = true
	return nil
}

func (s *gateSession) resolveWorker() error {
	workerID, logPath, err := resolveWorkerAndLogCmd(s.cmd)
	if err != nil {
		return err
	}
	s.workerID = workerID
	s.logPath = logPath
	s.facts.WorkerResolved = true
	return nil
}

func (s *gateSession) createLog() error {
	logFile, logFilePath, err := createGateLog(s.ctx.IssuesDir, s.facts.Profile)
	if err != nil {
		return err
	}
	s.logFile = logFile
	s.facts.LogFilePath = logFilePath
	s.facts.LogCreated = true
	return nil
}

func (s *gateSession) run(command []string) {
	stdout := io.MultiWriter(s.cmd.OutOrStdout(), s.logFile)
	stderr := io.MultiWriter(s.cmd.ErrOrStderr(), s.logFile)
	s.facts.Start = time.Now().Unix()
	_, runErr := adapters.RunProcess(s.cmd.Context(), s.checkout, command, stdout, stderr)
	s.facts.End = time.Now().Unix()
	s.facts.Ran = true
	s.facts.RunErr = runErr
}

func (s *gateSession) recheckHead() error {
	sha, err := s.git.ResolveRevision("HEAD")
	if err != nil {
		return fmt.Errorf("recheck HEAD: %w", err)
	}
	s.facts.AfterHEAD = sha
	s.facts.HeadRechecked = true
	return nil
}

func (s *gateSession) readLog() error {
	if err := s.logFile.Sync(); err != nil {
		return fmt.Errorf("flush gate log: %w", err)
	}
	logBytes, err := os.ReadFile(s.facts.LogFilePath)
	if err != nil {
		return fmt.Errorf("read gate log: %w", err)
	}
	absLog, err := filepath.Abs(s.facts.LogFilePath)
	if err != nil {
		return fmt.Errorf("resolve gate log path: %w", err)
	}
	s.facts.LogBytes = logBytes
	s.facts.AbsLog = absLog
	s.facts.LogRead = true
	return nil
}

func (s *gateSession) record(ev ops.GateEvidence) error {
	var gc ops.GitCommitter
	if s.ctx.WorktreePath != "" {
		gc = gitIsolatedAt(s.cmd, s.ctx.WorktreePath)
	}
	if err := ops.AppendGateEvidenceAndCommit(armIO(), s.logPath, s.ctx.WorktreePath, s.workerID, ev, gc); err != nil {
		return fmt.Errorf("record gate evidence: %w", err)
	}
	s.facts.Recorded = true
	return nil
}

func (s *gateSession) finish(plan ops.GateRunPlan) error {
	if plan.Stdout != "" {
		_, _ = fmt.Fprint(s.cmd.OutOrStdout(), plan.Stdout)
	}
	if plan.Stderr != "" {
		_, _ = fmt.Fprint(s.cmd.ErrOrStderr(), plan.Stderr)
	}
	if plan.SkipFailure {
		return skipCommandFailure(plan.Err)
	}
	return plan.Err
}

func (s *gateSession) closeLog() {
	if s.logFile == nil {
		return
	}
	if closeErr := s.logFile.Close(); closeErr != nil {
		fmt.Fprintf(s.cmd.ErrOrStderr(), "warning: close gate log: %v\n", closeErr)
	}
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
