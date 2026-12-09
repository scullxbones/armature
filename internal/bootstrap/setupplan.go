package bootstrap

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

// StateDirName is the collapsed ops directory. It matches config.StateDirName.
const StateDirName = ".armature"

// ArmWorktreeDir is the pre-collapse ops worktree directory.
const ArmWorktreeDir = ".arm"

// OpsBranchName is the git branch that holds Armature ops.
const OpsBranchName = "_armature"

const (
	// CommitSourcesDebris is the commit that reconciles pre-LNGHZN-B1 sources files.
	CommitSourcesDebris = "sources: reconcile pre-LNGHZN-B1 uncommitted sources state"
	// CommitCollapsedLayout is the commit that flattens a dual-branch ops worktree.
	CommitCollapsedLayout = "chore: collapse .arm/.armature dual-branch layout to single .armature worktree"
	// CommitMigratedLegacy is the commit that records a single-branch ops migration.
	CommitMigratedLegacy = "chore: commit migrated legacy ops and config from single-branch layout"
	// CommitInitConfig is the commit that records a fresh ops config.
	CommitInitConfig = "chore: init armature config"
)

// Guard is a pure refusal. Refuse is false when bootstrap may continue.
type Guard struct {
	Refuse  bool
	Message string
}

// BranchFacts is the branch observation used by PlanBranchGuard.
type BranchFacts struct {
	Branch   string
	Known    bool
	RepoPath string
}

// PlanBranchGuard refuses a checkout that is already on the ops branch.
func PlanBranchGuard(f BranchFacts) Guard {
	if f.Known && f.Branch == OpsBranchName {
		return Guard{
			Refuse: true,
			Message: fmt.Sprintf(
				"refusing to bootstrap a checkout of the _armature ops branch (path %s): run bootstrap from the main repository instead",
				f.RepoPath,
			),
		}
	}
	return Guard{}
}

// PlanDirtyGuard refuses a code worktree with uncommitted tracked changes.
func PlanDirtyGuard(dirty bool) Guard {
	if dirty {
		return Guard{
			Refuse:  true,
			Message: "working tree is dirty (contains uncommitted changes): please commit or stash your changes before running bootstrap",
		}
	}
	return Guard{}
}

// ContextFacts is the resolved ops-worktree observation used by PlanContext.
type ContextFacts struct {
	Resolved     bool
	WorktreePath string
	WorktreeBase string
	Unmigrated   bool
}

// ContextDecision is the custom-worktree outcome of PlanContext.
type ContextDecision struct {
	Refuse     string
	CustomPath string
}

// PlanContext decides whether an existing ops worktree is refused, reused, or ignored.
func PlanContext(f ContextFacts) ContextDecision {
	if !f.Resolved {
		return ContextDecision{}
	}
	if f.Unmigrated {
		if f.WorktreeBase != ArmWorktreeDir {
			return ContextDecision{Refuse: customUnmigratedRefusal(f.WorktreePath)}
		}
		return ContextDecision{}
	}
	if f.WorktreeBase != ArmWorktreeDir && f.WorktreeBase != StateDirName {
		return ContextDecision{CustomPath: f.WorktreePath}
	}
	return ContextDecision{}
}

func customUnmigratedRefusal(worktreePath string) string {
	return fmt.Sprintf(
		"repo uses a pre-collapse custom ops worktree at %s; automatic migration supports only .arm. "+
			"Move it to .arm or migrate it manually before running `arm bootstrap`",
		worktreePath,
	)
}

// LegacyFacts is the on-disk shape of a pre-worktree .armature directory.
type LegacyFacts struct {
	CollapsedMarker bool
	OpsMissing      bool
	OpsNotDir       bool
	OpsEntries      int
	StatErr         string
	OpsReadErr      string
}

// LegacyPlan is the skip, fail, or proceed decision for a legacy single-branch tree.
type LegacyPlan struct {
	Skip    bool
	Proceed bool
	Fail    string
}

