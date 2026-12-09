package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/scullxbones/armature/internal/bootstrap"
	"github.com/scullxbones/armature/internal/config"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/reposetup"
	"github.com/scullxbones/armature/internal/worker"
	"github.com/spf13/cobra"
)

func planHarness(names []string, global, withHooks bool) (bootstrap.Plan, error) {
	return reposetup.Harness(names, global, withHooks)
}

func reportRepoSetupFailure(cmd *cobra.Command, format string, result RepoSetupResult, err error) error {
	if isStructuredFormat(format) {
		result.Status = "error"
		result.Error = err.Error()
		if jsonErr := writeBootstrapJSON(cmd.OutOrStdout(), BootstrapResult{
			RepoSetup:    result,
			HarnessSetup: []bootstrap.HarnessArtifactResult{},
		}); jsonErr != nil {
			return fmt.Errorf("marshal JSON: %w", jsonErr)
		}
		return skipCommandFailure(fmt.Errorf("repo setup failed: %w", err))
	}
	return fmt.Errorf("repo setup failed: %w", err)
}

func reportHarnessFailure(
	cmd *cobra.Command,
	format string,
	repo RepoSetupResult,
	harness []bootstrap.HarnessArtifactResult,
	err error,
) error {
	if isStructuredFormat(format) && len(harness) > 0 {
		if jsonErr := writeBootstrapJSON(cmd.OutOrStdout(), BootstrapResult{
			RepoSetup:    repo,
			HarnessSetup: harness,
		}); jsonErr != nil {
			return fmt.Errorf("marshal JSON: %w", jsonErr)
		}
		return skipCommandFailure(fmt.Errorf("harness setup failed: %w", err))
	}
	return fmt.Errorf("harness setup failed: %w", err)
}

func reportBootstrapSuccess(
	cmd *cobra.Command,
	format string,
	repo RepoSetupResult,
	harness []bootstrap.HarnessArtifactResult,
) error {
	if isStructuredFormat(format) {
		if err := writeBootstrapJSON(cmd.OutOrStdout(), BootstrapResult{
			RepoSetup:    repo,
			HarnessSetup: harness,
		}); err != nil {
			return fmt.Errorf("marshal JSON: %w", err)
		}
		return nil
	}
	for _, result := range harness {
		if line, ok := reposetup.HumanLine(result); ok {
			_, _ = fmt.Fprint(cmd.OutOrStdout(), line)
		}
	}
	_, _ = fmt.Fprint(cmd.OutOrStdout(), "Bootstrap complete.\n")
	return nil
}

type repoSetup struct {
	cmd                *cobra.Command
	env                Env
	repoPath           string
	customPath         string
	legacyMigrated     bool
	legacyBackup       string
	preMigrationSHA    string
	migrationCommitted bool
	dualMigrated       bool
	worktreePath       string
	collapsed          bool
	issuesDir          string
	fresh              bool
	legacyConfig       *config.Config
	legacyConfigErr    error
	result             RepoSetupResult
}

func newRepoSetup(cmd *cobra.Command, repoPath string) *repoSetup {
	return &repoSetup{cmd: cmd, env: envFrom(cmd), repoPath: repoPath}
}

func runRepoSetup(cmd *cobra.Command, repoPath string) (RepoSetupResult, error) {
	absRepoPath, err := filepath.Abs(repoPath)
	if err != nil {
		return RepoSetupResult{}, fmt.Errorf("resolve repo path: %w", err)
	}
	st := newRepoSetup(cmd, absRepoPath)
	if err := st.guard(); err != nil {
		return RepoSetupResult{}, err
	}
	if err := st.migrateLegacy(); err != nil {
		return RepoSetupResult{}, err
	}
	if err := st.collapseDual(); err != nil {
		return RepoSetupResult{}, err
	}
	if err := st.openWorktree(); err != nil {
		return RepoSetupResult{}, err
	}
	if err := st.scaffold(); err != nil {
		return RepoSetupResult{}, err
	}
	return st.result, nil
}

func (st *repoSetup) guard() error {
	client := gitWith(st.env, st.repoPath)
	branch, branchErr := client.CurrentBranch()
	if err := reposetup.AdmitRepo(branch, branchErr == nil, st.repoPath, false); err != nil {
		return err
	}
	dirty, err := client.IsWorkingTreeDirty()
	if err != nil {
		return fmt.Errorf("check working tree: %w", err)
	}
	if err := reposetup.AdmitRepo("main", true, st.repoPath, dirty); err != nil {
		return err
	}
	return st.noteContext()
}

