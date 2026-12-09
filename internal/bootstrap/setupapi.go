package bootstrap

import "errors"

// PrepareHarness validates bootstrap CLI flags and returns the harness plan.
func PrepareHarness(names []string, global, withHooks bool) (Plan, error) {
	req, err := harnessRequest(names, global, withHooks)
	if err != nil {
		return Plan{}, err
	}
	plan, err := buildPlan(req)
	if err != nil {
		return Plan{}, err
	}
	if err := rejectUnsupportedRequest(names, plan, withHooks); err != nil {
		return Plan{}, err
	}
	return plan, nil
}

// Guard refuses an ops-branch checkout, or a dirty code worktree when checkDirty is set.
func Guard(branch string, known bool, repo string, checkDirty, dirty bool) error {
	if !checkDirty {
		if decision := planBranchGuard(branchFacts{Branch: branch, Known: known, RepoPath: repo}); decision.Refuse {
			return errors.New(decision.Message)
		}
		return nil
	}
	if decision := planDirtyGuard(dirty); decision.Refuse {
		return errors.New(decision.Message)
	}
	return nil
}

// Context returns a custom collapsed worktree path, or a refusal.
func Context(resolved bool, path, base string, unmigrated bool) (string, error) {
	decision := planContext(contextFacts{
		Resolved: resolved, WorktreePath: path, WorktreeBase: base, Unmigrated: unmigrated,
	})
	if decision.Refuse != "" {
		return "", errors.New(decision.Refuse)
	}
	return decision.CustomPath, nil
}

// Legacy reports whether a single-branch tree is migrated, whether its index is touched,
// and the stdout format (one %s for the backup path).
func Legacy(collapsed, missing, notDir bool, entries int, statErr, readErr string, tracked bool) (bool, bool, string, error) {
	plan := planLegacy(legacyFacts{
		CollapsedMarker: collapsed, OpsMissing: missing, OpsNotDir: notDir,
		OpsEntries: entries, StatErr: statErr, OpsReadErr: readErr,
	})
	if plan.Fail != "" {
		return false, false, "", errors.New(plan.Fail)
	}
	if !plan.Proceed {
		return false, false, "", nil
	}
	return true, planLegacyTrack(tracked).TouchIndex, "Migrated legacy single-branch .armature layout to timestamped backup at %s\n", nil
}

// Collapse decides a dual-branch collapse. When probe is set, only need is meaningful:
// the caller should read dirty status before calling again with probe false.
// inner is 0 missing, 1 present, 2 unreadable.
func Collapse(
	armFile bool,
	inner int,
	innerErr, dirtyErr string,
	paths []string,
	untracked, ignored []bool,
	probe bool,
) (bool, bool, []string, string, string, string, string, string, string, error) {
	facts := collapseFacts{ArmGit: gitMarkerOf(armFile), Inner: innerCode(inner), InnerErr: innerErr, DirtyErr: dirtyErr}
	if probe {
		return needsCollapseDirt(facts), false, nil, "", "", "", "", "", "", nil
	}
	for i, path := range paths {
		facts.Dirty = append(facts.Dirty, dirtyPath{Path: path, Untracked: untracked[i], Ignored: ignored[i]})
	}
	plan, err := planCollapse(facts)
	if err != nil {
		return false, false, nil, "", "", "", "", "", "", err
	}
	if plan.Skip {
		return false, true, nil, "", "", "", "", "", "", nil
	}
	add, remove, warn := dualExclude().Add, dualExclude().Remove, dualExclude().WarnFormat
	return false, false, plan.Debris, commitSourcesDebris,
		"Migrated dual-branch .arm/.armature layout to collapsed .armature at timestamped backup %s\n",
		"safety snapshot of the pre-migration ops worktree left at %s; " +
			"its contents are committed on the _armature branch — safe to delete once you've verified the collapsed layout\n",
		add, remove, warn, nil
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

// Flatten reports whether a moved worktree still has a nested ops directory, the flatten commit
// message, and the paths a collapse may stage or restore.
func Flatten(innerExists, legacyConfig bool) (bool, bool, string, []string) {
	start := planFlattenStart(innerExists, legacyConfig)
	return start.Active, start.CopyConfig, commitCollapsedLayout, collapseRoots()
}

// HumanLine is the human line for a skipped or unsupported harness artifact.
func HumanLine(result HarnessArtifactResult) (string, bool) {
	return humanArtifactLine(result)
}

// ConfigError is the failure used once the flatten commit has landed.
func ConfigError(cause error, worktree, backup string) error {
	return collapseConfigCommittedError(cause, worktree, backup)
}

// Drive is an ordered list of setup effects.
type Drive struct {
	fresh bool
	steps []step
}

// Len is the number of effects.
func (d Drive) Len() int { return len(d.steps) }

// At returns one effect. source is "legacy" or "default" for config writes.
func (d Drive) At(i int) (kind, scope, msg, source string, stage []string) {
	item := d.steps[i]
	return string(item.Kind), item.Scope, item.CommitMsg, sourceName(item.configSource), append([]string(nil), item.Stage...)
}

// Status is the repo-setup status and human line for the collapsed flag after any chained migration.
func (d Drive) Status(collapsed bool) (string, string) {
	return statusLine(d.fresh, collapsed)
}

func sourceName(src configSource) string {
	if src == configFromLegacy {
		return "legacy"
	}
	return "default"
}

// Layout chooses the ops worktree. Exclude edits are drive steps: kind "exclude",
// scope is the pattern to add, msg is the pattern to remove, and source is the warning format.
func Layout(repo, custom, rel string, relErr, dual, already, preexisting bool) (string, string, bool, Drive) {
	plan := planLayout(layoutFacts{
		RepoPath: repo, CustomPath: custom, CustomRel: rel, CustomRelErr: relErr,
		DualMigrated: dual, AlreadyCollapsed: already, PreExistingArm: preexisting,
	})
	steps := make([]step, 0, len(plan.Excludes))
	for _, ex := range plan.Excludes {
		steps = append(steps, step{Kind: "exclude", Scope: ex.Add, CommitMsg: ex.Remove, Stage: []string{ex.WarnFormat}})
	}
	return plan.WorktreePath, plan.IssuesDir, plan.Collapsed, Drive{steps: steps}
}

// Scaffold orders repo scaffolding. load is 0 unused, 1 parsed, 2 missing, 3 invalid.
func Scaffold(collapsed, migrated, backup, dual, opsOK bool, entries int, configMissing bool, load int) Drive {
	plan := planScaffold(scaffoldFacts{
		Collapsed: collapsed, LegacyMigrated: migrated, HasBackup: backup, DualMigrated: dual,
		OpsReadOK: opsOK, OpsEntries: entries, ConfigMissing: configMissing, legacyLoad: loadCode(load),
	})
	steps := append([]step(nil), plan.Steps...)
	for i := range steps {
		switch steps[i].Kind {
		case stepPrepareDirs:
			steps[i].Stage = scaffoldRelDirs()
		case stepCopyLegacy:
			steps[i].CommitMsg = "%d legacy file(s) already present in new worktree, not overwritten\n"
		case stepNoteBackups:
			steps[i].CommitMsg = "Note: stranded migration backups remain: %s\n"
		}
	}
	return Drive{fresh: plan.Fresh, steps: steps}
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