// PlanLegacy decides whether a single-branch .armature tree is migrated.
func PlanLegacy(f LegacyFacts) LegacyPlan {
	if f.CollapsedMarker {
		return LegacyPlan{Skip: true}
	}
	if f.StatErr != "" {
		return LegacyPlan{Fail: "check for legacy layout: " + f.StatErr}
	}
	if f.OpsMissing || f.OpsNotDir {
		return LegacyPlan{Skip: true}
	}
	if f.OpsReadErr != "" {
		return LegacyPlan{Fail: "read legacy ops directory: " + f.OpsReadErr}
	}
	if f.OpsEntries == 0 {
		return LegacyPlan{Skip: true}
	}
	return LegacyPlan{Proceed: true}
}

// LegacyTrackPlan says whether a tracked legacy tree is unstaged and committed.
type LegacyTrackPlan struct {
	TouchIndex bool
}

// PlanLegacyTrack decides the index steps for a legacy directory that will be renamed away.
func PlanLegacyTrack(tracked bool) LegacyTrackPlan {
	return LegacyTrackPlan{TouchIndex: tracked}
}

// GitMarker classifies a .git entry at a worktree root.
type GitMarker int

const (
	// GitMarkerAbsent means the path is missing, a directory, or unreadable.
	GitMarkerAbsent GitMarker = iota
	// GitMarkerWorktreeFile means .git is a file, the git worktree pointer.
	GitMarkerWorktreeFile
)

// InnerPresence classifies the nested .armature directory inside .arm.
type InnerPresence int

const (
	// InnerMissing means the nested directory is absent.
	InnerMissing InnerPresence = iota
	// InnerPresent means the nested path exists.
	InnerPresent
	// InnerStatError means the nested path could not be stated.
	InnerStatError
)

// DirtyPath is one porcelain status row, as plain values.
type DirtyPath struct {
	Path      string
	Untracked bool
	Ignored   bool
}

// CollapseFacts is everything PlanCollapse needs from the .arm worktree.
type CollapseFacts struct {
	ArmGit   GitMarker
	Inner    InnerPresence
	InnerErr string
	DirtyErr string
	Dirty    []DirtyPath
}

// CollapsePlan is the skip-or-reconcile decision for a dual-branch collapse.
type CollapsePlan struct {
	Skip         bool
	CommitDebris bool
	Debris       []string
}

// NeedsCollapseDirt reports whether dirty status can change the collapse decision.
func NeedsCollapseDirt(f CollapseFacts) bool {
	return f.ArmGit == GitMarkerWorktreeFile && f.Inner == InnerPresent
}

// PlanCollapse decides whether a dual-branch .arm worktree is collapsed, refused, or skipped.
func PlanCollapse(f CollapseFacts) (CollapsePlan, error) {
	if f.ArmGit != GitMarkerWorktreeFile {
		return CollapsePlan{Skip: true}, nil
	}
	if f.Inner == InnerMissing {
		return CollapsePlan{Skip: true}, nil
	}
	if f.Inner == InnerStatError {
		return CollapsePlan{}, fmt.Errorf("check for inner .armature/ directory: %s", f.InnerErr)
	}
	if f.DirtyErr != "" {
		return CollapsePlan{}, fmt.Errorf("check _armature worktree for uncommitted changes: %s", f.DirtyErr)
	}
	return planCollapseDirt(f.Dirty)
}

func planCollapseDirt(entries []DirtyPath) (CollapsePlan, error) {
	var debris []string
	for _, entry := range entries {
		if IsSourcesDebris(entry.Path) {
			debris = append(debris, entry.Path)
			continue
		}
		if entry.Untracked || entry.Ignored {
			continue
		}
		return CollapsePlan{}, errors.New(
			"_armature worktree has uncommitted changes; please commit or stash them before running bootstrap",
		)
	}
	return CollapsePlan{CommitDebris: len(debris) > 0, Debris: debris}, nil
}