func (st *repoSetup) noteContext() error {
	existing, err := config.ResolveContext(armIO(), st.repoPath)
	var path, base string
	unmigrated := false
	if err == nil {
		path = existing.WorktreePath
		base = filepath.Base(existing.WorktreePath)
		unmigrated = config.DetectUnmigratedLayout(existing.WorktreePath, existing.IssuesDir)
	}
	custom, admitErr := reposetup.AdmitContext(err == nil, path, base, unmigrated)
	if admitErr != nil {
		return admitErr
	}
	st.customPath = custom
	return nil
}

func (st *repoSetup) migrateLegacy() error {
	migrated, backup, sha, committed, err := migrateLegacySingleBranchOps(st.env, st.repoPath)
	if err != nil {
		return fmt.Errorf("migrate legacy single-branch layout: %w", err)
	}
	st.legacyMigrated = migrated
	st.legacyBackup = backup
	st.preMigrationSHA = sha
	st.migrationCommitted = committed
	if migrated {
		_, _ = fmt.Fprint(st.cmd.OutOrStdout(), reposetup.Notice("legacy", backup))
	}
	return nil
}

func (st *repoSetup) collapseDual() error {
	migrated, backup, err := migrateDualBranchToCollapsed(st.env, st.repoPath)
	if err != nil {
		return st.failLegacy(err, "migrate dual-branch layout to collapsed", "legacy migration rolled back")
	}
	st.dualMigrated = migrated
	if migrated {
		_, _ = fmt.Fprint(st.cmd.OutOrStdout(), reposetup.Notice("dual", backup))
		printCollapseMigrationBackupGuidance(st.cmd, backup)
		add, remove, warn := reposetup.DualSwap()
		if exErr := updateGitExclude(st.repoPath, add, remove); exErr != nil {
			_, _ = fmt.Fprintf(st.cmd.ErrOrStderr(), warn, exErr)
		}
	}
	if err := gitWith(st.env, st.repoPath).CreateOrphanBranch(reposetup.OpsBranch()); err != nil {
		return st.failLegacy(err, "create _armature branch", "migration rolled back")
	}
	return nil
}

func (st *repoSetup) openWorktree() error {
	var rel string
	var relErr error
	if st.customPath != "" {
		rel, relErr = filepath.Rel(st.repoPath, st.customPath)
	}
	worktree, issues, collapsed, add, remove, warn := reposetup.Layout(
		st.repoPath, st.customPath, rel, relErr != nil, st.dualMigrated,
		worktreeGitFile(filepath.Join(st.repoPath, config.StateDirName)),
		worktreeGitFile(filepath.Join(st.repoPath, ".arm")),
	)
	st.worktreePath = worktree
	st.collapsed = collapsed
	st.issuesDir = issues
	if err := gitWith(st.env, st.repoPath).AddWorktree(reposetup.OpsBranch(), worktree); err != nil {
		return st.failLegacy(err, fmt.Sprintf("add %s worktree", filepath.Base(worktree)), "migration rolled back")
	}
	for i := range add {
		if err := updateGitExclude(st.repoPath, add[i], remove[i]); err != nil {
			_, _ = fmt.Fprintf(st.cmd.OutOrStdout(), warn[i], err)
		}
	}
	if err := gitWith(st.env, st.repoPath).SetGitConfig("armature.ops-worktree-path", worktree); err != nil {
		return fmt.Errorf("set armature.ops-worktree-path: %w", err)
	}
	return nil
}

func worktreeGitFile(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil && !info.IsDir()
}

func (st *repoSetup) scaffold() error {
	opsEntries, opsOK, configMissing, load := st.scaffoldFacts()
	script := reposetup.Scaffold(
		st.collapsed, st.legacyMigrated, st.legacyBackup != "", st.dualMigrated,
		opsOK, opsEntries, configMissing, load,
	)
	st.fresh = script.Fresh()
	for i := 0; i < script.Len(); i++ {
		kind, scope, msg, source, stage := script.At(i)
		if err := st.execStep(kind, scope, msg, source, stage); err != nil {
			return err
		}
	}
	return nil
}

