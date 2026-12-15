package bootstrap

import (
	"errors"
	"fmt"
)

// PrepareHarness validates bootstrap flags and returns the harness deploy.
// Call the function after repo setup. global selects the destination root
// the returned function receives; the plan itself is fixed here so an unknown
// platform fails before any repo writes.
func PrepareHarness(names []string, global, withHooks bool) (
	func(
		repoPath string,
		global bool,
		home string,
		homeErr error,
		deploySkills func(dest string) error,
		deployFlat func(dest string) error,
		deployRepo func(repoPath, dest string) error,
		pluginName func() (string, error),
		deployPlugin func(dest string) error,
		openHook func(platform string) (owns func(destBase string) (bool, error), write func(destBase string) error, err error),
		printf func(format string, args ...any),
	) ([]HarnessArtifactResult, error),
	error,
) {
	planned, err := prepareHarness(names, global, withHooks)
	if err != nil {
		return nil, err
	}
	return func(
		repoPath string,
		global bool,
		home string,
		homeErr error,
		deploySkills func(dest string) error,
		deployFlat func(dest string) error,
		deployRepo func(repoPath, dest string) error,
		pluginName func() (string, error),
		deployPlugin func(dest string) error,
		openHook func(platform string) (owns func(destBase string) (bool, error), write func(destBase string) error, err error),
		printf func(format string, args ...any),
	) ([]HarnessArtifactResult, error) {
		return runHarness(
			planned, repoPath, global, home, homeErr,
			deploySkills, deployFlat, deployRepo, pluginName, deployPlugin, openHook, printf,
		)
	}, nil
}

func prepareHarness(names []string, global, withHooks bool) (harnessPlan, error) {
	req, err := harnessRequest(names, global, withHooks)
	if err != nil {
		return harnessPlan{}, err
	}
	planned, err := buildPlan(req)
	if err != nil {
		return harnessPlan{}, err
	}
	if err := rejectUnsupportedRequest(names, planned, withHooks); err != nil {
		return harnessPlan{}, err
	}
	return planned, nil
}

// Guard refuses an ops-branch checkout, then a dirty code worktree, then a
// custom pre-collapse worktree. inspect runs only after the branch is
// accepted. context runs only after the tree is clean. The returned string
// is a custom collapsed worktree path, or empty.
func Guard(
	branch string,
	known bool,
	repo string,
	inspect func() (dirty bool, err error),
	context func() (resolved bool, path, base string, unmigrated bool),
) (string, error) {
	if decision := planBranchGuard(branchFacts{Branch: branch, Known: known, RepoPath: repo}); decision.Refuse {
		return "", errors.New(decision.Message)
	}
	dirty, err := inspect()
	if err != nil {
		return "", err
	}
	if decision := planDirtyGuard(dirty); decision.Refuse {
		return "", errors.New(decision.Message)
	}
	resolved, path, base, unmigrated := context()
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
	planned := planLegacy(legacyFacts{
		CollapsedMarker: collapsed, OpsMissing: missing, OpsNotDir: notDir,
		OpsEntries: entries, StatErr: statErr, OpsReadErr: readErr,
	})
	if planned.Fail != "" {
		return false, false, "", errors.New(planned.Fail)
	}
	if !planned.Proceed {
		return false, false, "", nil
	}
	return true, planLegacyTrack(tracked).TouchIndex, "Migrated legacy single-branch .armature layout to timestamped backup at %s\n", nil
}

