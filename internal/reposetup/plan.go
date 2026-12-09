package reposetup

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/scullxbones/armature/internal/bootstrap"
)

// StateDirName is the collapsed ops directory. It matches config.StateDirName.
const stateDirName = ".armature"

// ArmWorktreeDir is the pre-collapse ops worktree directory.
const armWorktreeDir = ".arm"

// OpsBranchName is the git branch that holds Armature ops.
const opsBranchName = "_armature"

const (
	// CommitSourcesDebris is the commit that reconciles pre-LNGHZN-B1 sources files.
	commitSourcesDebris = "sources: reconcile pre-LNGHZN-B1 uncommitted sources state"
	// CommitCollapsedLayout is the commit that flattens a dual-branch ops worktree.
	commitCollapsedLayout = "chore: collapse .arm/.armature dual-branch layout to single .armature worktree"
	// CommitMigratedLegacy is the commit that records a single-branch ops migration.
	commitMigratedLegacy = "chore: commit migrated legacy ops and config from single-branch layout"
	// CommitInitConfig is the commit that records a fresh ops config.
	commitInitConfig = "chore: init armature config"
)

// Guard is a pure refusal. Refuse is false when bootstrap may continue.
type guard struct {
	Refuse  bool
	Message string
}

// BranchFacts is the branch observation used by PlanBranchGuard.
type branchFacts struct {
	Branch   string
	Known    bool
	RepoPath string
}

// PlanBranchGuard refuses a checkout that is already on the ops branch.
func planBranchGuard(f branchFacts) guard {
	if f.Known && f.Branch == opsBranchName {
		return guard{
			Refuse: true,
			Message: fmt.Sprintf(
				"refusing to bootstrap a checkout of the _armature ops branch (path %s): run bootstrap from the main repository instead",
				f.RepoPath,
			),
		}
	}
	return guard{}
}

// PlanDirtyGuard refuses a code worktree with uncommitted tracked changes.
func planDirtyGuard(dirty bool) guard {
	if dirty {
		return guard{
			Refuse:  true,
			Message: "working tree is dirty (contains uncommitted changes): please commit or stash your changes before running bootstrap",
		}
	}
	return guard{}
}

// ContextFacts is the resolved ops-worktree observation used by PlanContext.
type contextFacts struct {
	Resolved     bool
	WorktreePath string
	WorktreeBase string
	Unmigrated   bool
}

// ContextDecision is the custom-worktree outcome of PlanContext.
type contextDecision struct {
	Refuse     string
	CustomPath string
}

// PlanContext decides whether an existing ops worktree is refused, reused, or ignored.
func planContext(f contextFacts) contextDecision {
	if !f.Resolved {
		return contextDecision{}
	}
	if f.Unmigrated {
		if f.WorktreeBase != armWorktreeDir {
			return contextDecision{Refuse: customUnmigratedRefusal(f.WorktreePath)}
		}
		return contextDecision{}
	}
	if f.WorktreeBase != armWorktreeDir && f.WorktreeBase != stateDirName {
		return contextDecision{CustomPath: f.WorktreePath}
	}
	return contextDecision{}
}

func customUnmigratedRefusal(worktreePath string) string {
	return fmt.Sprintf(
		"repo uses a pre-collapse custom ops worktree at %s; automatic migration supports only .arm. "+
			"Move it to .arm or migrate it manually before running `arm bootstrap`",
		worktreePath,
	)
}

// LegacyFacts is the on-disk shape of a pre-worktree .armature directory.
type legacyFacts struct {
	CollapsedMarker bool
	OpsMissing      bool
	OpsNotDir       bool
	OpsEntries      int
	StatErr         string
	OpsReadErr      string
}

// LegacyPlan is the skip, fail, or proceed decision for a legacy single-branch tree.
type legacyPlan struct {
	Skip    bool
	Proceed bool
	Fail    string
}