func (st *repoSetup) scaffoldFacts() (entries int, opsOK, configMissing bool, load int) {
	dirEntries, err := os.ReadDir(filepath.Join(st.issuesDir, "ops"))
	opsOK = err == nil
	if opsOK {
		entries = len(dirEntries)
	}
	_, statErr := os.Stat(filepath.Join(st.issuesDir, "config.json"))
	configMissing = os.IsNotExist(statErr)
	if configMissing {
		load = st.observeLegacyLoad()
	}
	return entries, opsOK, configMissing, load
}

func (st *repoSetup) observeLegacyLoad() int {
	if !st.legacyMigrated || st.legacyBackup == "" {
		return 0
	}
	cfg, err := config.LoadConfig(armIO(), filepath.Join(st.legacyBackup, "config.json"))
	if err == nil {
		st.legacyConfig = &cfg
		return 1
	}
	if errors.Is(err, os.ErrNotExist) {
		return 2
	}
	st.legacyConfigErr = err
	return 3
}

func (st *repoSetup) execStep(kind, scope, msg, source string, stage []string) error {
	switch kind {
	case "prepare-dirs":
		return st.prepareDirs()
	case "warn-legacy-config", "note-backups", "print-status":
		st.sideEffect(kind)
		return nil
	case "copy-legacy":
		return st.copyLegacy()
	case "write-config", "write-init-config":
		return st.writePlannedConfig(source)
	case "commit-migrated", "commit-init-config":
		return st.commitStep(kind, scope, msg, stage)
	case "write-gitignore":
		return st.writeGitignore()
	case "write-schema":
		return st.writeSchema()
	case "write-hook-templates":
		return st.writeHookTemplates()
	case "install-hooks":
		return st.installManagedHooks()
	case "commit-obsolete-hooks":
		return commitObsoleteHookTemplateRemovals(st.env, st.worktreePath, st.collapsed)
	case "ensure-worker":
		return st.ensureWorker()
	case "chain-collapse":
		return st.chainCollapse()
	case "commit-scaffolding":
		return commitOpsScaffolding(st.env, st.worktreePath, st.collapsed)
	default:
		return fmt.Errorf("unknown repo setup step %s", kind)
	}
}

func (st *repoSetup) sideEffect(kind string) {
	switch kind {
	case "warn-legacy-config":
		st.warnLegacyConfig()
	case "note-backups":
		st.noteBackups()
	case "print-status":
		st.printStatus()
	}
}

func (st *repoSetup) prepareDirs() error {
	for _, rel := range reposetup.Dirs() {
		dir := filepath.Join(st.issuesDir, rel)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			return fmt.Errorf("create directory %s: %w", dir, err)
		}
	}
	return nil
}

func (st *repoSetup) warnLegacyConfig() {
	legacyConfigPath := filepath.Join(st.legacyBackup, "config.json")
	_, _ = fmt.Fprintf(st.cmd.ErrOrStderr(),
		"Warning: legacy config.json could not be loaded (%v); using default config (original preserved at %s)\n",
		st.legacyConfigErr, legacyConfigPath)
}

func (st *repoSetup) copyLegacy() error {
	skipped, err := copyLegacyOpsToNewWorktree(st.legacyBackup, st.issuesDir)
	if err != nil {
		return fmt.Errorf("copy legacy ops data (preserved at %s): %w", st.legacyBackup, err)
	}
	if msg, ok := reposetup.SkipNote(skipped); ok {
		_, _ = fmt.Fprint(st.cmd.OutOrStdout(), msg)
	}
	return nil
}

func (st *repoSetup) writePlannedConfig(src string) error {
	var cfg config.Config
	if src == "legacy" {
		if st.legacyConfig == nil {
			return errors.New("write config: legacy config was not loaded")
		}
		cfg = *st.legacyConfig
	} else {
		cfg = config.DefaultConfig(config.DetectProjectType(armIO(), st.repoPath))
	}
	if err := config.WriteConfig(armIO(), filepath.Join(st.issuesDir, "config.json"), cfg); err != nil {
		return fmt.Errorf("write config: %w", err)
	}
	return nil
}

