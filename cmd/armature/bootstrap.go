package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/scullxbones/armature/internal/adapters"
	"github.com/scullxbones/armature/internal/bootstrap"
	"github.com/scullxbones/armature/internal/config"
	"github.com/scullxbones/armature/internal/harnesshook"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/reposetup"
	"github.com/scullxbones/armature/internal/skillsembed"
	"github.com/spf13/cobra"
)

type RepoSetupResult struct {
	Status       string   `json:"status"`
	SkippedHooks []string `json:"skipped_hooks,omitempty"`
	Error        string   `json:"error,omitempty"`
}

type BootstrapResult struct {
	RepoSetup    RepoSetupResult                   `json:"repo_setup"`
	HarnessSetup []bootstrap.HarnessArtifactResult `json:"harness_setup"`
}

func silenceHumanStdoutWhenStructured(cmd *cobra.Command, format string) *cobra.Command {
	if isStructuredFormat(format) {
		silentCmd := &cobra.Command{}
		silentCmd.SetOut(io.Discard)
		return silentCmd
	}
	return cmd
}

func newBootstrapCmd() *cobra.Command {
	var global bool
	var withHooks bool
	var platforms []string

	cmd := &cobra.Command{
		Use:   "bootstrap [--global] [--with-hooks] [--platform <name>]",
		Short: "Bootstrap Armature: initialize repo and deploy harness artifacts",
		Long: `Initialize a repository for Armature coordination and optionally deploy harness artifacts
(skills, plugin metadata, harness hook configs).

By default, artifacts deploy to .claude/ (local). Use --global to deploy to ~/.claude/ instead.
Use --with-hooks to also write harness hook configuration (both require --platform support).
Use --platform to restrict bootstrap to specific platforms (can be repeated); default is all verified platforms.

The command is idempotent: running it multiple times has the same effect as running it once.`,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			applyTTYDetectionPolicy(cmd.Root())
			// Override skips the root hook; still enforce the Git floor here.
			return requireMinGitPreRun(cmd)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			repoPath, err := filepath.Abs(repoPathFromCmd(cmd))
			if err != nil {
				return fmt.Errorf("resolve repo path: %w", err)
			}
			format, _ := cmd.Root().PersistentFlags().GetString("format")
			plan, err := planHarness(platforms, global, withHooks)
			if err != nil {
				return err
			}
			outCmd := silenceHumanStdoutWhenStructured(cmd, format)
			repoSetupResult, err := runRepoSetup(outCmd, repoPath)
			if err != nil {
				return reportRepoSetupFailure(cmd, format, repoSetupResult, err)
			}
			harnessResults, err := executeHarnessSetup(outCmd, plan, repoPath, global)
			if err != nil {
				return reportHarnessFailure(cmd, format, repoSetupResult, harnessResults, err)
			}
			return reportBootstrapSuccess(cmd, format, repoSetupResult, harnessResults)
		},
	}

	cmd.Flags().BoolVar(&global, "global", false, "deploy to ~/.claude/ instead of .claude/")
	cmd.Flags().BoolVar(&withHooks, "with-hooks", false, "also write harness hook configuration")
	cmd.Flags().StringSliceVar(&platforms, "platform", nil, "restrict to specific platform(s) (can be repeated)")
	return cmd
}

func writeBootstrapJSON(w io.Writer, result BootstrapResult) error {
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintln(w, string(data))
	return nil
}

func harnessArtifactResult(
	platform bootstrap.Platform,
	artifact bootstrap.ArtifactKind,
	status bootstrap.ArtifactStatus,
	action bootstrap.ActionKind,
	note, errMsg string,
) bootstrap.HarnessArtifactResult {
	return bootstrap.HarnessArtifactResult{
		Platform: platform,
		Artifact: artifact,
		Status:   status,
		Action:   action,
		Note:     note,
		Error:    errMsg,
	}
}