// PlanLegacy decides whether a single-branch .armature tree is migrated.
func planLegacy(f legacyFacts) legacyPlan {
	if f.CollapsedMarker {
		return legacyPlan{Skip: true}
	}
	if f.StatErr != "" {
		return legacyPlan{Fail: "check for legacy layout: " + f.StatErr}
	}
	if f.OpsMissing || f.OpsNotDir {
		return legacyPlan{Skip: true}
	}
	if f.OpsReadErr != "" {
		return legacyPlan{Fail: "read legacy ops directory: " + f.OpsReadErr}
	}
	if f.OpsEntries == 0 {
		return legacyPlan{Skip: true}
	}
	return legacyPlan{Proceed: true}
}

// LegacyTrackPlan says whether a tracked legacy tree is unstaged and committed.
type legacyTrackPlan struct {
	TouchIndex bool
}

// PlanLegacyTrack decides the index steps for a legacy directory that will be renamed away.
func planLegacyTrack(tracked bool) legacyTrackPlan {
	return legacyTrackPlan{TouchIndex: tracked}
}

// GitMarker classifies a .git entry at a worktree root.
type gitMarker int

const (
	// GitMarkerAbsent means the path is missing, a directory, or unreadable.
	gitMarkerAbsent gitMarker = iota
	// GitMarkerWorktreeFile means .git is a file, the git worktree pointer.
	gitMarkerWorktreeFile
)

// InnerPresence classifies the nested .armature directory inside .arm.
type innerPresence int

const (
	// InnerMissing means the nested directory is absent.
	innerMissing innerPresence = iota
	// InnerPresent means the nested path exists.
	innerPresent
	// InnerStatError means the nested path could not be stated.
	innerStatError
)

// DirtyPath is one porcelain status row, as plain values.
type dirtyPath struct {
	Path      string
	Untracked bool
	Ignored   bool
}

// CollapseFacts is everything PlanCollapse needs from the .arm worktree.
type collapseFacts struct {
	ArmGit   gitMarker
	Inner    innerPresence
	InnerErr string
	DirtyErr string
	Dirty    []dirtyPath
}

// CollapsePlan is the skip-or-reconcile decision for a dual-branch collapse.
type collapsePlan struct {
	Skip         bool
	CommitDebris bool
	Debris       []string
}

// NeedsCollapseDirt reports whether dirty status can change the collapse decision.
func needsCollapseDirt(f collapseFacts) bool {
	return f.ArmGit == gitMarkerWorktreeFile && f.Inner == innerPresent
}

// PlanCollapse decides whether a dual-branch .arm worktree is collapsed, refused, or skipped.
func planCollapse(f collapseFacts) (collapsePlan, error) {
	if f.ArmGit != gitMarkerWorktreeFile {
		return collapsePlan{Skip: true}, nil
	}
	if f.Inner == innerMissing {
		return collapsePlan{Skip: true}, nil
	}
	if f.Inner == innerStatError {
		return collapsePlan{}, fmt.Errorf("check for inner .armature/ directory: %s", f.InnerErr)
	}
	if f.DirtyErr != "" {
		return collapsePlan{}, fmt.Errorf("check _armature worktree for uncommitted changes: %s", f.DirtyErr)
	}
	return planCollapseDirt(f.Dirty)
}

func planCollapseDirt(entries []dirtyPath) (collapsePlan, error) {
	var debris []string
	for _, entry := range entries {
		if isSourcesDebris(entry.Path) {
			debris = append(debris, entry.Path)
			continue
		}
		if entry.Untracked || entry.Ignored {
			continue
		}
		return collapsePlan{}, errors.New(
			"_armature worktree has uncommitted changes; please commit or stash them before running bootstrap",
		)
	}
	return collapsePlan{CommitDebris: len(debris) > 0, Debris: debris}, nil
}

// IsSourcesDebris reports a pre-LNGHZN-B1 sources sidecar that collapse may commit.
func isSourcesDebris(path string) bool {
	parts := strings.Split(filepath.ToSlash(path), "/")
	if len(parts) != 3 {
		return false
	}
	if parts[0] != stateDirName {
		return false
	}
	if parts[1] != "sources" {
		return false
	}
	name := parts[2]
	if name == "manifest.json" {
		return true
	}
	if strings.HasSuffix(name, ".cache") {
		return true
	}
	return false
}

