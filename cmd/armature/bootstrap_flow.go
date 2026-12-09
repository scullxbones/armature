package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/scullxbones/armature/internal/bootstrap"
	"github.com/scullxbones/armature/internal/config"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/worker"
	"github.com/spf13/cobra"
)

func planHarness(names []string, global, withHooks bool) (bootstrap.Plan, error) {
	req, err := bootstrap.HarnessRequest(names, global, withHooks)
	if err != nil {
		return bootstrap.Plan{}, err
	}
	plan, err := bootstrap.BuildPlan(req)
	if err != nil {
		return bootstrap.Plan{}, fmt.Errorf("build harness setup plan: %w", err)
	}
	if err := bootstrap.RejectUnsupportedRequest(names, plan, withHooks); err != nil {
		return bootstrap.Plan{}, err
	}
	return plan, nil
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
		if line, ok := bootstrap.HumanArtifactLine(result); ok {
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
	if decision := bootstrap.PlanBranchGuard(bootstrap.BranchFacts{
		Branch: branch, Known: branchErr == nil, RepoPath: st.repoPath,
	}); decision.Refuse {
		return errors.New(decision.Message)
	}
	dirty, err := client.IsWorkingTreeDirty()
	if err != nil {
		return fmt.Errorf("check working tree: %w", err)
	}
	if decision := bootstrap.PlanDirtyGuard(dirty); decision.Refuse {
		return errors.New(decision.Message)
	}
	return st.noteContext()
}

func (st *repoSetup) noteContext() error {
	existing, err := config.ResolveContext(armIO(), st.repoPath)
	facts := bootstrap.ContextFacts{}
	if err == nil {
		facts.Resolved = true
		facts.WorktreePath = existing.WorktreePath
		facts.WorktreeBase = filepath.Base(existing.WorktreePath)
		facts.Unmigrated = config.DetectUnmigratedLayout(existing.WorktreePath, existing.IssuesDir)
	}
	decision := bootstrap.PlanContext(facts)
	if decision.Refuse != "" {
		return errors.New(decision.Refuse)
	}
	st.customPath = decision.CustomPath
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
		_, _ = fmt.Fprint(st.cmd.OutOrStdout(), bootstrap.LegacyMigratedLine(backup))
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
		_, _ = fmt.Fprint(st.cmd.OutOrStdout(), bootstrap.DualMigratedLine(backup))
		printCollapseMigrationBackupGuidance(st.cmd, backup)
		ex := bootstrap.DualExclude()
		if exErr := updateGitExclude(st.repoPath, ex.Add, ex.Remove); exErr != nil {
			_, _ = fmt.Fprintf(st.cmd.ErrOrStderr(), ex.WarnFormat, exErr)
		}
	}
	if err := gitWith(st.env, st.repoPath).CreateOrphanBranch(bootstrap.OpsBranchName); err != nil {
		return st.failLegacy(err, "create _armature branch", "migration rolled back")
	}
	return nil
}

func (st *repoSetup) openWorktree() error {
	plan := bootstrap.PlanLayout(st.layoutFacts())
	st.worktreePath = plan.WorktreePath
	st.collapsed = plan.Collapsed
	st.issuesDir = plan.IssuesDir
	if err := gitWith(st.env, st.repoPath).AddWorktree(bootstrap.OpsBranchName, plan.WorktreePath); err != nil {
		return st.failLegacy(err, fmt.Sprintf("add %s worktree", filepath.Base(plan.WorktreePath)), "migration rolled back")
	}
	for _, ex := range plan.Excludes {
		if err := updateGitExclude(st.repoPath, ex.Add, ex.Remove); err != nil {
			_, _ = fmt.Fprintf(st.cmd.OutOrStdout(), ex.WarnFormat, err)
		}
	}
	if err := gitWith(st.env, st.repoPath).SetGitConfig("armature.ops-worktree-path", plan.WorktreePath); err != nil {
		return fmt.Errorf("set armature.ops-worktree-path: %w", err)
	}
	return nil
}

func (st *repoSetup) layoutFacts() bootstrap.LayoutFacts {
	facts := bootstrap.LayoutFacts{
		RepoPath:         st.repoPath,
		CustomPath:       st.customPath,
		DualMigrated:     st.dualMigrated,
		AlreadyCollapsed: worktreeGitFile(filepath.Join(st.repoPath, config.StateDirName)),
		PreExistingArm:   worktreeGitFile(filepath.Join(st.repoPath, ".arm")),
	}
	if st.customPath != "" {
		rel, err := filepath.Rel(st.repoPath, st.customPath)
		facts.CustomRel = rel
		facts.CustomRelErr = err != nil
	}
	return facts
}