func failHarnessInstall(
	results *[]bootstrap.HarnessArtifactResult,
	platform bootstrap.Platform,
	artifact bootstrap.ArtifactKind,
	verb, platformName string,
	err error,
) error {
	*results = append(*results, harnessArtifactResult(
		platform, artifact, bootstrap.StatusError, bootstrap.ActionInstall, "", err.Error(),
	))
	return fmt.Errorf("%s for %s: %w", verb, platformName, err)
}

func recordArtifactAction(
	results *[]bootstrap.HarnessArtifactResult,
	platform bootstrap.Platform,
	artifact bootstrap.ArtifactKind,
	action bootstrap.ActionKind,
) {
	switch action {
	case bootstrap.ActionInstall:
		return
	case bootstrap.ActionUnsupported:
		*results = append(*results, harnessArtifactResult(platform, artifact, bootstrap.StatusUnsupported, action, "", ""))
	case bootstrap.ActionSkip:
		*results = append(*results, harnessArtifactResult(platform, artifact, bootstrap.StatusSkipped, action, "", ""))
	}
}

func executeHarnessSetup(cmd *cobra.Command, plan bootstrap.Plan, repoPath string, global bool) ([]bootstrap.HarnessArtifactResult, error) {
	var results []bootstrap.HarnessArtifactResult

	var destBase string
	if global {
		home, err := os.UserHomeDir()
		if err != nil {
			return results, fmt.Errorf("resolve home directory: %w", err)
		}
		destBase = home
	} else {
		destBase = repoPath
	}

	for _, row := range plan.Rows {
		platformName := string(row.Platform)

		if row.Skills == bootstrap.ActionInstall {
			skillsDest := filepath.Join(destBase, ".claude", "skills")
			if err := deploySkills(skillsembed.SkillsFS(), skillsDest); err != nil {
				return results, failHarnessInstall(&results, row.Platform, bootstrap.ArtifactSkills, "deploy skills", platformName, err)
			}
			if err := deployFlatSkills(skillsembed.SkillsFS(), skillsDest); err != nil {
				return results, failHarnessInstall(&results, row.Platform, bootstrap.ArtifactSkills, "deploy flat skills", platformName, err)
			}
			if err := deployRepoAgentSkills(repoPath, skillsDest); err != nil {
				return results, failHarnessInstall(&results, row.Platform, bootstrap.ArtifactSkills, "deploy repo agent skills", platformName, err)
			}
			results = append(results, harnessArtifactResult(
				row.Platform, bootstrap.ArtifactSkills, bootstrap.StatusOK, bootstrap.ActionInstall,
				fmt.Sprintf("Deployed to %s", skillsDest), "",
			))
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Deployed skills to %s for %s\n", skillsDest, platformName)
		} else {
			recordArtifactAction(&results, row.Platform, bootstrap.ArtifactSkills, row.Skills)
		}

		if row.PluginMetadata == bootstrap.ActionInstall {
			pluginName, err := pluginNameFromSkillsFS(skillsembed.SkillsFS())
			if err != nil {
				return results, fmt.Errorf("extract plugin name: %w", err)
			}

			pluginsDest := filepath.Join(destBase, ".claude", "plugins", pluginName)
			if err := deployPlugin(skillsembed.SkillsFS(), pluginsDest); err != nil {
				return results, failHarnessInstall(&results, row.Platform, bootstrap.ArtifactPluginMetadata, "deploy plugin metadata", platformName, err)
			}
			results = append(results, harnessArtifactResult(
				row.Platform, bootstrap.ArtifactPluginMetadata, bootstrap.StatusOK, bootstrap.ActionInstall,
				fmt.Sprintf("Deployed to %s", pluginsDest), "",
			))
			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Deployed plugin configuration to %s for %s\n", pluginsDest, platformName)
		} else {
			recordArtifactAction(&results, row.Platform, bootstrap.ArtifactPluginMetadata, row.PluginMetadata)
		}

		if row.HarnessHookConfig == bootstrap.ActionInstall {
			adapter, err := harnesshook.NewAdapterForPlatform(armIO(), platformName)
			if err != nil {
				return results, failHarnessInstall(&results, row.Platform, bootstrap.ArtifactHarnessHookConfig, "create adapter", platformName, err)
			}

			owned, err := adapter.OwnsConfig(destBase)
			if err != nil {
				return results, fmt.Errorf("check config ownership for %s: %w", platformName, err)
			}
			if !owned {
				results = append(results, harnessArtifactResult(
					row.Platform, bootstrap.ArtifactHarnessHookConfig, bootstrap.StatusSkipped, bootstrap.ActionInstall,
					"existing config not managed by Armature", "",
				))
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Skipped harness hook config for %s (not managed by Armature)\n", platformName)
			} else {
				if err := adapter.WriteConfig(destBase); err != nil {
					return results, failHarnessInstall(&results, row.Platform, bootstrap.ArtifactHarnessHookConfig, "write harness hook config", platformName, err)
				}
				results = append(results, harnessArtifactResult(
					row.Platform, bootstrap.ArtifactHarnessHookConfig, bootstrap.StatusOK, bootstrap.ActionInstall, "", "",
				))
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Deployed harness hook config for %s\n", platformName)
			}
		} else {
			recordArtifactAction(&results, row.Platform, bootstrap.ArtifactHarnessHookConfig, row.HarnessHookConfig)
		}
	}

	return results, nil
}