// FlattenStart is the pre-copy half of a collapse flatten.
type flattenStart struct {
	Active     bool
	CopyConfig bool
}

// PlanFlattenStart decides whether the moved worktree still has a nested .armature to flatten.
func planFlattenStart(innerExists, legacyConfig bool) flattenStart {
	if !innerExists {
		return flattenStart{}
	}
	return flattenStart{Active: true, CopyConfig: legacyConfig}
}

// ShouldStage reports whether a non-empty path list is passed to git add.
func shouldStage(paths []string) bool {
	return len(paths) > 0
}

// ShouldRollbackConfigFailure reports whether a failed ops-worktree config write undoes the collapse.
func shouldRollbackConfigFailure(committed bool) bool {
	return !committed
}

// CollapseConfigCommittedError is the failure used once the flatten commit has landed.
func collapseConfigCommittedError(cause error, worktree, backup string) error {
	return fmt.Errorf(
		"collapse migration committed successfully but set git config failed: %w; "+
			"run 'git config armature.ops-worktree-path %s' to complete migration (backup at %s)",
		cause, worktree, backup,
	)
}

// CollapseRoots are the ops paths a collapse flatten may stage or restore.
func collapseRoots() []string {
	return []string{"ops", "templates", "hooks", "review", "sources", "config.json"}
}

// ExcludeStep is one .git/info/exclude edit.
type excludeStep struct {
	Add        string
	Remove     string
	Stderr     bool
	WarnFormat string
}

// LayoutFacts is the post-migration shape used to choose the ops worktree.
type layoutFacts struct {
	RepoPath         string
	CustomPath       string
	CustomRel        string
	CustomRelErr     bool
	DualMigrated     bool
	AlreadyCollapsed bool
	PreExistingArm   bool
}

// LayoutPlan is the worktree path, the issues directory, and the exclude edits that follow.
type layoutPlan struct {
	WorktreePath string
	IssuesDir    string
	Collapsed    bool
	Excludes     []excludeStep
}

// PlanLayout chooses the ops worktree and the exclude edits that follow worktree add.
func planLayout(f layoutFacts) layoutPlan {
	var plan layoutPlan
	if f.CustomPath != "" {
		plan.WorktreePath = f.CustomPath
		plan.Collapsed = true
	} else {
		switch {
		case f.DualMigrated || f.AlreadyCollapsed:
			plan.WorktreePath = filepath.Join(f.RepoPath, stateDirName)
			plan.Collapsed = true
		case f.PreExistingArm:
			plan.WorktreePath = filepath.Join(f.RepoPath, armWorktreeDir)
		default:
			plan.WorktreePath = filepath.Join(f.RepoPath, stateDirName)
			plan.Collapsed = true
		}
	}
	if !f.DualMigrated {
		if ex, ok := layoutExclude(f, plan.Collapsed); ok {
			plan.Excludes = append(plan.Excludes, ex)
		}
	}
	plan.Excludes = append(plan.Excludes, excludeStep{
		Add:        ".worktrees/",
		WarnFormat: "Warning: failed to exclude .worktrees/ from git tracking: %v\n",
	})
	if plan.Collapsed {
		plan.IssuesDir = plan.WorktreePath
	} else {
		plan.IssuesDir = filepath.Join(plan.WorktreePath, stateDirName)
	}
	return plan
}

func layoutExclude(f layoutFacts, collapsed bool) (excludeStep, bool) {
	if !collapsed {
		return excludeStep{
			Add:        ".arm/",
			WarnFormat: "Warning: failed to exclude .arm/ from git tracking: %v\n",
		}, true
	}
	if f.CustomPath != "" {
		if f.CustomRelErr || strings.HasPrefix(f.CustomRel, "..") {
			return excludeStep{}, false
		}
		name := filepath.Base(f.CustomPath) + "/"
		return excludeStep{
			Add:        name,
			WarnFormat: fmt.Sprintf("Warning: failed to exclude %s from git tracking: %%v\n", name),
		}, true
	}
	return excludeStep{
		Add:        stateDirName + "/",
		WarnFormat: fmt.Sprintf("Warning: failed to exclude %s/ from git tracking: %%v\n", stateDirName),
	}, true
}

