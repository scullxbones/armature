// Package reposetup plans arm bootstrap repo setup and migration.
// The decisions are pure. cmd gathers facts and executes the plan.
package reposetup

import (
	"errors"
	"fmt"

	"github.com/scullxbones/armature/internal/bootstrap"
)

// OpsBranch is the git branch that holds Armature ops.
func OpsBranch() string { return opsBranchName }

// AdmitRepo refuses an ops-branch checkout or a dirty code worktree.
func AdmitRepo(branch string, known bool, repo string, dirty bool) error {
	if decision := planBranchGuard(branchFacts{Branch: branch, Known: known, RepoPath: repo}); decision.Refuse {
		return errors.New(decision.Message)
	}
	if decision := planDirtyGuard(dirty); decision.Refuse {
		return errors.New(decision.Message)
	}
	return nil
}

// AdmitContext returns a custom collapsed worktree path, or a refusal.
func AdmitContext(resolved bool, path, base string, unmigrated bool) (string, error) {
	decision := planContext(contextFacts{
		Resolved: resolved, WorktreePath: path, WorktreeBase: base, Unmigrated: unmigrated,
	})
	if decision.Refuse != "" {
		return "", errors.New(decision.Refuse)
	}
	return decision.CustomPath, nil
}

// Legacy reports whether a single-branch tree should be migrated.
func Legacy(collapsed, missing, notDir bool, entries int, statErr, readErr string) (bool, error) {
	plan := planLegacy(legacyFacts{
		CollapsedMarker: collapsed,
		OpsMissing:      missing,
		OpsNotDir:       notDir,
		OpsEntries:      entries,
		StatErr:         statErr,
		OpsReadErr:      readErr,
	})
	if plan.Fail != "" {
		return false, errors.New(plan.Fail)
	}
	return plan.Proceed, nil
}

// TouchIndex reports whether a tracked legacy directory is unstaged and committed.
func TouchIndex(tracked bool) bool {
	return planLegacyTrack(tracked).TouchIndex
}

// NeedDirt reports whether dirty status can change a collapse decision.
// inner is 0 missing, 1 present, 2 unreadable.
func NeedDirt(armFile bool, inner int) bool {
	return needsCollapseDirt(collapseFacts{ArmGit: gitMarkerOf(armFile), Inner: innerCode(inner)})
}

// Collapse decides whether a dual-branch worktree is skipped, refused, or reconciled.
// inner uses the same codes as NeedDirt.
func Collapse(armFile bool, inner int, innerErr, dirtyErr string, paths []string, untracked, ignored []bool) (bool, []string, error) {
	facts := collapseFacts{
		ArmGit:   gitMarkerOf(armFile),
		Inner:    innerCode(inner),
		InnerErr: innerErr,
		DirtyErr: dirtyErr,
	}
	for i, path := range paths {
		entry := dirtyPath{Path: path}
		if i < len(untracked) {
			entry.Untracked = untracked[i]
		}
		if i < len(ignored) {
			entry.Ignored = ignored[i]
		}
		facts.Dirty = append(facts.Dirty, entry)
	}
	plan, err := planCollapse(facts)
	if err != nil {
		return false, nil, err
	}
	return plan.Skip, plan.Debris, nil
}

func gitMarkerOf(armFile bool) gitMarker {
	if armFile {
		return gitMarkerWorktreeFile
	}
	return gitMarkerAbsent
}

func innerCode(inner int) innerPresence {
	switch inner {
	case 1:
		return innerPresent
	case 2:
		return innerStatError
	default:
		return innerMissing
	}
}

// Flatten reports whether a moved worktree still has a nested ops directory to flatten.
func Flatten(innerExists, legacyConfig bool) (bool, bool) {
	start := planFlattenStart(innerExists, legacyConfig)
	return start.Active, start.CopyConfig
}

// Stage reports whether git add should receive the paths.
func Stage(paths []string) bool { return shouldStage(paths) }

// Rollback reports whether a failed ops-worktree config write undoes an uncommitted collapse.
func Rollback(committed bool) bool { return shouldRollbackConfigFailure(committed) }

// ConfigError is the failure used once the flatten commit has landed.
func ConfigError(cause error, worktree, backup string) error {
	return collapseConfigCommittedError(cause, worktree, backup)
}

// Roots are the ops paths a collapse flatten may stage or restore.
func Roots() []string { return collapseRoots() }