const postMergeHookTemplate = `#!/bin/sh
# armature:managed
# Armature post-merge hook: auto-detect merged branches and transition done issues to merged.
# Branch-aware: skips on _armature since ops are committed directly there.
# To activate: cp this file to .git/hooks/post-merge && chmod +x .git/hooks/post-merge

# Skip on _armature branch where ops logs are committed directly
current_branch=$(git symbolic-ref --short HEAD 2>/dev/null)
if [ "$current_branch" = "_armature" ]; then
  exit 0
fi

arm sync
`

const postCommitHookTemplate = `#!/bin/sh
# armature:managed
# Armature post-commit hook: delegate to native arm hook run.
# Git exports GIT_DIR / GIT_INDEX_FILE / … for this hook; nested git against
# the ops worktree must not inherit them (index would mis-resolve).
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_OBJECT_DIRECTORY GIT_COMMON_DIR
arm hook run post-commit
`

const preCommitHookTemplate = `#!/bin/sh
# armature:managed
# Armature pre-commit hook: delegate to native arm hook run.
# Git exports GIT_DIR / GIT_INDEX_FILE / … for this hook; nested git against
# the ops worktree must not inherit them (index would mis-resolve).
# Fail-loud on code branches (I3) when arm is present. Skip _armature so
# ops commits do not require config.json. If arm is not on PATH, do not
# block the commit (test sandboxes and incomplete PATH); the Go path still
# prints the dual-branch remediation line when it refuses.
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_OBJECT_DIRECTORY GIT_COMMON_DIR
current_branch=$(git symbolic-ref --short HEAD 2>/dev/null)
if [ "$current_branch" = "_armature" ]; then
  exit 0
fi
command -v arm >/dev/null 2>&1 || exit 0
arm hook run pre-commit
`

func installHooks(repoPath string, issuesDir string) ([]string, error) {
	hooksDir := filepath.Join(issuesDir, "hooks")
	gitHooksDir := filepath.Join(repoPath, ".git", "hooks")

	if err := os.MkdirAll(gitHooksDir, 0o750); err != nil {
		return nil, fmt.Errorf("create .git/hooks directory: %w", err)
	}

	hooks := []string{"pre-commit", "post-commit", "post-merge"}
	var skipped []string

	for _, hook := range hooks {
		templatePath := filepath.Join(hooksDir, hook+".sh.template")
		hookPath := filepath.Join(gitHooksDir, hook)

		content, err := os.ReadFile(templatePath) //nolint:gosec
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return skipped, fmt.Errorf("read hook template %s: %w", hook, err)
		}

		if existing, readErr := os.ReadFile(hookPath); readErr == nil { //nolint:gosec
			if !isArmatureManagedHook(string(existing)) {
				skipped = append(skipped, hook)
				continue
			}
		} else if !os.IsNotExist(readErr) {
			return skipped, fmt.Errorf("check hook %s: %w", hook, readErr)
		}

		if err := os.WriteFile(hookPath, content, 0o755); err != nil { //nolint:gosec // git hooks require executable bit
			return skipped, fmt.Errorf("install hook %s: %w", hook, err)
		}
	}

	if err := removeObsoleteHooks(gitHooksDir, hooksDir); err != nil {
		return skipped, err
	}

	return skipped, nil
}