// DualExclude is the exclude swap performed immediately after a dual-branch collapse.
func dualExclude() excludeStep {
	return excludeStep{
		Add:        stateDirName + "/",
		Remove:     ".arm/",
		Stderr:     true,
		WarnFormat: "Warning: failed to update .git/info/exclude after migration: %v\n",
	}
}

// LegacyMigratedLine is the stdout line for a single-branch backup.
func legacyMigratedLine(backup string) string {
	return fmt.Sprintf("Migrated legacy single-branch .armature layout to timestamped backup at %s\n", backup)
}

// DualMigratedLine is the stdout line for a dual-branch collapse.
func dualMigratedLine(backup string) string {
	return fmt.Sprintf(
		"Migrated dual-branch .arm/.armature layout to collapsed .armature at timestamped backup %s\n",
		backup,
	)
}

// CollapseBackupGuidance is the stdout line that tells the operator the snapshot is disposable.
func collapseBackupGuidance(backup string) string {
	return fmt.Sprintf(
		"safety snapshot of the pre-migration ops worktree left at %s; "+
			"its contents are committed on the _armature branch — safe to delete once you've verified the collapsed layout\n",
		backup,
	)
}

// LegacyLoad is the result of reading a legacy config.json.
type legacyLoad int

const (
	// LegacyLoadUnused means the legacy file was not consulted.
	legacyLoadUnused legacyLoad = iota
	// LegacyLoadOK means the legacy file parsed.
	legacyLoadOK
	// LegacyLoadMissing means the legacy file is absent.
	legacyLoadMissing
	// LegacyLoadInvalid means the legacy file exists but did not parse.
	legacyLoadInvalid
)

// ConfigSource selects the bytes written to config.json.
type configSource int

const (
	// ConfigDefault is DetectProjectType plus DefaultConfig.
	configDefault configSource = iota
	// ConfigFromLegacy is the parsed legacy config.
	configFromLegacy
)

// ScaffoldFacts is the post-worktree observation used to order scaffolding.
type scaffoldFacts struct {
	Collapsed      bool
	LegacyMigrated bool
	HasBackup      bool
	DualMigrated   bool
	OpsReadOK      bool
	OpsEntries     int
	ConfigMissing  bool
	legacyLoad     legacyLoad
}

// StepKind names one scaffolding effect.
type stepKind string

const (
	// StepPrepareDirs creates the ops directory skeleton.
	stepPrepareDirs stepKind = "prepare-dirs"
	// StepLegacyConfigWarn reports an unreadable legacy config.
	stepLegacyConfigWarn stepKind = "warn-legacy-config"
	// StepCopyLegacy copies the timestamped backup into the ops worktree.
	stepCopyLegacy stepKind = "copy-legacy"
	// StepConfigWrite writes config.json from the migration decision.
	stepConfigWrite stepKind = "write-config"
	// StepCommitMigrated commits the migrated ops tree.
	stepCommitMigrated stepKind = "commit-migrated"
	// StepGitignore writes the monotonic ops gitignore.
	stepGitignore stepKind = "write-gitignore"
	// StepSchema writes the monotonic ops SCHEMA file.
	stepSchema stepKind = "write-schema"
	// StepNoteBackups prints leftover migration backups.
	stepNoteBackups stepKind = "note-backups"
	// StepHookTemplates writes the managed hook templates.
	stepHookTemplates stepKind = "write-hook-templates"
	// StepInstallHooks installs managed git hooks.
	stepInstallHooks stepKind = "install-hooks"
	// StepCommitObsoleteHooks commits removal of obsolete hook templates.
	stepCommitObsoleteHooks stepKind = "commit-obsolete-hooks"
	// StepInitConfig writes a fresh config.json when migration did not.
	stepInitConfig stepKind = "write-init-config"
	// StepCommitInitConfig commits that fresh config.
	stepCommitInitConfig stepKind = "commit-init-config"
	// StepEnsureWorker initializes a worker id when one is missing.
	stepEnsureWorker stepKind = "ensure-worker"
	// StepChainCollapse retries dual-branch collapse after a legacy migration.
	stepChainCollapse stepKind = "chain-collapse"
	// StepCommitScaffolding commits gitignore and SCHEMA refreshes.
	stepCommitScaffolding stepKind = "commit-scaffolding"
	// StepPrintStatus prints the initialized or already-initialized line.
	stepPrintStatus stepKind = "print-status"
)