// Layout chooses the ops worktree and the exclude edits that follow worktree add.
func Layout(repo, custom, rel string, relErr, dual, already, preexisting bool) (string, string, bool, []string, []string, []string) {
	plan := planLayout(layoutFacts{
		RepoPath: repo, CustomPath: custom, CustomRel: rel, CustomRelErr: relErr,
		DualMigrated: dual, AlreadyCollapsed: already, PreExistingArm: preexisting,
	})
	add := make([]string, 0, len(plan.Excludes))
	remove := make([]string, 0, len(plan.Excludes))
	warn := make([]string, 0, len(plan.Excludes))
	for _, ex := range plan.Excludes {
		add = append(add, ex.Add)
		remove = append(remove, ex.Remove)
		warn = append(warn, ex.WarnFormat)
	}
	return plan.WorktreePath, plan.IssuesDir, plan.Collapsed, add, remove, warn
}

// DualSwap is the exclude edit performed immediately after a dual-branch collapse.
func DualSwap() (string, string, string) {
	ex := dualExclude()
	return ex.Add, ex.Remove, ex.WarnFormat
}

// Notice is a stdout line. kind is "legacy", "dual", or "guidance".
func Notice(kind, backup string) string {
	switch kind {
	case "legacy":
		return legacyMigratedLine(backup)
	case "dual":
		return dualMigratedLine(backup)
	default:
		return collapseBackupGuidance(backup)
	}
}

// Script is the ordered scaffolding plan.
type Script struct {
	fresh bool
	steps []step
}

// Fresh reports whether the ops directory was empty before scaffolding.
func (s Script) Fresh() bool { return s.fresh }

// Len is the number of scaffolding steps.
func (s Script) Len() int { return len(s.steps) }

// At returns one step. source is "legacy" or "default".
func (s Script) At(i int) (kind, scope, msg, source string, stage []string) {
	item := s.steps[i]
	return string(item.Kind), item.Scope, item.CommitMsg, sourceName(item.configSource), append([]string(nil), item.Stage...)
}

func sourceName(src configSource) string {
	if src == configFromLegacy {
		return "legacy"
	}
	return "default"
}

// Scaffold orders repo scaffolding. load is 0 unused, 1 parsed, 2 missing, 3 invalid.
func Scaffold(collapsed, migrated, backup, dual, opsOK bool, entries int, configMissing bool, load int) Script {
	plan := planScaffold(scaffoldFacts{
		Collapsed:      collapsed,
		LegacyMigrated: migrated,
		HasBackup:      backup,
		DualMigrated:   dual,
		OpsReadOK:      opsOK,
		OpsEntries:     entries,
		ConfigMissing:  configMissing,
		legacyLoad:     loadCode(load),
	})
	return Script{fresh: plan.Fresh, steps: plan.Steps}
}

func loadCode(load int) legacyLoad {
	switch load {
	case 1:
		return legacyLoadOK
	case 2:
		return legacyLoadMissing
	case 3:
		return legacyLoadInvalid
	default:
		return legacyLoadUnused
	}
}

// SkipNote is the stdout line when legacy copy leaves existing files in place.
func SkipNote(count int) (string, bool) { return legacySkipNote(count) }

// BackupNote is the stdout line listing leftover migration backups.
func BackupNote(names []string) (string, bool) { return strandedBackupNote(names) }

// Status is the repo-setup status and the human line. The line has one %s for the issues directory.
func Status(fresh, collapsed bool) (string, string) { return statusLine(fresh, collapsed) }

// Dirs are the directories created under the issues directory.
func Dirs() []string { return scaffoldRelDirs() }

// InitWorker reports whether bootstrap writes a new worker id.
func InitWorker(workerOK bool) bool { return shouldInitWorker(workerOK) }

// Harness validates CLI flags and returns the harness setup plan.
func Harness(names []string, global, withHooks bool) (bootstrap.Plan, error) {
	req, err := harnessRequest(names, global, withHooks)
	if err != nil {
		return bootstrap.Plan{}, err
	}
	plan, err := bootstrap.BuildPlan(req)
	if err != nil {
		return bootstrap.Plan{}, fmt.Errorf("build harness setup plan: %w", err)
	}
	if err := rejectUnsupportedRequest(names, plan, withHooks); err != nil {
		return bootstrap.Plan{}, err
	}
	return plan, nil
}

// HumanLine is the human line for a skipped or unsupported harness artifact.
func HumanLine(result bootstrap.HarnessArtifactResult) (string, bool) {
	return humanArtifactLine(result)
}

// DebrisCommit is the commit that reconciles pre-LNGHZN-B1 sources files.
func DebrisCommit() string { return commitSourcesDebris }

// FlattenCommit is the commit that flattens a dual-branch ops worktree.
func FlattenCommit() string { return commitCollapsedLayout }