func isArmatureManagedHook(content string) bool {
	return strings.Contains(content, "# armature:managed") ||
		(strings.HasPrefix(strings.TrimSpace(content), "#!/bin/sh") &&
			strings.Contains(content, "\n# Armature "))
}

func obsoleteHooks() []string {
	return []string{"prepare-commit-msg"}
}

func removeObsoleteHooks(gitHooksDir, hooksDir string) error {
	for _, hook := range obsoleteHooks() {
		templatePath := filepath.Join(hooksDir, hook+".sh.template")
		if err := os.Remove(templatePath); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove obsolete hook template %s: %w", hook, err)
		}

		hookPath := filepath.Join(gitHooksDir, hook)
		existing, err := os.ReadFile(hookPath) //nolint:gosec
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return fmt.Errorf("check obsolete hook %s: %w", hook, err)
		}
		if !isArmatureManagedHook(string(existing)) {
			continue
		}
		if err := os.Remove(hookPath); err != nil {
			return fmt.Errorf("remove obsolete hook %s: %w", hook, err)
		}
	}
	return nil
}

func commitOpsScaffolding(env Env, worktreePath string, isCollapsedLayout bool) error {
	client := gitWith(env, worktreePath)
	prefix := ""
	if !isCollapsedLayout {
		prefix = config.StateDirName + "/"
	}
	paths := []string{
		prefix + ".gitignore",
		prefix + "ops/SCHEMA",
	}
	if err := untrackLocalOnlyPaths(client, prefix); err != nil {
		return err
	}
	if err := client.AddPaths(paths); err != nil {
		return fmt.Errorf("stage ops scaffolding: %w", err)
	}
	if err := client.CommitPathsNoVerify("chore: refresh ops scaffolding", paths...); err != nil {
		return fmt.Errorf("commit ops scaffolding: %w", err)
	}
	return nil
}

func untrackLocalOnlyPaths(client *adapters.Client, prefix string) error {
	sidecars := []string{prefix + "gates", prefix + "review", prefix + "hooks/*.sh.template"}
	tracked := false
	for _, sidecar := range sidecars {
		if client.IsTracked(sidecar) {
			tracked = true
			break
		}
	}
	staged, err := client.StagedPaths()
	if err != nil {
		return fmt.Errorf("inspect ops index before untracking sidecars: %w", err)
	}
	pending, unrelated := partitionLocalOnlyStaged(staged, prefix)
	if len(unrelated) > 0 && (tracked || len(pending) > 0) {
		return fmt.Errorf(
			"refusing to untrack local-only ops paths: unrelated staged changes in the ops worktree would be swept into the cleanup commit: %s",
			strings.Join(unrelated, ", "),
		)
	}
	if !tracked && len(pending) == 0 {
		return nil
	}

	removedPaths := append([]string(nil), pending...)
	if tracked {
		for _, sidecar := range sidecars {
			if !client.IsTracked(sidecar) {
				continue
			}
			if err := client.RemoveFromIndex(sidecar); err != nil {
				return restoreIndexKeeping(client, removedPaths, fmt.Errorf("untrack sidecar %s: %w", sidecar, err))
			}
		}
		stagedAfter, stagedErr := client.StagedPaths()
		if stagedErr != nil {
			return restoreIndexKeeping(client, removedPaths, fmt.Errorf("inspect ops index after untracking sidecars: %w", stagedErr))
		}
		removedPaths = stagedAfter
	}
	if len(removedPaths) == 0 {
		return nil
	}
	if err := client.CommitIndexNoVerify("chore: untrack local-only ops scaffolding"); err != nil {
		return restoreIndexKeeping(client, removedPaths, fmt.Errorf("commit local-only untracking: %w", err))
	}
	return nil
}