// Step is one scaffolding effect. Unused fields stay zero.
type step struct {
	Kind         stepKind
	configSource configSource
	Stage        []string
	Scope        string
	CommitMsg    string
}

// ScaffoldPlan is the ordered scaffolding effects and the fresh-init bit they were planned from.
type scaffoldPlan struct {
	Fresh bool
	Steps []step
}

// PlanScaffold orders repo scaffolding from post-worktree facts.
func planScaffold(f scaffoldFacts) scaffoldPlan {
	fresh := freshInit(f.OpsReadOK, f.OpsEntries)
	writeDuringMigration := f.LegacyMigrated && f.HasBackup && f.ConfigMissing
	steps := []step{{Kind: stepPrepareDirs}}
	if writeDuringMigration && f.legacyLoad == legacyLoadInvalid {
		steps = append(steps, step{Kind: stepLegacyConfigWarn})
	}
	if f.LegacyMigrated && f.HasBackup {
		steps = append(steps, step{Kind: stepCopyLegacy})
	}
	if writeDuringMigration {
		steps = append(steps, step{Kind: stepConfigWrite, configSource: migrationConfigSource(f.legacyLoad)})
	}
	if f.LegacyMigrated && f.HasBackup {
		steps = append(steps, migratedCommit(f.Collapsed, writeDuringMigration))
	}
	steps = append(steps,
		step{Kind: stepGitignore},
		step{Kind: stepSchema},
		step{Kind: stepNoteBackups},
		step{Kind: stepHookTemplates},
		step{Kind: stepInstallHooks},
		step{Kind: stepCommitObsoleteHooks},
	)
	if f.ConfigMissing && !writeDuringMigration {
		rel, scope := initConfigPaths(f.Collapsed)
		steps = append(steps,
			step{Kind: stepInitConfig, configSource: configDefault},
			step{Kind: stepCommitInitConfig, Stage: []string{rel}, Scope: scope, CommitMsg: commitInitConfig},
		)
	}
	steps = append(steps, step{Kind: stepEnsureWorker})
	if shouldChainCollapse(f.DualMigrated, f.Collapsed) {
		steps = append(steps, step{Kind: stepChainCollapse})
	}
	steps = append(steps, step{Kind: stepCommitScaffolding}, step{Kind: stepPrintStatus})
	return scaffoldPlan{Fresh: fresh, Steps: steps}
}

func migrationConfigSource(load legacyLoad) configSource {
	if load == legacyLoadOK {
		return configFromLegacy
	}
	return configDefault
}

func migratedCommit(collapsed, includeConfig bool) step {
	prefix := ""
	scope := "."
	if !collapsed {
		prefix = stateDirName + "/"
		scope = stateDirName
	}
	stage := []string{prefix + "ops", prefix + "templates", prefix + "hooks", prefix + "review"}
	if includeConfig {
		stage = append(stage, prefix+"config.json")
	}
	return step{Kind: stepCommitMigrated, Stage: stage, Scope: scope, CommitMsg: commitMigratedLegacy}
}

// InitConfigPaths is the config path and commit scope for a fresh config commit.
func initConfigPaths(collapsed bool) (string, string) {
	if !collapsed {
		return stateDirName + "/config.json", stateDirName
	}
	return "config.json", "."
}