func worktreeGitFile(dir string) bool {
	info, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil && !info.IsDir()
}

func (st *repoSetup) scaffold() error {
	plan := bootstrap.PlanScaffold(st.scaffoldFacts())
	st.fresh = plan.Fresh
	for _, step := range plan.Steps {
		if err := st.execStep(step); err != nil {
			return err
		}
	}
	return nil
}

func (st *repoSetup) scaffoldFacts() bootstrap.ScaffoldFacts {
	opsDir := filepath.Join(st.issuesDir, "ops")
	entries, err := os.ReadDir(opsDir)
	facts := bootstrap.ScaffoldFacts{
		Collapsed:      st.collapsed,
		LegacyMigrated: st.legacyMigrated,
		HasBackup:      st.legacyBackup != "",
		DualMigrated:   st.dualMigrated,
		OpsReadOK:      err == nil,
		ConfigMissing:  false,
	}
	if err == nil {
		facts.OpsEntries = len(entries)
	}
	_, statErr := os.Stat(filepath.Join(st.issuesDir, "config.json"))
	facts.ConfigMissing = os.IsNotExist(statErr)
	if facts.ConfigMissing {
		facts.LegacyLoad = st.observeLegacyLoad()
	}
	return facts
}

func (st *repoSetup) observeLegacyLoad() bootstrap.LegacyLoad {
	if !st.legacyMigrated || st.legacyBackup == "" {
		return bootstrap.LegacyLoadUnused
	}
	cfg, err := config.LoadConfig(armIO(), filepath.Join(st.legacyBackup, "config.json"))
	if err == nil {
		st.legacyConfig = &cfg
		return bootstrap.LegacyLoadOK
	}
	if errors.Is(err, os.ErrNotExist) {
		return bootstrap.LegacyLoadMissing
	}
	st.legacyConfigErr = err
	return bootstrap.LegacyLoadInvalid
}

func (st *repoSetup) execStep(step bootstrap.Step) error {
	switch step.Kind {
	case bootstrap.StepPrepareDirs:
		return st.prepareDirs()
	case bootstrap.StepLegacyConfigWarn, bootstrap.StepNoteBackups, bootstrap.StepPrintStatus:
		st.sideEffect(step.Kind)
		return nil
	case bootstrap.StepCopyLegacy:
		return st.copyLegacy()
	case bootstrap.StepConfigWrite, bootstrap.StepInitConfig:
		return st.writePlannedConfig(step.ConfigSource)
	case bootstrap.StepCommitMigrated, bootstrap.StepCommitInitConfig:
		return st.commitStep(step)
	case bootstrap.StepGitignore:
		return st.writeGitignore()
	case bootstrap.StepSchema:
		return st.writeSchema()
	case bootstrap.StepHookTemplates:
		return st.writeHookTemplates()
	case bootstrap.StepInstallHooks:
		return st.installManagedHooks()
	case bootstrap.StepCommitObsoleteHooks:
		return commitObsoleteHookTemplateRemovals(st.env, st.worktreePath, st.collapsed)
	case bootstrap.StepEnsureWorker:
		return st.ensureWorker()
	case bootstrap.StepChainCollapse:
		return st.chainCollapse()
	case bootstrap.StepCommitScaffolding:
		return commitOpsScaffolding(st.env, st.worktreePath, st.collapsed)
	default:
		return fmt.Errorf("unknown repo setup step %s", step.Kind)
	}
}

func (st *repoSetup) sideEffect(kind bootstrap.StepKind) {
	switch kind {
	case bootstrap.StepLegacyConfigWarn:
		st.warnLegacyConfig()
	case bootstrap.StepNoteBackups:
		st.noteBackups()
	case bootstrap.StepPrintStatus:
		st.printStatus()
	}
}