func restoreIndexKeeping(client *adapters.Client, paths []string, primary error) error {
	if restoreErr := client.RestoreIndexFromHEAD(paths); restoreErr != nil {
		return fmt.Errorf("%w (also restore staged removals: %v)", primary, restoreErr)
	}
	return primary
}

func partitionLocalOnlyStaged(staged []string, prefix string) (pending, unrelated []string) {
	for _, p := range staged {
		if isLocalOnlyUntrackPath(p, prefix) {
			pending = append(pending, p)
			continue
		}
		unrelated = append(unrelated, p)
	}
	return pending, unrelated
}

func isLocalOnlyUntrackPath(path, prefix string) bool {
	switch {
	case path == prefix+"gates" || strings.HasPrefix(path, prefix+"gates/"):
		return true
	case path == prefix+"review" || strings.HasPrefix(path, prefix+"review/"):
		return true
	case strings.HasPrefix(path, prefix+"hooks/") && strings.HasSuffix(path, ".sh.template"):
		return true
	default:
		return false
	}
}

func writeScaffoldingMonotonic(path, label string, content []byte, warn io.Writer) error {
	existing, err := os.ReadFile(path) //nolint:gosec
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read %s: %w", label, err)
	}
	if tracked, ok := ops.ParseScaffoldingVersion(string(existing)); ok && tracked > ops.ScaffoldingVersion {
		_, _ = fmt.Fprintf(warn,
			"Warning: %s was written by a newer arm (scaffolding version %d > %d); leaving it alone. Upgrade arm to regenerate it.\n",
			path, tracked, ops.ScaffoldingVersion)
		return nil
	}
	if err := os.WriteFile(path, content, 0o600); err != nil {
		return fmt.Errorf("write %s: %w", label, err)
	}
	return nil
}

func commitObsoleteHookTemplateRemovals(env Env, worktreePath string, isCollapsedLayout bool) error {
	client := gitWith(env, worktreePath)
	prefix := "hooks/"
	if !isCollapsedLayout {
		prefix = config.StateDirName + "/hooks/"
	}
	var paths []string
	for _, hook := range obsoleteHooks() {
		rel := prefix + hook + ".sh.template"
		if !client.IsTracked(rel) {
			continue
		}
		if err := client.RemoveTree(rel); err != nil {
			return fmt.Errorf("remove tracked obsolete hook template %s: %w", rel, err)
		}
		paths = append(paths, rel)
	}
	if len(paths) == 0 {
		return nil
	}
	if err := client.CommitPathsNoVerify("chore: remove obsolete hook templates", paths...); err != nil {
		return fmt.Errorf("commit obsolete hook template removal: %w", err)
	}
	return nil
}

func uniqueTimestampedDir(repoPath, prefix string) string {
	timestamp := time.Now().Format("20060102150405")
	backupDir := filepath.Join(repoPath, fmt.Sprintf("%s-%s", prefix, timestamp))
	for i := 2; ; i++ {
		if _, err := os.Lstat(backupDir); os.IsNotExist(err) {
			return backupDir
		}
		backupDir = filepath.Join(repoPath, fmt.Sprintf("%s-%s-%d", prefix, timestamp, i))
	}
}

func failAfterLegacyMigration(
	env Env,
	migrated bool,
	repoPath, backupDir, preMigrationSHA string,
	migrationCommitted bool,
	err error,
	op, rolledBackMsg string,
) error {
	if migrated {
		if rbErr := rollbackLegacyMigration(env, repoPath, backupDir, preMigrationSHA, migrationCommitted); rbErr != nil {
			return fmt.Errorf(
				"%s: %w; additionally, rollback of legacy migration failed: %w (backup left at %s)",
				op, err, rbErr, backupDir,
			)
		}
		if migrationCommitted && preMigrationSHA != "" {
			return fmt.Errorf("%s: %w (%s; backup left at %s)", op, err, rolledBackMsg, backupDir)
		}
	}
	return fmt.Errorf("%s: %w", op, err)
}