func (st *repoSetup) commitStep(kind, scope, msg string, stage []string) error {
	client := gitWith(st.env, st.worktreePath)
	if err := client.AddPaths(stage); err != nil {
		if kind == "commit-migrated" {
			return fmt.Errorf("stage migrated data (legacy data preserved at %s): %w", st.legacyBackup, err)
		}
		return fmt.Errorf("stage config: %w", err)
	}
	if err := client.CommitPathsNoVerify(msg, scope); err != nil {
		if kind == "commit-migrated" {
			return fmt.Errorf("commit migrated data to _armature branch (legacy data preserved at %s): %w", st.legacyBackup, err)
		}
		return fmt.Errorf("commit config to _armature branch: %w", err)
	}
	return nil
}

func (st *repoSetup) writeGitignore() error {
	path := filepath.Join(st.issuesDir, ".gitignore")
	if err := writeScaffoldingMonotonic(path, ".gitignore", []byte(ops.GenerateOpsGitignore()), st.cmd.ErrOrStderr()); err != nil {
		return fmt.Errorf("write %s/.gitignore: %w", config.StateDirName, err)
	}
	return nil
}

func (st *repoSetup) writeSchema() error {
	path := filepath.Join(st.issuesDir, "ops", "SCHEMA")
	return writeScaffoldingMonotonic(path, "SCHEMA", []byte(ops.GenerateSchema()), st.cmd.ErrOrStderr())
}

func (st *repoSetup) noteBackups() {
	if msg, ok := reposetup.BackupNote(listMigrationBackups(st.repoPath)); ok {
		_, _ = fmt.Fprint(st.cmd.OutOrStdout(), msg)
	}
}

func (st *repoSetup) writeHookTemplates() error {
	hookTemplates := map[string]string{
		"post-merge.sh.template":  postMergeHookTemplate,
		"post-commit.sh.template": postCommitHookTemplate,
		"pre-commit.sh.template":  preCommitHookTemplate,
	}
	for hookName, hookContent := range hookTemplates {
		path := filepath.Join(st.issuesDir, "hooks", hookName)
		if err := os.WriteFile(path, []byte(hookContent), 0o600); err != nil {
			return fmt.Errorf("write hook template %s: %w", hookName, err)
		}
	}
	return nil
}

func (st *repoSetup) installManagedHooks() error {
	skipped, err := installHooks(st.repoPath, st.issuesDir)
	if err != nil {
		return fmt.Errorf("install hooks: %w", err)
	}
	st.result.SkippedHooks = skipped
	for _, hookName := range skipped {
		_, _ = fmt.Fprintf(st.cmd.ErrOrStderr(), "Warning: skipping git hook %s (not Armature-managed)\n", hookName)
	}
	return nil
}

func (st *repoSetup) ensureWorker() error {
	ok, _ := worker.CheckWorkerID(armIO(), st.repoPath)
	if !reposetup.InitWorker(ok) {
		return nil
	}
	if _, err := worker.Init(armIO(), worker.InitWorkerInput{RepoPath: st.repoPath}); err != nil {
		return fmt.Errorf("init worker: %w", err)
	}
	return nil
}

func (st *repoSetup) chainCollapse() error {
	chained, backup, err := migrateDualBranchToCollapsed(st.env, st.repoPath)
	if err != nil {
		return fmt.Errorf("chain dual-branch to collapsed migration after legacy migration: %w", err)
	}
	if !chained {
		return nil
	}
	st.collapsed = true
	st.worktreePath = filepath.Join(st.repoPath, config.StateDirName)
	st.issuesDir = st.worktreePath
	_, _ = fmt.Fprint(st.cmd.OutOrStdout(), reposetup.Notice("dual", backup))
	printCollapseMigrationBackupGuidance(st.cmd, backup)
	if err := gitWith(st.env, st.repoPath).SetGitConfig("armature.ops-worktree-path", st.worktreePath); err != nil {
		_, _ = fmt.Fprintf(st.cmd.ErrOrStderr(), "Warning: failed to update git config after migration: %v\n", err)
	}
	if err := updateGitExclude(st.repoPath, config.StateDirName+"/", ".arm/"); err != nil {
		_, _ = fmt.Fprintf(st.cmd.ErrOrStderr(), "Warning: failed to update .git/info/exclude after migration: %v\n", err)
	}
	if err := os.MkdirAll(filepath.Join(st.issuesDir, "state", "issues"), 0o750); err != nil {
		_, _ = fmt.Fprintf(st.cmd.ErrOrStderr(), "Warning: failed to recreate state directories after migration: %v\n", err)
	}
	gitignorePath := filepath.Join(st.issuesDir, ".gitignore")
	if err := writeScaffoldingMonotonic(gitignorePath, ".gitignore", []byte(ops.GenerateOpsGitignore()), st.cmd.ErrOrStderr()); err != nil {
		_, _ = fmt.Fprintf(st.cmd.ErrOrStderr(), "Warning: failed to write .gitignore after migration: %v\n", err)
	}
	return nil
}