// IsSourcesDebris reports a pre-LNGHZN-B1 sources sidecar that collapse may commit.
func IsSourcesDebris(path string) bool {
	parts := strings.Split(filepath.ToSlash(path), "/")
	if len(parts) != 3 {
		return false
	}
	if parts[0] != StateDirName {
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
type FlattenStart struct {
	Active     bool
	CopyConfig bool
}

// PlanFlattenStart decides whether the moved worktree still has a nested .armature to flatten.
func PlanFlattenStart(innerExists, legacyConfig bool) FlattenStart {
	if !innerExists {
		return FlattenStart{}
	}
	return FlattenStart{Active: true, CopyConfig: legacyConfig}
}

// ShouldStage reports whether a non-empty path list is passed to git add.
func ShouldStage(paths []string) bool {
	return len(paths) > 0
}

// ShouldRollbackConfigFailure reports whether a failed ops-worktree config write undoes the collapse.
func ShouldRollbackConfigFailure(committed bool) bool {
	return !committed
}

// CollapseConfigCommittedError is the failure used once the flatten commit has landed.
func CollapseConfigCommittedError(cause error, worktree, backup string) error {
	return fmt.Errorf(
		"collapse migration committed successfully but set git config failed: %w; "+
			"run 'git config armature.ops-worktree-path %s' to complete migration (backup at %s)",
		cause, worktree, backup,
	)
}

// CollapseRoots are the ops paths a collapse flatten may stage or restore.
func CollapseRoots() []string {
	return []string{"ops", "templates", "hooks", "review", "sources", "config.json"}
}

// ExcludeStep is one .git/info/exclude edit.
type ExcludeStep struct {
	Add        string
	Remove     string
	Stderr     bool
	WarnFormat string
}

// LayoutFacts is the post-migration shape used to choose the ops worktree.
type LayoutFacts struct {
	RepoPath         string
	CustomPath       string
	CustomRel        string
	CustomRelErr     bool
	DualMigrated     bool
	AlreadyCollapsed bool
	PreExistingArm   bool
}

// LayoutPlan is the worktree path, the issues directory, and the exclude edits that follow.
type LayoutPlan struct {
	WorktreePath string
	IssuesDir    string
	Collapsed    bool
	Excludes     []ExcludeStep
}

// PlanLayout chooses the ops worktree and the exclude edits that follow worktree add.
func PlanLayout(f LayoutFacts) LayoutPlan {
	var plan LayoutPlan
	switch {
	case f.CustomPath != "":
		plan.WorktreePath = f.CustomPath
		plan.Collapsed = true
	case f.DualMigrated || f.AlreadyCollapsed:
		plan.WorktreePath = filepath.Join(f.RepoPath, StateDirName)
		plan.Collapsed = true
	case f.PreExistingArm:
		plan.WorktreePath = filepath.Join(f.RepoPath, ArmWorktreeDir)
	default:
		plan.WorktreePath = filepath.Join(f.RepoPath, StateDirName)
		plan.Collapsed = true
	}
	if !f.DualMigrated {
		if ex, ok := layoutExclude(f, plan.Collapsed); ok {
			plan.Excludes = append(plan.Excludes, ex)
		}
	}
	plan.Excludes = append(plan.Excludes, ExcludeStep{
		Add:        ".worktrees/",
		WarnFormat: "Warning: failed to exclude .worktrees/ from git tracking: %v\n",
	})
	if plan.Collapsed {
		plan.IssuesDir = plan.WorktreePath
	} else {
		plan.IssuesDir = filepath.Join(plan.WorktreePath, StateDirName)
	}
	return plan
}

func layoutExclude(f LayoutFacts, collapsed bool) (ExcludeStep, bool) {
	if !collapsed {
		return ExcludeStep{
			Add:        ".arm/",
			WarnFormat: "Warning: failed to exclude .arm/ from git tracking: %v\n",
		}, true
	}
	if f.CustomPath != "" {
		if f.CustomRelErr || strings.HasPrefix(f.CustomRel, "..") {
			return ExcludeStep{}, false
		}
		name := filepath.Base(f.CustomPath) + "/"
		return ExcludeStep{
			Add:        name,
			WarnFormat: fmt.Sprintf("Warning: failed to exclude %s from git tracking: %%v\n", name),
		}, true
	}
	return ExcludeStep{
		Add:        StateDirName + "/",
		WarnFormat: fmt.Sprintf("Warning: failed to exclude %s/ from git tracking: %%v\n", StateDirName),
	}, true
}

// DualExclude is the exclude swap performed immediately after a dual-branch collapse.
func DualExclude() ExcludeStep {
	return ExcludeStep{
		Add:        StateDirName + "/",
		Remove:     ".arm/",
		Stderr:     true,
		WarnFormat: "Warning: failed to update .git/info/exclude after migration: %v\n",
	}
}

// LegacyMigratedLine is the stdout line for a single-branch backup.
func LegacyMigratedLine(backup string) string {
	return fmt.Sprintf("Migrated legacy single-branch .armature layout to timestamped backup at %s\n", backup)
}

// DualMigratedLine is the stdout line for a dual-branch collapse.
func DualMigratedLine(backup string) string {
	return fmt.Sprintf(
		"Migrated dual-branch .arm/.armature layout to collapsed .armature at timestamped backup %s\n",
		backup,
	)
}

// CollapseBackupGuidance is the stdout line that tells the operator the snapshot is disposable.
func CollapseBackupGuidance(backup string) string {
	return fmt.Sprintf(
		"safety snapshot of the pre-migration ops worktree left at %s; "+
			"its contents are committed on the _armature branch — safe to delete once you've verified the collapsed layout\n",
		backup,
	)
}

// LegacyLoad is the result of reading a legacy config.json.
type LegacyLoad int

const (
	// LegacyLoadUnused means the legacy file was not consulted.
	LegacyLoadUnused LegacyLoad = iota
	// LegacyLoadOK means the legacy file parsed.
	LegacyLoadOK
	// LegacyLoadMissing means the legacy file is absent.
	LegacyLoadMissing
	// LegacyLoadInvalid means the legacy file exists but did not parse.
	LegacyLoadInvalid
)

// ConfigSource selects the bytes written to config.json.
type ConfigSource int

const (
	// ConfigDefault is DetectProjectType plus DefaultConfig.
	ConfigDefault ConfigSource = iota
	// ConfigFromLegacy is the parsed legacy config.
	ConfigFromLegacy
)

// ScaffoldFacts is the post-worktree observation used to order scaffolding.
type ScaffoldFacts struct {
	Collapsed      bool
	LegacyMigrated bool
	HasBackup      bool
	DualMigrated   bool
	OpsReadOK      bool
	OpsEntries     int
	ConfigMissing  bool
	LegacyLoad     LegacyLoad
}

// StepKind names one scaffolding effect.
type StepKind string

const (
	// StepPrepareDirs creates the ops directory skeleton.
	StepPrepareDirs StepKind = "prepare-dirs"
	// StepLegacyConfigWarn reports an unreadable legacy config.
	StepLegacyConfigWarn StepKind = "warn-legacy-config"
	// StepCopyLegacy copies the timestamped backup into the ops worktree.
	StepCopyLegacy StepKind = "copy-legacy"
	// StepConfigWrite writes config.json from the migration decision.
	StepConfigWrite StepKind = "write-config"
	// StepCommitMigrated commits the migrated ops tree.
	StepCommitMigrated StepKind = "commit-migrated"
	// StepGitignore writes the monotonic ops gitignore.
	StepGitignore StepKind = "write-gitignore"
	// StepSchema writes the monotonic ops SCHEMA file.
	StepSchema StepKind = "write-schema"
	// StepNoteBackups prints leftover migration backups.
	StepNoteBackups StepKind = "note-backups"
	// StepHookTemplates writes the managed hook templates.
	StepHookTemplates StepKind = "write-hook-templates"
	// StepInstallHooks installs managed git hooks.
	StepInstallHooks StepKind = "install-hooks"
	// StepCommitObsoleteHooks commits removal of obsolete hook templates.
	StepCommitObsoleteHooks StepKind = "commit-obsolete-hooks"
	// StepInitConfig writes a fresh config.json when migration did not.
	StepInitConfig StepKind = "write-init-config"
	// StepCommitInitConfig commits that fresh config.
	StepCommitInitConfig StepKind = "commit-init-config"
	// StepEnsureWorker initializes a worker id when one is missing.
	StepEnsureWorker StepKind = "ensure-worker"
	// StepChainCollapse retries dual-branch collapse after a legacy migration.
	StepChainCollapse StepKind = "chain-collapse"
	// StepCommitScaffolding commits gitignore and SCHEMA refreshes.
	StepCommitScaffolding StepKind = "commit-scaffolding"
	// StepPrintStatus prints the initialized or already-initialized line.
	StepPrintStatus StepKind = "print-status"
)

// Step is one scaffolding effect. Unused fields stay zero.
type Step struct {
	Kind         StepKind
	ConfigSource ConfigSource
	Stage        []string
	Scope        string
	CommitMsg    string
}

// ScaffoldPlan is the ordered scaffolding effects and the fresh-init bit they were planned from.
type ScaffoldPlan struct {
	Fresh bool
	Steps []Step
}

// PlanScaffold orders repo scaffolding from post-worktree facts.
func PlanScaffold(f ScaffoldFacts) ScaffoldPlan {
	fresh := FreshInit(f.OpsReadOK, f.OpsEntries)
	writeDuringMigration := f.LegacyMigrated && f.HasBackup && f.ConfigMissing
	steps := []Step{{Kind: StepPrepareDirs}}
	if writeDuringMigration && f.LegacyLoad == LegacyLoadInvalid {
		steps = append(steps, Step{Kind: StepLegacyConfigWarn})
	}
	if f.LegacyMigrated && f.HasBackup {
		steps = append(steps, Step{Kind: StepCopyLegacy})
	}
	if writeDuringMigration {
		steps = append(steps, Step{Kind: StepConfigWrite, ConfigSource: migrationConfigSource(f.LegacyLoad)})
	}
	if f.LegacyMigrated && f.HasBackup {
		steps = append(steps, migratedCommit(f.Collapsed, writeDuringMigration))
	}
	steps = append(steps,
		Step{Kind: StepGitignore},
		Step{Kind: StepSchema},
		Step{Kind: StepNoteBackups},
		Step{Kind: StepHookTemplates},
		Step{Kind: StepInstallHooks},
		Step{Kind: StepCommitObsoleteHooks},
	)
	if f.ConfigMissing && !writeDuringMigration {
		rel, scope := InitConfigPaths(f.Collapsed)
		steps = append(steps,
			Step{Kind: StepInitConfig, ConfigSource: ConfigDefault},
			Step{Kind: StepCommitInitConfig, Stage: []string{rel}, Scope: scope, CommitMsg: CommitInitConfig},
		)
	}
	steps = append(steps, Step{Kind: StepEnsureWorker})
	if ShouldChainCollapse(f.DualMigrated, f.Collapsed) {
		steps = append(steps, Step{Kind: StepChainCollapse})
	}
	steps = append(steps, Step{Kind: StepCommitScaffolding}, Step{Kind: StepPrintStatus})
	return ScaffoldPlan{Fresh: fresh, Steps: steps}
}

func migrationConfigSource(load LegacyLoad) ConfigSource {
	if load == LegacyLoadOK {
		return ConfigFromLegacy
	}
	return ConfigDefault
}

func migratedCommit(collapsed, includeConfig bool) Step {
	prefix := ""
	scope := "."
	if !collapsed {
		prefix = StateDirName + "/"
		scope = StateDirName
	}
	stage := []string{prefix + "ops", prefix + "templates", prefix + "hooks", prefix + "review"}
	if includeConfig {
		stage = append(stage, prefix+"config.json")
	}
	return Step{Kind: StepCommitMigrated, Stage: stage, Scope: scope, CommitMsg: CommitMigratedLegacy}
}

// InitConfigPaths is the config path and commit scope for a fresh config commit.
func InitConfigPaths(collapsed bool) (string, string) {
	if !collapsed {
		return StateDirName + "/config.json", StateDirName
	}
	return "config.json", "."
}

// FreshInit reports whether the ops directory was empty or unreadable before scaffolding.
func FreshInit(opsReadOK bool, entries int) bool {
	if opsReadOK && entries > 0 {
		return false
	}
	return true
}

// ShouldChainCollapse reports whether a non-collapsed tree should be collapsed after legacy migration.
func ShouldChainCollapse(dualMigrated, collapsed bool) bool {
	return !dualMigrated && !collapsed
}

// ShouldInitWorker reports whether bootstrap writes a new worker id.
func ShouldInitWorker(workerOK bool) bool {
	return !workerOK
}

// StatusLine is the repo-setup status and the human line. The line has one %s for the issues directory.
func StatusLine(fresh, collapsed bool) (status, format string) {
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
func ScaffoldRelDirs() []string {
	return []string{"ops", "state", "state/issues", "templates", "hooks", "review"}
}

// LegacySkipNote is the stdout line when legacy copy leaves existing files in place.
func LegacySkipNote(count int) (string, bool) {
	if count > 0 {
		return fmt.Sprintf("%d legacy file(s) already present in new worktree, not overwritten\n", count), true
	}
	return "", false
}

// StrandedBackupNote is the stdout line listing leftover migration backups.
func StrandedBackupNote(names []string) (string, bool) {
	if len(names) == 0 {
		return "", false
	}
	return fmt.Sprintf("Note: stranded migration backups remain: %s\n", strings.Join(names, ", ")), true
}

// HumanArtifactLine is the human line for a skipped or unsupported harness artifact.
func HumanArtifactLine(r HarnessArtifactResult) (string, bool) {
	if r.Status != StatusUnsupported && r.Status != StatusSkipped {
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
func HarnessRequest(names []string, global, withHooks bool) (PlanRequest, error) {
	var platforms []Platform
	for _, name := range names {
		parsed, err := ParsePlatform(name)
		if err != nil {
			return PlanRequest{}, fmt.Errorf("build harness setup plan: %w", err)
		}
		platforms = append(platforms, parsed)
	}
	target := TargetLocal
	if global {
		target = TargetGlobal
	}
	return PlanRequest{Platforms: platforms, Target: target, WithHooks: withHooks}, nil
}

// RejectUnsupportedRequest refuses an explicit platform list whose requested artifacts are all unsupported.
func RejectUnsupportedRequest(requested []string, plan Plan, withHooks bool) error {
	if len(requested) == 0 {
		return nil
	}
	for _, row := range plan.Rows {
		if platformHasRequestedArtifact(row, withHooks) {
			continue
		}
		return fmt.Errorf("platform %s has no supported requested artifacts", row.Platform)
	}
	return nil
}

func platformHasRequestedArtifact(row platformRow, withHooks bool) bool {
	if row.Skills != ActionUnsupported {
		return true
	}
	if row.PluginMetadata != ActionUnsupported {
		return true
	}
	if withHooks && row.HarnessHookConfig != ActionUnsupported {
		return true
	}
	return false
}