func (st *repoSetup) prepareDirs() error {
	for _, rel := range bootstrap.ScaffoldRelDirs() {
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
	if msg, ok := bootstrap.LegacySkipNote(skipped); ok {
		_, _ = fmt.Fprint(st.cmd.OutOrStdout(), msg)
	}
	return nil
}

func (st *repoSetup) writePlannedConfig(src bootstrap.ConfigSource) error {
	var cfg config.Config
	if src == bootstrap.ConfigFromLegacy {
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

func (st *repoSetup) commitStep(step bootstrap.Step) error {
	client := gitWith(st.env, st.worktreePath)
	if err := client.AddPaths(step.Stage); err != nil {
		if step.Kind == bootstrap.StepCommitMigrated {
			return fmt.Errorf("stage migrated data (legacy data preserved at %s): %w", st.legacyBackup, err)
		}
		return fmt.Errorf("stage config: %w", err)
	}
	if err := client.CommitPathsNoVerify(step.CommitMsg, step.Scope); err != nil {
		if step.Kind == bootstrap.StepCommitMigrated {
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
	if msg, ok := bootstrap.StrandedBackupNote(listMigrationBackups(st.repoPath)); ok {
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
	if !bootstrap.ShouldInitWorker(ok) {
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
	_, _ = fmt.Fprint(st.cmd.OutOrStdout(), bootstrap.DualMigratedLine(backup))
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
	status, format := bootstrap.StatusLine(st.fresh, st.collapsed)
	st.result.Status = status
	_, _ = fmt.Fprintf(st.cmd.OutOrStdout(), format, st.issuesDir)
}

func (st *repoSetup) failLegacy(err error, op, rolledBack string) error {
	return failAfterLegacyMigration(
		st.env, st.legacyMigrated, st.repoPath, st.legacyBackup, st.preMigrationSHA, st.migrationCommitted,
		err, op, rolledBack,
	)
}

func readLegacyFacts(repoPath string) bootstrap.LegacyFacts {
	var facts bootstrap.LegacyFacts
	legacyDir := filepath.Join(repoPath, config.StateDirName)
	if gitMarker, err := os.Stat(filepath.Join(legacyDir, ".git")); err == nil && !gitMarker.IsDir() {
		facts.CollapsedMarker = true
		return facts
	}
	info, err := os.Stat(filepath.Join(legacyDir, "ops"))
	if err != nil {
		if os.IsNotExist(err) {
			facts.OpsMissing = true
			return facts
		}
		facts.StatErr = err.Error()
		return facts
	}
	if !info.IsDir() {
		facts.OpsNotDir = true
		return facts
	}
	entries, err := os.ReadDir(filepath.Join(legacyDir, "ops"))
	if err != nil {
		facts.OpsReadErr = err.Error()
		return facts
	}
	facts.OpsEntries = len(entries)
	return facts
}

func migrateLegacySingleBranchOps(env Env, repoPath string) (bool, string, string, bool, error) {
	plan := bootstrap.PlanLegacy(readLegacyFacts(repoPath))
	if plan.Fail != "" {
		return false, "", "", false, errors.New(plan.Fail)
	}
	if !plan.Proceed {
		return false, "", "", false, nil
	}

	backupDir := uniqueTimestampedDir(repoPath, ".armature.migrated")
	gitClient := gitWith(env, repoPath)
	track := bootstrap.PlanLegacyTrack(gitClient.IsTracked(config.StateDirName))
	preMigrationSHA := ""
	if track.TouchIndex {
		var err error
		preMigrationSHA, err = gitClient.HeadSHA()
		if err != nil {
			return false, "", preMigrationSHA, false, fmt.Errorf("capture pre-migration HEAD: %w", err)
		}
		_ = gitClient.RemoveFromIndex(config.StateDirName) //nolint:errcheck // re-staged on the rename failure path
	}

	legacyArmatureDir := filepath.Join(repoPath, config.StateDirName)
	if err := os.Rename(legacyArmatureDir, backupDir); err != nil {
		if track.TouchIndex {
			if addErr := gitClient.AddPaths([]string{config.StateDirName}); addErr != nil {
				return false, "", preMigrationSHA, false, fmt.Errorf(
					"backup legacy .armature directory: %w; re-stage .armature after failed rename: %w", err, addErr,
				)
			}
		}
		return false, "", preMigrationSHA, false, fmt.Errorf("backup legacy .armature directory: %w", err)
	}

	if track.TouchIndex {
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
	return true, backupDir, preMigrationSHA, track.TouchIndex, nil
}

func migrateDualBranchToCollapsed(env Env, repoPath string) (bool, string, error) {
	facts := readCollapseFacts(env, repoPath)
	plan, err := bootstrap.PlanCollapse(facts)
	if err != nil {
		return false, "", err
	}
	if plan.Skip {
		return false, "", nil
	}
	return runCollapse(env, repoPath, plan)
}

func readCollapseFacts(env Env, repoPath string) bootstrap.CollapseFacts {
	var facts bootstrap.CollapseFacts
	armPath := filepath.Join(repoPath, ".arm")
	if worktreeGitFile(armPath) {
		facts.ArmGit = bootstrap.GitMarkerWorktreeFile
	}
	if facts.ArmGit != bootstrap.GitMarkerWorktreeFile {
		return facts
	}
	_, err := os.Stat(filepath.Join(armPath, config.StateDirName))
	switch {
	case err == nil:
		facts.Inner = bootstrap.InnerPresent
	case os.IsNotExist(err):
		facts.Inner = bootstrap.InnerMissing
	default:
		facts.Inner = bootstrap.InnerStatError
		facts.InnerErr = err.Error()
	}
	if !bootstrap.NeedsCollapseDirt(facts) {
		return facts
	}
	entries, err := gitWith(env, armPath).DirtyEntries()
	if err != nil {
		facts.DirtyErr = err.Error()
		return facts
	}
	for _, entry := range entries {
		facts.Dirty = append(facts.Dirty, bootstrap.DirtyPath{
			Path: entry.Path, Untracked: entry.Untracked, Ignored: entry.Ignored,
		})
	}
	return facts
}

func runCollapse(env Env, repoPath string, plan bootstrap.CollapsePlan) (bool, string, error) {
	armPath := filepath.Join(repoPath, ".arm")
	if err := commitCollapseDebris(env, armPath, plan); err != nil {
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

func commitCollapseDebris(env Env, armPath string, plan bootstrap.CollapsePlan) error {
	if !plan.CommitDebris {
		return nil
	}
	client := gitWith(env, armPath)
	if err := client.AddPaths(plan.Debris); err != nil {
		return fmt.Errorf("stage pre-LNGHZN-B1 sources debris for reconciliation: %w", err)
	}
	if err := client.CommitWithMessage(bootstrap.CommitSourcesDebris); err != nil {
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
	start := bootstrap.PlanFlattenStart(statErr == nil, legacyConfig)
	if start.Active {
		if err := applyFlatten(env, repoPath, newPath, armPath, backup, preSHA, inner, start); err != nil {
			return err
		}
	}
	if err := gitWith(env, repoPath).SetGitConfig("armature.ops-worktree-path", newPath); err != nil {
		if bootstrap.ShouldRollbackConfigFailure(start.Active) {
			return rollbackCollapse(env, repoPath, newPath, armPath, backup, preSHA, fmt.Errorf("set git config: %w", err))
		}
		return bootstrap.CollapseConfigCommittedError(err, newPath, backup)
	}
	_ = gitWith(env, repoPath).UnsetGitConfig("armature.mode") //nolint:errcheck // mode is retired; unset is best-effort
	return nil
}

func applyFlatten(
	env Env,
	repoPath, newPath, armPath, backup, preSHA, inner string,
	start bootstrap.FlattenStart,
) error {
	rb := func(cause error) error {
		return rollbackCollapse(env, repoPath, newPath, armPath, backup, preSHA, cause)
	}
	if _, err := copyLegacyOpsToNewWorktree(inner, newPath); err != nil {
		return rb(fmt.Errorf("copy legacy ops to worktree root: %w", err))
	}
	if start.CopyConfig {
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
	for _, rel := range bootstrap.CollapseRoots() {
		if _, err := os.Stat(filepath.Join(newPath, rel)); err == nil {
			stage = append(stage, rel)
		}
	}
	if bootstrap.ShouldStage(stage) {
		if err := client.AddPaths(stage); err != nil {
			return rb(fmt.Errorf("stage collapsed layout files: %w", err))
		}
	}
	if err := client.CommitPathsNoVerify(bootstrap.CommitCollapsedLayout, "."); err != nil {
		return rb(fmt.Errorf("commit collapsed layout: %w", err))
	}
	return nil
}

func rollbackCollapse(env Env, repoPath, newPath, armPath, backup, preSHA string, cause error) error {
	if resetErr := gitWith(env, newPath).ResetHard(preSHA); resetErr != nil {
		return fmt.Errorf("%w; additionally, reset collapsed worktree failed: %w (backup at %s)", cause, resetErr, backup)
	}
	for _, rel := range bootstrap.CollapseRoots() {
		if removeErr := os.RemoveAll(filepath.Join(newPath, rel)); removeErr != nil {
			return fmt.Errorf("%w; additionally, remove flattened %s during rollback: %w (backup at %s)", cause, rel, removeErr, backup)
		}
	}
	for _, rel := range bootstrap.CollapseRoots() {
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