func (st *repoSetup) printStatus() {
	status, format := reposetup.Status(st.fresh, st.collapsed)
	st.result.Status = status
	_, _ = fmt.Fprintf(st.cmd.OutOrStdout(), format, st.issuesDir)
}

func (st *repoSetup) failLegacy(err error, op, rolledBack string) error {
	return failAfterLegacyMigration(
		st.env, st.legacyMigrated, st.repoPath, st.legacyBackup, st.preMigrationSHA, st.migrationCommitted,
		err, op, rolledBack,
	)
}

type legacyObs struct {
	collapsed bool
	missing   bool
	notDir    bool
	entries   int
	statErr   string
	readErr   string
}

func readLegacyFacts(repoPath string) legacyObs {
	var facts legacyObs
	legacyDir := filepath.Join(repoPath, config.StateDirName)
	if gitMarker, err := os.Stat(filepath.Join(legacyDir, ".git")); err == nil && !gitMarker.IsDir() {
		facts.collapsed = true
		return facts
	}
	info, err := os.Stat(filepath.Join(legacyDir, "ops"))
	if err != nil {
		if os.IsNotExist(err) {
			facts.missing = true
			return facts
		}
		facts.statErr = err.Error()
		return facts
	}
	if !info.IsDir() {
		facts.notDir = true
		return facts
	}
	entries, err := os.ReadDir(filepath.Join(legacyDir, "ops"))
	if err != nil {
		facts.readErr = err.Error()
		return facts
	}
	facts.entries = len(entries)
	return facts
}

func migrateLegacySingleBranchOps(env Env, repoPath string) (bool, string, string, bool, error) {
	facts := readLegacyFacts(repoPath)
	proceed, err := reposetup.Legacy(facts.collapsed, facts.missing, facts.notDir, facts.entries, facts.statErr, facts.readErr)
	if err != nil {
		return false, "", "", false, err
	}
	if !proceed {
		return false, "", "", false, nil
	}

	backupDir := uniqueTimestampedDir(repoPath, ".armature.migrated")
	gitClient := gitWith(env, repoPath)
	touch := reposetup.TouchIndex(gitClient.IsTracked(config.StateDirName))
	preMigrationSHA := ""
	if touch {
		var err error
		preMigrationSHA, err = gitClient.HeadSHA()
		if err != nil {
			return false, "", preMigrationSHA, false, fmt.Errorf("capture pre-migration HEAD: %w", err)
		}
		_ = gitClient.RemoveFromIndex(config.StateDirName) //nolint:errcheck // re-staged on the rename failure path
	}

	legacyArmatureDir := filepath.Join(repoPath, config.StateDirName)
	if err := os.Rename(legacyArmatureDir, backupDir); err != nil {
		if touch {
			if addErr := gitClient.AddPaths([]string{config.StateDirName}); addErr != nil {
				return false, "", preMigrationSHA, false, fmt.Errorf(
					"backup legacy .armature directory: %w; re-stage .armature after failed rename: %w", err, addErr,
				)
			}
		}
		return false, "", preMigrationSHA, false, fmt.Errorf("backup legacy .armature directory: %w", err)
	}

	if touch {
		if err := gitClient.CommitPathsNoVerify(
			"chore: migrate legacy .armature to dual-branch layout", config.StateDirName,
		); err != nil {
			if restoreErr := os.Rename(backupDir, legacyArmatureDir); restoreErr != nil {
				return false, "", preMigrationSHA, false, fmt.Errorf(
					"commit legacy .armature removal: %w; restore .armature from backup %s: %w",
					err, backupDir, restoreErr,
				)
			}
			if restoreIndexErr := gitClient.AddPaths([]string{config.StateDirName}); restoreIndexErr != nil {
				return false, "", preMigrationSHA, false, fmt.Errorf(
					"commit legacy .armature removal: %w; re-add .armature to index after rollback: %w",
					err, restoreIndexErr,
				)
			}
			return false, "", preMigrationSHA, false, fmt.Errorf("commit legacy .armature removal: %w", err)
		}
	}
	return true, backupDir, preMigrationSHA, touch, nil
}