func rollbackLegacyMigration(env Env, repoPath, backupDir, preMigrationSHA string, committed bool) error {
	if committed {
		gitClient := gitWith(env, repoPath)
		currentBranch, err := gitClient.CurrentBranch()
		if err != nil {
			return fmt.Errorf("determine current branch before rollback reset: %w (backup left at %s)", err, backupDir)
		}
		if currentBranch == "_armature" {
			return fmt.Errorf(
				"refusing to reset --hard while HEAD is on _armature (would corrupt ops branch history); "+
					"backup left at %s for manual recovery", backupDir,
			)
		}
		target := preMigrationSHA
		if target == "" {
			target = "HEAD~1"
		}
		if err := gitClient.ResetHard(target); err != nil {
			return fmt.Errorf("revert migration commit: %w", err)
		}
		return nil
	}

	legacyArmatureDir := filepath.Join(repoPath, config.StateDirName)
	if err := os.Rename(backupDir, legacyArmatureDir); err != nil {
		return fmt.Errorf("restore .armature from backup %s: %w", backupDir, err)
	}
	return nil
}

func copyLegacyOpsToNewWorktree(backupDir string, newIssuesDir string) (int, error) {
	legacyDirs := []string{"ops", "templates", "hooks", "review", "sources"}

	skippedCount := 0
	for _, dirName := range legacyDirs {
		legacyDir := filepath.Join(backupDir, dirName)
		entries, err := os.ReadDir(legacyDir)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return skippedCount, fmt.Errorf("read legacy %s directory from backup: %w", dirName, err)
		}

		newDir := filepath.Join(newIssuesDir, dirName)
		if err := os.MkdirAll(newDir, 0o750); err != nil {
			return skippedCount, fmt.Errorf("create %s directory: %w", dirName, err)
		}
		for _, entry := range entries {
			srcPath := filepath.Join(legacyDir, entry.Name())
			dstPath := filepath.Join(newDir, entry.Name())

			if dirName == "ops" && strings.HasSuffix(entry.Name(), ".log") {
				if _, err := os.Stat(dstPath); err == nil {
					appended, err := mergeAppendOnlyLog(srcPath, dstPath)
					if err != nil {
						return skippedCount, fmt.Errorf("merge legacy %s log %s: %w", dirName, entry.Name(), err)
					}
					skippedCount += appended
					continue
				}
			}

			skipped, err := copyRecursive(srcPath, dstPath)
			if err != nil {
				return skippedCount, fmt.Errorf("copy legacy %s file %s: %w", dirName, entry.Name(), err)
			}
			skippedCount += skipped
		}
	}

	return skippedCount, nil
}

func listMigrationBackups(repoPath string) []string {
	entries, err := os.ReadDir(repoPath)
	if err != nil {
		return nil
	}

	var backups []string
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".armature.migrated-") || strings.HasPrefix(name, ".arm.collapsed-") {
			backups = append(backups, name)
		}
	}
	slices.Sort(backups)
	return backups
}

func mergeAppendOnlyLog(srcPath, dstPath string) (int, error) {
	srcContent, err := os.ReadFile(srcPath) //nolint:gosec
	if err != nil {
		return 0, fmt.Errorf("read source log: %w", err)
	}
	dstContent, err := os.ReadFile(dstPath) //nolint:gosec
	if err != nil {
		return 0, fmt.Errorf("read destination log: %w", err)
	}

	existing := make(map[string]struct{})
	for _, line := range strings.Split(strings.TrimRight(string(dstContent), "\n"), "\n") {
		if line != "" {
			existing[line] = struct{}{}
		}
	}

	var merged []string
	appended := 0
	for _, line := range strings.Split(strings.TrimRight(string(srcContent), "\n"), "\n") {
		if line == "" {
			continue
		}
		if _, ok := existing[line]; ok {
			continue
		}
		existing[line] = struct{}{}
		merged = append(merged, line)
		appended++
	}

	if appended == 0 {
		return 0, nil
	}

	mergedContent := string(dstContent)
	if len(mergedContent) > 0 && !strings.HasSuffix(mergedContent, "\n") {
		mergedContent += "\n"
	}
	mergedContent += strings.Join(merged, "\n")
	if !strings.HasSuffix(mergedContent, "\n") {
		mergedContent += "\n"
	}
	if err := adapters.WriteFile(dstPath, []byte(mergedContent), 0o600); err != nil {
		return 0, fmt.Errorf("write merged log: %w", err)
	}
	return appended, nil
}

