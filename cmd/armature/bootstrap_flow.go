package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/scullxbones/armature/internal/bootstrap"
	"github.com/scullxbones/armature/internal/config"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/worker"
	"github.com/spf13/cobra"
)

func planHarness(names []string, global, withHooks bool) (bootstrap.Plan, error) {
	return bootstrap.PrepareHarness(names, global, withHooks)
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
		if line, ok := bootstrap.HumanLine(result); ok {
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
	legacyLine         string
	dualMigrated       bool
	dualLine           string
	guideLine          string
	dualAdd            string
	dualRemove         string
	dualWarn           string
	worktreePath       string
	collapsed          bool
	issuesDir          string
	fresh              bool
	drive              bootstrap.Drive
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
	if err := bootstrap.Guard(branch, branchErr == nil, st.repoPath, false, false); err != nil {
		return err
	}
	dirty, err := client.IsWorkingTreeDirty()
	if err != nil {
		return fmt.Errorf("check working tree: %w", err)
	}
	if err := bootstrap.Guard(branch, branchErr == nil, st.repoPath, true, dirty); err != nil {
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
	custom, admitErr := bootstrap.Context(err == nil, path, base, unmigrated)
	if admitErr != nil {
		return admitErr
	}
	st.customPath = custom
	return nil
}

func (st *repoSetup) migrateLegacy() error {
	migrated, backup, sha, committed, line, err := migrateLegacySingleBranchOps(st.env, st.repoPath)
	if err != nil {
		return fmt.Errorf("migrate legacy single-branch layout: %w", err)
	}
	st.legacyMigrated = migrated
	st.legacyBackup = backup
	st.preMigrationSHA = sha
	st.migrationCommitted = committed
	st.legacyLine = line
	if migrated {
		_, _ = fmt.Fprintf(st.cmd.OutOrStdout(), st.legacyLine, backup)
	}
	return nil
}

func (st *repoSetup) collapseDual() error {
	migrated, backup, err := collapseDualLayout(st.env, st.repoPath, st)
	if err != nil {
		return st.failLegacy(err, "migrate dual-branch layout to collapsed", "legacy migration rolled back")
	}
	st.dualMigrated = migrated
	if migrated {
		_, _ = fmt.Fprintf(st.cmd.OutOrStdout(), st.dualLine, backup)
		_, _ = fmt.Fprintf(st.cmd.OutOrStdout(), st.guideLine, backup)
		if exErr := updateGitExclude(st.repoPath, st.dualAdd, st.dualRemove); exErr != nil {
			_, _ = fmt.Fprintf(st.cmd.ErrOrStderr(), st.dualWarn, exErr)
		}
	}
	if err := gitWith(st.env, st.repoPath).CreateOrphanBranch("_armature"); err != nil {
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
	worktree, issues, collapsed, excludes := bootstrap.Layout(
		st.repoPath, st.customPath, rel, relErr != nil, st.dualMigrated,
		worktreeGitFile(filepath.Join(st.repoPath, config.StateDirName)),
		worktreeGitFile(filepath.Join(st.repoPath, ".arm")),
	)
	st.worktreePath = worktree
	st.collapsed = collapsed
	st.issuesDir = issues
	if err := gitWith(st.env, st.repoPath).AddWorktree("_armature", worktree); err != nil {
		return st.failLegacy(err, fmt.Sprintf("add %s worktree", filepath.Base(worktree)), "migration rolled back")
	}
	for i := 0; i < excludes.Len(); i++ {
		_, add, remove, _, stage := excludes.At(i)
		if err := updateGitExclude(st.repoPath, add, remove); err != nil && len(stage) > 0 {
			_, _ = fmt.Fprintf(st.cmd.OutOrStdout(), stage[0], err)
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
	script := bootstrap.Scaffold(
		st.collapsed, st.legacyMigrated, st.legacyBackup != "", st.dualMigrated,
		opsOK, opsEntries, configMissing, load,
	)
	st.drive = script
	status, _ := script.Status(true)
	st.fresh = status == "initialized"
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
		return st.prepareDirs(stage)
	case "warn-legacy-config":
		st.warnLegacyConfig()
		return nil
	case "note-backups":
		st.noteBackups(msg)
		return nil
	case "print-status":
		st.printStatus()
		return nil
	case "copy-legacy":
		return st.copyLegacy(msg)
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

func (st *repoSetup) prepareDirs(stage []string) error {
	for _, rel := range stage {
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

func (st *repoSetup) copyLegacy(format string) error {
	skipped, err := copyLegacyOpsToNewWorktree(st.legacyBackup, st.issuesDir)
	if err != nil {
		return fmt.Errorf("copy legacy ops data (preserved at %s): %w", st.legacyBackup, err)
	}
	if skipped > 0 {
		_, _ = fmt.Fprintf(st.cmd.OutOrStdout(), format, skipped)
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

func (st *repoSetup) noteBackups(format string) {
	names := listMigrationBackups(st.repoPath)
	if len(names) > 0 {
		_, _ = fmt.Fprintf(st.cmd.OutOrStdout(), format, strings.Join(names, ", "))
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
	if ok {
		return nil
	}
	if _, err := worker.Init(armIO(), worker.InitWorkerInput{RepoPath: st.repoPath}); err != nil {
		return fmt.Errorf("init worker: %w", err)
	}
	return nil
}

func (st *repoSetup) chainCollapse() error {
	chained, backup, err := collapseDualLayout(st.env, st.repoPath, st)
	if err != nil {
		return fmt.Errorf("chain dual-branch to collapsed migration after legacy migration: %w", err)
	}
	if !chained {
		return nil
	}
	st.collapsed = true
	st.worktreePath = filepath.Join(st.repoPath, config.StateDirName)
	st.issuesDir = st.worktreePath
	_, _ = fmt.Fprintf(st.cmd.OutOrStdout(), st.dualLine, backup)
	_, _ = fmt.Fprintf(st.cmd.OutOrStdout(), st.guideLine, backup)
	if err := gitWith(st.env, st.repoPath).SetGitConfig("armature.ops-worktree-path", st.worktreePath); err != nil {
		_, _ = fmt.Fprintf(st.cmd.ErrOrStderr(), "Warning: failed to update git config after migration: %v\n", err)
	}
	if err := updateGitExclude(st.repoPath, st.dualAdd, st.dualRemove); err != nil {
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
	status, format := st.drive.Status(st.collapsed)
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

func migrateLegacySingleBranchOps(env Env, repoPath string) (bool, string, string, bool, string, error) {
	facts := readLegacyFacts(repoPath)
	gitClient := gitWith(env, repoPath)
	proceed, touch, line, err := bootstrap.Legacy(
		facts.collapsed, facts.missing, facts.notDir, facts.entries, facts.statErr, facts.readErr,
		gitClient.IsTracked(config.StateDirName),
	)
	if err != nil {
		return false, "", "", false, "", err
	}
	if !proceed {
		return false, "", "", false, "", nil
	}

	backupDir := uniqueTimestampedDir(repoPath, ".armature.migrated")
	preMigrationSHA := ""
	if touch {
		var err error
		preMigrationSHA, err = gitClient.HeadSHA()
		if err != nil {
			return false, "", preMigrationSHA, false, "", fmt.Errorf("capture pre-migration HEAD: %w", err)
		}
		_ = gitClient.RemoveFromIndex(config.StateDirName) //nolint:errcheck // re-staged on the rename failure path
	}

	legacyArmatureDir := filepath.Join(repoPath, config.StateDirName)
	if err := os.Rename(legacyArmatureDir, backupDir); err != nil {
		if touch {
			if addErr := gitClient.AddPaths([]string{config.StateDirName}); addErr != nil {
				return false, "", preMigrationSHA, false, "", fmt.Errorf(
					"backup legacy .armature directory: %w; re-stage .armature after failed rename: %w", err, addErr,
				)
			}
		}
		return false, "", preMigrationSHA, false, "", fmt.Errorf("backup legacy .armature directory: %w", err)
	}

	if touch {
		if err := gitClient.CommitPathsNoVerify(
			"chore: migrate legacy .armature to dual-branch layout", config.StateDirName,
		); err != nil {
			if restoreErr := os.Rename(backupDir, legacyArmatureDir); restoreErr != nil {
				return false, "", preMigrationSHA, false, "", fmt.Errorf(
					"commit legacy .armature removal: %w; restore .armature from backup %s: %w",
					err, backupDir, restoreErr,
				)
			}
			if restoreIndexErr := gitClient.AddPaths([]string{config.StateDirName}); restoreIndexErr != nil {
				return false, "", preMigrationSHA, false, "", fmt.Errorf(
					"commit legacy .armature removal: %w; re-add .armature to index after rollback: %w",
					err, restoreIndexErr,
				)
			}
			return false, "", preMigrationSHA, false, "", fmt.Errorf("commit legacy .armature removal: %w", err)
		}
	}
	return true, backupDir, preMigrationSHA, touch, line, nil
}

func migrateDualBranchToCollapsed(env Env, repoPath string) (bool, string, error) {
	return collapseDualLayout(env, repoPath, nil)
}

func collapseDualLayout(env Env, repoPath string, st *repoSetup) (bool, string, error) {
	armFile, inner, innerErr, dirtyErr, paths, untracked, ignored := readCollapseFacts(env, repoPath)
	_, skip, debris, commit, dualFmt, guideFmt, add, remove, warn, err := bootstrap.Collapse(
		armFile, inner, innerErr, dirtyErr, paths, untracked, ignored, false,
	)
	if err != nil {
		return false, "", err
	}
	if skip {
		return false, "", nil
	}
	if st != nil {
		st.dualLine = dualFmt
		st.guideLine = guideFmt
		st.dualAdd = add
		st.dualRemove = remove
		st.dualWarn = warn
	}
	return runCollapse(env, repoPath, debris, commit)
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
	need, _, _, _, _, _, _, _, _, probeErr := bootstrap.Collapse(armFile, inner, "", "", nil, nil, nil, true)
	if probeErr != nil {
		return armFile, inner, innerErr, probeErr.Error(), nil, nil, nil
	}
	if !need {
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

func runCollapse(env Env, repoPath string, debris []string, commit string) (bool, string, error) {
	armPath := filepath.Join(repoPath, ".arm")
	if err := commitCollapseDebris(env, armPath, debris, commit); err != nil {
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

func commitCollapseDebris(env Env, armPath string, debris []string, commit string) error {
	if len(debris) == 0 {
		return nil
	}
	client := gitWith(env, armPath)
	if err := client.AddPaths(debris); err != nil {
		return fmt.Errorf("stage pre-LNGHZN-B1 sources debris for reconciliation: %w", err)
	}
	if err := client.CommitWithMessage(commit); err != nil {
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
	active, copyConfig, commit, roots := bootstrap.Flatten(statErr == nil, legacyConfig)
	if active {
		if err := applyFlatten(env, repoPath, newPath, armPath, backup, preSHA, inner, copyConfig, commit, roots); err != nil {
			return err
		}
	}
	if err := gitWith(env, repoPath).SetGitConfig("armature.ops-worktree-path", newPath); err != nil {
		if !active {
			return rollbackCollapse(env, repoPath, newPath, armPath, backup, preSHA, roots, fmt.Errorf("set git config: %w", err))
		}
		return bootstrap.ConfigError(err, newPath, backup)
	}
	_ = gitWith(env, repoPath).UnsetGitConfig("armature.mode") //nolint:errcheck // mode is retired; unset is best-effort
	return nil
}

func applyFlatten(
	env Env,
	repoPath, newPath, armPath, backup, preSHA, inner string,
	copyConfig bool,
	commit string,
	roots []string,
) error {
	rb := func(cause error) error {
		return rollbackCollapse(env, repoPath, newPath, armPath, backup, preSHA, roots, cause)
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
	for _, rel := range roots {
		if _, err := os.Stat(filepath.Join(newPath, rel)); err == nil {
			stage = append(stage, rel)
		}
	}
	if len(stage) > 0 {
		if err := client.AddPaths(stage); err != nil {
			return rb(fmt.Errorf("stage collapsed layout files: %w", err))
		}
	}
	if err := client.CommitPathsNoVerify(commit, "."); err != nil {
		return rb(fmt.Errorf("commit collapsed layout: %w", err))
	}
	return nil
}

func rollbackCollapse(env Env, repoPath, newPath, armPath, backup, preSHA string, roots []string, cause error) error {
	if resetErr := gitWith(env, newPath).ResetHard(preSHA); resetErr != nil {
		return fmt.Errorf("%w; additionally, reset collapsed worktree failed: %w (backup at %s)", cause, resetErr, backup)
	}
	for _, rel := range roots {
		if removeErr := os.RemoveAll(filepath.Join(newPath, rel)); removeErr != nil {
			return fmt.Errorf("%w; additionally, remove flattened %s during rollback: %w (backup at %s)", cause, rel, removeErr, backup)
		}
	}
	for _, rel := range roots {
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