func migrateDualBranchToCollapsed(env Env, repoPath string) (bool, string, error) {
	armFile, inner, innerErr, dirtyErr, paths, untracked, ignored := readCollapseFacts(env, repoPath)
	skip, debris, err := reposetup.Collapse(armFile, inner, innerErr, dirtyErr, paths, untracked, ignored)
	if err != nil {
		return false, "", err
	}
	if skip {
		return false, "", nil
	}
	return runCollapse(env, repoPath, debris)
}

func readCollapseFacts(env Env, repoPath string) (armFile bool, inner int, innerErr, dirtyErr string, paths []string, untracked, ignored []bool) {
	armPath := filepath.Join(repoPath, ".arm")
	armFile = worktreeGitFile(armPath)
	if !armFile {
		return armFile, 0, "", "", nil, nil, nil
	}
	_, err := os.Stat(filepath.Join(armPath, config.StateDirName))
	switch {
	case err == nil:
		inner = 1
	case os.IsNotExist(err):
		inner = 0
	default:
		inner = 2
		innerErr = err.Error()
	}
	if !reposetup.NeedDirt(armFile, inner) {
		return armFile, inner, innerErr, "", nil, nil, nil
	}
	entries, err := gitWith(env, armPath).DirtyEntries()
	if err != nil {
		return armFile, inner, innerErr, err.Error(), nil, nil, nil
	}
	for _, entry := range entries {
		paths = append(paths, entry.Path)
		untracked = append(untracked, entry.Untracked)
		ignored = append(ignored, entry.Ignored)
	}
	return armFile, inner, innerErr, "", paths, untracked, ignored
}

func runCollapse(env Env, repoPath string, debris []string) (bool, string, error) {
	armPath := filepath.Join(repoPath, ".arm")
	if err := commitCollapseDebris(env, armPath, debris); err != nil {
		return false, "", err
	}
	preSHA, backup, err := snapshotArmWorktree(env, repoPath, armPath)
	if err != nil {
		return false, "", err
	}
	newPath := filepath.Join(repoPath, config.StateDirName)
	if err := gitWith(env, repoPath).MoveWorktree(armPath, newPath); err != nil {
		return false, "", fmt.Errorf(
			"move .arm worktree to %s: %w (backup at %s, .arm untouched)", newPath, err, backup,
		)
	}
	if err := flattenCollapsed(env, repoPath, newPath, armPath, backup, preSHA); err != nil {
		return false, "", err
	}
	return true, backup, nil
}

func commitCollapseDebris(env Env, armPath string, debris []string) error {
	if !reposetup.Stage(debris) {
		return nil
	}
	client := gitWith(env, armPath)
	if err := client.AddPaths(debris); err != nil {
		return fmt.Errorf("stage pre-LNGHZN-B1 sources debris for reconciliation: %w", err)
	}
	if err := client.CommitWithMessage(reposetup.DebrisCommit()); err != nil {
		return fmt.Errorf("commit pre-LNGHZN-B1 sources debris: %w", err)
	}
	return nil
}

func snapshotArmWorktree(env Env, repoPath, armPath string) (string, string, error) {
	preSHA, err := gitWith(env, armPath).HeadSHA()
	if err != nil {
		return "", "", fmt.Errorf("snapshot _armature worktree before collapse: %w", err)
	}
	backup := uniqueTimestampedDir(repoPath, ".arm.collapsed")
	if _, err := copyRecursive(armPath, backup); err != nil {
		return "", "", fmt.Errorf("snapshot .arm worktree to backup %s: %w", backup, err)
	}
	return preSHA, backup, nil
}