func copyRecursive(src string, dst string) (int, error) {
	info, err := os.Stat(src)
	if err != nil {
		return 0, fmt.Errorf("stat source: %w", err)
	}

	if info.IsDir() {
		if err := os.MkdirAll(dst, info.Mode()); err != nil {
			return 0, fmt.Errorf("create directory: %w", err)
		}

		entries, err := os.ReadDir(src)
		if err != nil {
			return 0, fmt.Errorf("read directory: %w", err)
		}

		skippedCount := 0
		for _, entry := range entries {
			srcPath := filepath.Join(src, entry.Name())
			dstPath := filepath.Join(dst, entry.Name())
			skipped, err := copyRecursive(srcPath, dstPath)
			if err != nil {
				return skippedCount, err
			}
			skippedCount += skipped
		}
		return skippedCount, nil
	}

	if _, err := os.Stat(dst); err == nil {
		return 1, nil
	} else if !os.IsNotExist(err) {
		return 0, fmt.Errorf("stat destination: %w", err)
	}

	content, err := adapters.ReadFile(src)
	if err != nil {
		return 0, fmt.Errorf("read file: %w", err)
	}

	if err := adapters.WriteFile(dst, content, info.Mode()); err != nil {
		return 0, fmt.Errorf("write file: %w", err)
	}

	return 0, nil
}

func printCollapseMigrationBackupGuidance(cmd *cobra.Command, backupDir string) {
	_, _ = fmt.Fprint(cmd.OutOrStdout(), reposetup.Notice("guidance", backupDir))
}

func updateGitExclude(repoPath string, addPattern, removePattern string) error {
	_, err := updateGitExcludeTracked(repoPath, addPattern, removePattern)
	return err
}

func updateGitExcludeTracked(repoPath string, addPattern, removePattern string) (bool, error) {
	flock, err := acquireBlockingGitExcludeFlock(repoPath)
	if err != nil {
		return false, err
	}
	defer flock.Release()
	return updateGitExcludeTrackedLocked(repoPath, addPattern, removePattern)
}

func updateGitExcludeTrackedLocked(repoPath, addPattern, removePattern string) (bool, error) {
	gitDir, err := resolveCommonGitDir(repoPath)
	if err != nil {
		return false, err
	}
	excludePath := filepath.Join(gitDir, "info", "exclude")

	infoDir := filepath.Dir(excludePath)
	if err := os.MkdirAll(infoDir, 0o750); err != nil {
		return false, fmt.Errorf("create .git/info directory: %w", err)
	}

	var currentContent string
	if data, err := os.ReadFile(excludePath); err == nil { //nolint:gosec
		currentContent = string(data)
	} else if !os.IsNotExist(err) {
		return false, fmt.Errorf("read .git/info/exclude: %w", err)
	}

	var newContent string
	if removePattern != "" {
		var filteredLines []string
		for line := range strings.SplitSeq(currentContent, "\n") {
			if strings.TrimSpace(line) != removePattern {
				filteredLines = append(filteredLines, line)
			}
		}
		newContent = strings.Join(filteredLines, "\n")
	} else {
		newContent = currentContent
	}

	found := addPattern == ""
	if addPattern != "" {
		for line := range strings.SplitSeq(newContent, "\n") {
			if strings.TrimSpace(line) == addPattern {
				found = true
				break
			}
		}
	}

	added := !found
	if added {
		if len(newContent) > 0 && !strings.HasSuffix(newContent, "\n") {
			newContent += "\n"
		}
		newContent += addPattern + "\n"
	}

	if err := adapters.WriteFile(excludePath, []byte(newContent), 0o600); err != nil {
		return false, fmt.Errorf("write .git/info/exclude: %w", err)
	}

	return added, nil
}