// Collapse decides a dual-branch collapse. inner is 0 missing, 1 present, 2 unreadable.
// readDirty runs only when dirty status can change the decision. On success, skip means
// there is nothing to collapse. Otherwise debris, the debris commit message, the two
// stdout formats (each one %s for the backup path), and the exclude add, remove, and
// warning format are set.
func Collapse(
	armFile bool,
	inner int,
	innerErr string,
	readDirty func() (paths []string, untracked, ignored []bool, err error),
) (skip bool, debris []string, commit, dualFmt, guideFmt, add, remove, warn string, err error) {
	facts := collapseFacts{ArmGit: gitMarkerOf(armFile), Inner: innerCode(inner), InnerErr: innerErr}
	if needsCollapseDirt(facts) {
		paths, untracked, ignored, dirtyErr := readDirty()
		if dirtyErr != nil {
			facts.DirtyErr = dirtyErr.Error()
		} else {
			for i, path := range paths {
				facts.Dirty = append(facts.Dirty, dirtyPath{Path: path, Untracked: untracked[i], Ignored: ignored[i]})
			}
		}
	}
	planned, err := planCollapse(facts)
	if err != nil {
		return false, nil, "", "", "", "", "", "", err
	}
	if planned.Skip {
		return true, nil, "", "", "", "", "", "", nil
	}
	add, remove, warn = dualExclude().Add, dualExclude().Remove, dualExclude().WarnFormat
	return false, planned.Debris, commitSourcesDebris,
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
	if result.status != statusUnsupported && result.status != statusSkipped {
		return "", false
	}
	msg := string(result.status)
	if result.note != "" {
		msg = result.note
	}
	return fmt.Sprintf("  %s (%s): %s\n", result.artifact, result.platform, msg), true
}

// ConfigError is the failure used once the flatten commit has landed.
func ConfigError(cause error, worktree, backup string) error {
	return fmt.Errorf(
		"collapse migration committed successfully but set git config failed: %w; "+
			"run 'git config armature.ops-worktree-path %s' to complete migration (backup at %s)",
		cause, worktree, backup,
	)
}

func sourceName(src configSource) string {
	if src == configFromLegacy {
		return "legacy"
	}
	return "default"
}

func stepView(item step) (kind, scope, msg, source string, stage []string) {
	return string(item.Kind), item.Scope, item.CommitMsg, sourceName(item.configSource), append([]string(nil), item.Stage...)
}

// Layout chooses the ops worktree. Call exclude after the worktree add.
// exclude invokes apply once per .git/info/exclude edit: add, remove, and the warning format.
func Layout(
	repo, custom, rel string,
	relErr, dual, already, preexisting bool,
) (worktree, issues string, collapsed bool, exclude func(apply func(add, remove, warn string))) {
	planned := planLayout(layoutFacts{
		RepoPath: repo, CustomPath: custom, CustomRel: rel, CustomRelErr: relErr,
		DualMigrated: dual, AlreadyCollapsed: already, PreExistingArm: preexisting,
	})
	exclude = func(apply func(add, remove, warn string)) {
		for _, ex := range planned.Excludes {
			apply(ex.Add, ex.Remove, ex.WarnFormat)
		}
	}
	return planned.WorktreePath, planned.IssuesDir, planned.Collapsed, exclude
}

// Scaffold runs repo scaffolding in order. load is 0 unused, 1 parsed, 2 missing, 3 invalid.
// collapsedNow is read when the status line is printed, after any chained collapse.
func Scaffold(
	collapsed, migrated, backup, dual, opsOK bool,
	entries int,
	configMissing bool,
	load int,
	collapsedNow func() bool,
	prepare func(stage []string) error,
	warn func(),
	note func(msg string),
	printStatus func(status, format string),
	copyLegacy func(msg string) error,
	writeConfig func(source string) error,
	commit func(kind, scope, msg string, stage []string) error,
	gitignore func() error,
	schema func() error,
	hookTemplates func() error,
	installHooks func() error,
	obsoleteHooks func() error,
	worker func() error,
	chain func() error,
	scaffolding func() error,
) error {
	planned := planScaffold(scaffoldFacts{
		Collapsed: collapsed, LegacyMigrated: migrated, HasBackup: backup, DualMigrated: dual,
		OpsReadOK: opsOK, OpsEntries: entries, ConfigMissing: configMissing, legacyLoad: loadCode(load),
	})
	steps := append([]step(nil), planned.Steps...)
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
	for _, item := range steps {
		kind, scope, msg, source, stage := stepView(item)
		print := func() {}
		if item.Kind == stepPrintStatus {
			status, format := statusLine(planned.Fresh, collapsedNow())
			print = func() { printStatus(status, format) }
		}
		if err := execStep(
			kind, scope, msg, source, stage,
			prepare, warn, note, print, copyLegacy, writeConfig, commit,
			gitignore, schema, hookTemplates, installHooks, obsoleteHooks, worker, chain, scaffolding,
		); err != nil {
			return err
		}
	}
	return nil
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