func flattenCollapsed(env Env, repoPath, newPath, armPath, backup, preSHA string) error {
	inner := filepath.Join(newPath, config.StateDirName)
	_, statErr := os.Stat(inner)
	legacyConfig := false
	if statErr == nil {
		_, cfgErr := os.Stat(filepath.Join(inner, "config.json"))
		legacyConfig = cfgErr == nil
	}
	active, copyConfig := reposetup.Flatten(statErr == nil, legacyConfig)
	if active {
		if err := applyFlatten(env, repoPath, newPath, armPath, backup, preSHA, inner, copyConfig); err != nil {
			return err
		}
	}
	if err := gitWith(env, repoPath).SetGitConfig("armature.ops-worktree-path", newPath); err != nil {
		if reposetup.Rollback(active) {
			return rollbackCollapse(env, repoPath, newPath, armPath, backup, preSHA, fmt.Errorf("set git config: %w", err))
		}
		return reposetup.ConfigError(err, newPath, backup)
	}
	_ = gitWith(env, repoPath).UnsetGitConfig("armature.mode") //nolint:errcheck // mode is retired; unset is best-effort
	return nil
}

func applyFlatten(
	env Env,
	repoPath, newPath, armPath, backup, preSHA, inner string,
	copyConfig bool,
) error {
	rb := func(cause error) error {
		return rollbackCollapse(env, repoPath, newPath, armPath, backup, preSHA, cause)
	}
	if _, err := copyLegacyOpsToNewWorktree(inner, newPath); err != nil {
		return rb(fmt.Errorf("copy legacy ops to worktree root: %w", err))
	}
	if copyConfig {
		if _, err := copyRecursive(filepath.Join(inner, "config.json"), filepath.Join(newPath, "config.json")); err != nil {
			return rb(fmt.Errorf("copy legacy config.json to worktree root: %w", err))
		}
	}
	client := gitWith(env, newPath)
	if err := client.RemoveTree(config.StateDirName); err != nil {
		return rb(fmt.Errorf("remove stale nested %s subtree: %w", config.StateDirName, err))
	}
	if err := os.RemoveAll(inner); err != nil {
		return rb(fmt.Errorf("remove untracked stale nested %s subtree: %w", config.StateDirName, err))
	}
	var stage []string
	for _, rel := range reposetup.Roots() {
		if _, err := os.Stat(filepath.Join(newPath, rel)); err == nil {
			stage = append(stage, rel)
		}
	}
	if reposetup.Stage(stage) {
		if err := client.AddPaths(stage); err != nil {
			return rb(fmt.Errorf("stage collapsed layout files: %w", err))
		}
	}
	if err := client.CommitPathsNoVerify(reposetup.FlattenCommit(), "."); err != nil {
		return rb(fmt.Errorf("commit collapsed layout: %w", err))
	}
	return nil
}

func rollbackCollapse(env Env, repoPath, newPath, armPath, backup, preSHA string, cause error) error {
	if resetErr := gitWith(env, newPath).ResetHard(preSHA); resetErr != nil {
		return fmt.Errorf("%w; additionally, reset collapsed worktree failed: %w (backup at %s)", cause, resetErr, backup)
	}
	for _, rel := range reposetup.Roots() {
		if removeErr := os.RemoveAll(filepath.Join(newPath, rel)); removeErr != nil {
			return fmt.Errorf("%w; additionally, remove flattened %s during rollback: %w (backup at %s)", cause, rel, removeErr, backup)
		}
	}
	for _, rel := range reposetup.Roots() {
		snapshotPath := filepath.Join(backup, rel)
		if _, statErr := os.Lstat(snapshotPath); statErr != nil {
			if os.IsNotExist(statErr) {
				continue
			}
			return fmt.Errorf("%w; additionally, inspect pre-migration %s during rollback: %w (backup at %s)", cause, rel, statErr, backup)
		}
		if _, copyErr := copyRecursive(snapshotPath, filepath.Join(newPath, rel)); copyErr != nil {
			return fmt.Errorf("%w; additionally, restore pre-migration %s during rollback: %w (backup at %s)", cause, rel, copyErr, backup)
		}
	}
	if moveErr := gitWith(env, repoPath).MoveWorktree(newPath, armPath); moveErr != nil {
		return fmt.Errorf("%w; additionally, restore .arm worktree failed: %w (backup at %s)", cause, moveErr, backup)
	}
	return fmt.Errorf("%w (migration rolled back; backup at %s)", cause, backup)
}