// FreshInit reports whether the ops directory was empty or unreadable before scaffolding.
func freshInit(opsReadOK bool, entries int) bool {
	if opsReadOK && entries > 0 {
		return false
	}
	return true
}

// ShouldChainCollapse reports whether a non-collapsed tree should be collapsed after legacy migration.
func shouldChainCollapse(dualMigrated, collapsed bool) bool {
	return !dualMigrated && !collapsed
}

// ShouldInitWorker reports whether bootstrap writes a new worker id.
func shouldInitWorker(workerOK bool) bool {
	return !workerOK
}

// StatusLine is the repo-setup status and the human line. The line has one %s for the issues directory.
func statusLine(fresh, collapsed bool) (status, format string) {
	if fresh && collapsed {
		return "initialized", "Initialized Armature in collapsed layout at %s\n"
	}
	if fresh && !collapsed {
		return "initialized", "Initialized Armature in dual-branch mode at %s\n"
	}
	if !fresh && collapsed {
		return "already_initialized", "Armature already initialized in collapsed layout at %s\n"
	}
	return "already_initialized", "Armature already initialized in dual-branch mode at %s\n"
}

// ScaffoldRelDirs are the directories created under the issues directory.
func scaffoldRelDirs() []string {
	return []string{"ops", "state", "state/issues", "templates", "hooks", "review"}
}

// LegacySkipNote is the stdout line when legacy copy leaves existing files in place.
func legacySkipNote(count int) (string, bool) {
	if count > 0 {
		return fmt.Sprintf("%d legacy file(s) already present in new worktree, not overwritten\n", count), true
	}
	return "", false
}

// StrandedBackupNote is the stdout line listing leftover migration backups.
func strandedBackupNote(names []string) (string, bool) {
	if len(names) == 0 {
		return "", false
	}
	return fmt.Sprintf("Note: stranded migration backups remain: %s\n", strings.Join(names, ", ")), true
}

// HumanArtifactLine is the human line for a skipped or unsupported harness artifact.
func humanArtifactLine(r bootstrap.HarnessArtifactResult) (string, bool) {
	if r.Status != bootstrap.StatusUnsupported && r.Status != bootstrap.StatusSkipped {
		return "", false
	}
	msg := string(r.Status)
	if r.Note != "" {
		msg = r.Note
	}
	return fmt.Sprintf("  %s (%s): %s\n", r.Artifact, r.Platform, msg), true
}

// HarnessRequest maps CLI flags onto a PlanRequest. Names are parsed; an empty list stays empty
// so BuildPlan applies its default platforms.
func harnessRequest(names []string, global, withHooks bool) (bootstrap.PlanRequest, error) {
	var platforms []bootstrap.Platform
	for _, name := range names {
		parsed, err := bootstrap.ParsePlatform(name)
		if err != nil {
			return bootstrap.PlanRequest{}, fmt.Errorf("build harness setup plan: %w", err)
		}
		platforms = append(platforms, parsed)
	}
	target := bootstrap.TargetLocal
	if global {
		target = bootstrap.TargetGlobal
	}
	return bootstrap.PlanRequest{Platforms: platforms, Target: target, WithHooks: withHooks}, nil
}

// RejectUnsupportedRequest refuses an explicit platform list whose requested artifacts are all unsupported.
func rejectUnsupportedRequest(requested []string, plan bootstrap.Plan, withHooks bool) error {
	if len(requested) == 0 {
		return nil
	}
	for _, row := range plan.Rows {
		if rowHasRequestedArtifact(row.Skills, row.PluginMetadata, row.HarnessHookConfig, withHooks) {
			continue
		}
		return fmt.Errorf("platform %s has no supported requested artifacts", row.Platform)
	}
	return nil
}

func rowHasRequestedArtifact(skills, plugin, hooks bootstrap.ActionKind, withHooks bool) bool {
	if skills != bootstrap.ActionUnsupported {
		return true
	}
	if plugin != bootstrap.ActionUnsupported {
		return true
	}
	if withHooks && hooks != bootstrap.ActionUnsupported {
		return true
	}
	return false
}
