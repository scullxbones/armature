package bootstrap_test

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/scullxbones/armature/internal/bootstrap"
	"github.com/scullxbones/armature/internal/config"
	"github.com/stretchr/testify/require"
)

func TestStateDirNameMatchesConfig_REQ_SB_T9(t *testing.T) {
	t.Parallel()
	require.Equal(t, config.StateDirName, bootstrap.StateDirName)
}

func TestPlanBranchGuard_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	refuse := bootstrap.PlanBranchGuard(bootstrap.BranchFacts{
		Branch: bootstrap.OpsBranchName, Known: true, RepoPath: "/repo",
	})
	require.True(t, refuse.Refuse)
	require.Equal(t,
		"refusing to bootstrap a checkout of the _armature ops branch (path /repo): run bootstrap from the main repository instead",
		refuse.Message,
	)

	for _, facts := range []bootstrap.BranchFacts{
		{Branch: bootstrap.OpsBranchName, Known: false, RepoPath: "/repo"},
		{Branch: "main", Known: true, RepoPath: "/repo"},
		{Branch: "", Known: false, RepoPath: "/repo"},
	} {
		got := bootstrap.PlanBranchGuard(facts)
		require.False(t, got.Refuse, "%+v", facts)
	}
}

func TestPlanDirtyGuard_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	refuse := bootstrap.PlanDirtyGuard(true)
	require.True(t, refuse.Refuse)
	require.Equal(t,
		"working tree is dirty (contains uncommitted changes): please commit or stash your changes before running bootstrap",
		refuse.Message,
	)
	require.False(t, bootstrap.PlanDirtyGuard(false).Refuse)
}

func TestPlanContext_REQ_LNGHZN_S1(t *testing.T) {
	t.Parallel()
	unresolved := bootstrap.PlanContext(bootstrap.ContextFacts{WorktreeBase: "custom", Unmigrated: true, WorktreePath: "/x"})
	require.Empty(t, unresolved.Refuse)
	require.Empty(t, unresolved.CustomPath)

	refused := bootstrap.PlanContext(bootstrap.ContextFacts{
		Resolved: true, Unmigrated: true, WorktreeBase: "custom-ops", WorktreePath: "/repo/custom-ops",
	})
	require.Contains(t, refused.Refuse, "pre-collapse custom ops worktree at /repo/custom-ops")
	require.Contains(t, refused.Refuse, "automatic migration supports only .arm")
	require.Empty(t, refused.CustomPath)

	standardUnmigrated := bootstrap.PlanContext(bootstrap.ContextFacts{
		Resolved: true, Unmigrated: true, WorktreeBase: bootstrap.ArmWorktreeDir, WorktreePath: "/repo/.arm",
	})
	require.Empty(t, standardUnmigrated.Refuse)
	require.Empty(t, standardUnmigrated.CustomPath)

	custom := bootstrap.PlanContext(bootstrap.ContextFacts{
		Resolved: true, WorktreeBase: "custom-ops", WorktreePath: "/repo/custom-ops",
	})
	require.Empty(t, custom.Refuse)
	require.Equal(t, "/repo/custom-ops", custom.CustomPath)

	for _, base := range []string{bootstrap.ArmWorktreeDir, bootstrap.StateDirName} {
		got := bootstrap.PlanContext(bootstrap.ContextFacts{Resolved: true, WorktreeBase: base, WorktreePath: "/repo/" + base})
		require.Empty(t, got.CustomPath, base)
		require.Empty(t, got.Refuse, base)
	}
}

func TestPlanLegacy_REQ_SB_T9(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		in   bootstrap.LegacyFacts
		skip bool
		fail string
	}{
		{name: "collapsed marker", in: bootstrap.LegacyFacts{CollapsedMarker: true, OpsEntries: 4}, skip: true},
		{name: "stat error", in: bootstrap.LegacyFacts{StatErr: "boom"}, fail: "check for legacy layout: boom"},
		{name: "ops missing with stale count", in: bootstrap.LegacyFacts{OpsMissing: true, OpsEntries: 3}, skip: true},
		{name: "ops not dir", in: bootstrap.LegacyFacts{OpsNotDir: true, OpsEntries: 3}, skip: true},
		{name: "read error", in: bootstrap.LegacyFacts{OpsReadErr: "nope", OpsEntries: 2}, fail: "read legacy ops directory: nope"},
		{name: "empty", in: bootstrap.LegacyFacts{}, skip: true},
		{name: "entries", in: bootstrap.LegacyFacts{OpsEntries: 1}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := bootstrap.PlanLegacy(tc.in)
			require.Equal(t, tc.skip, got.Skip)
			require.Equal(t, tc.fail, got.Fail)
			require.Equal(t, tc.fail == "" && !tc.skip, got.Proceed)
		})
	}
}

func TestPlanLegacyTrack_REQ_SB_T9(t *testing.T) {
	t.Parallel()
	require.True(t, bootstrap.PlanLegacyTrack(true).TouchIndex)
	require.False(t, bootstrap.PlanLegacyTrack(false).TouchIndex)
}

func TestPlanCollapse_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	skip := func(f bootstrap.CollapseFacts) {
		t.Helper()
		plan, err := bootstrap.PlanCollapse(f)
		require.NoError(t, err)
		require.True(t, plan.Skip)
		require.False(t, plan.CommitDebris)
	}
	skip(bootstrap.CollapseFacts{})
	skip(bootstrap.CollapseFacts{ArmGit: bootstrap.GitMarkerWorktreeFile, Inner: bootstrap.InnerMissing})
	skip(bootstrap.CollapseFacts{ArmGit: bootstrap.GitMarkerAbsent, Inner: bootstrap.InnerPresent})
	skip(bootstrap.CollapseFacts{ArmGit: bootstrap.GitMarkerAbsent, Inner: bootstrap.InnerStatError, InnerErr: "denied"})

	_, err := bootstrap.PlanCollapse(bootstrap.CollapseFacts{
		ArmGit: bootstrap.GitMarkerWorktreeFile, Inner: bootstrap.InnerStatError, InnerErr: "denied",
	})
	require.EqualError(t, err, "check for inner .armature/ directory: denied")

	_, err = bootstrap.PlanCollapse(bootstrap.CollapseFacts{
		ArmGit: bootstrap.GitMarkerWorktreeFile, Inner: bootstrap.InnerPresent, DirtyErr: "git status: boom",
	})
	require.EqualError(t, err, "check _armature worktree for uncommitted changes: git status: boom")

	plan, err := bootstrap.PlanCollapse(bootstrap.CollapseFacts{
		ArmGit: bootstrap.GitMarkerWorktreeFile, Inner: bootstrap.InnerPresent,
	})
	require.NoError(t, err)
	require.False(t, plan.Skip)
	require.False(t, plan.CommitDebris)
	require.Empty(t, plan.Debris)

	plan, err = bootstrap.PlanCollapse(bootstrap.CollapseFacts{
		ArmGit: bootstrap.GitMarkerWorktreeFile,
		Inner:  bootstrap.InnerPresent,
		Dirty: []bootstrap.DirtyPath{
			{Path: "notes.txt", Untracked: true},
			{Path: "ignored.log", Ignored: true},
			{Path: ".armature/sources/src-a.cache"},
		},
	})
	require.NoError(t, err)
	require.False(t, plan.Skip)
	require.True(t, plan.CommitDebris)
	require.Equal(t, []string{".armature/sources/src-a.cache"}, plan.Debris)

	_, err = bootstrap.PlanCollapse(bootstrap.CollapseFacts{
		ArmGit: bootstrap.GitMarkerWorktreeFile,
		Inner:  bootstrap.InnerPresent,
		Dirty: []bootstrap.DirtyPath{
			{Path: ".armature/sources/manifest.json"},
			{Path: ".armature/ops/existing-issue.json"},
		},
	})
	require.EqualError(t, err, "_armature worktree has uncommitted changes; please commit or stash them before running bootstrap")
}

func TestNeedsCollapseDirt_REQ_LNGHZN_S1_T2(t *testing.T) {
	t.Parallel()
	require.True(t, bootstrap.NeedsCollapseDirt(bootstrap.CollapseFacts{
		ArmGit: bootstrap.GitMarkerWorktreeFile, Inner: bootstrap.InnerPresent,
	}))
	require.False(t, bootstrap.NeedsCollapseDirt(bootstrap.CollapseFacts{ArmGit: bootstrap.GitMarkerWorktreeFile}))
	require.False(t, bootstrap.NeedsCollapseDirt(bootstrap.CollapseFacts{Inner: bootstrap.InnerPresent}))
	require.False(t, bootstrap.NeedsCollapseDirt(bootstrap.CollapseFacts{
		ArmGit: bootstrap.GitMarkerWorktreeFile, Inner: bootstrap.InnerStatError,
	}))
}

func TestIsSourcesDebris_REQ_LNGHZN_S1(t *testing.T) {
	t.Parallel()
	require.True(t, bootstrap.IsSourcesDebris(".armature/sources/manifest.json"))
	require.True(t, bootstrap.IsSourcesDebris(".armature/sources/src-a.cache"))
	require.False(t, bootstrap.IsSourcesDebris(".armature/sources/foo.txt"))
	require.False(t, bootstrap.IsSourcesDebris(".armature/ops/manifest.json"))
	require.False(t, bootstrap.IsSourcesDebris("other/sources/manifest.json"))
	require.False(t, bootstrap.IsSourcesDebris(".armature/manifest.json"))
	require.False(t, bootstrap.IsSourcesDebris(".armature/sources/nested/manifest.json"))
	require.False(t, bootstrap.IsSourcesDebris(` .armature\sources\manifest.json `))
}

func TestPlanFlattenAndStage_REQ_LNGHZN_S1(t *testing.T) {
	t.Parallel()
	require.Equal(t, bootstrap.FlattenStart{}, bootstrap.PlanFlattenStart(false, true))
	require.Equal(t, bootstrap.FlattenStart{Active: true, CopyConfig: true}, bootstrap.PlanFlattenStart(true, true))
	require.Equal(t, bootstrap.FlattenStart{Active: true}, bootstrap.PlanFlattenStart(true, false))
	require.False(t, bootstrap.ShouldStage(nil))
	require.False(t, bootstrap.ShouldStage([]string{}))
	require.True(t, bootstrap.ShouldStage([]string{"ops"}))
	require.True(t, bootstrap.ShouldRollbackConfigFailure(false))
	require.False(t, bootstrap.ShouldRollbackConfigFailure(true))
	require.Equal(t, []string{"ops", "templates", "hooks", "review", "sources", "config.json"}, bootstrap.CollapseRoots())
}

func TestCollapseConfigCommittedError_REQ_LNGHZN_S1(t *testing.T) {
	t.Parallel()
	err := bootstrap.CollapseConfigCommittedError(os.ErrNotExist, "/repo/.armature", "/repo/.arm.collapsed-1")
	require.EqualError(t, err,
		"collapse migration committed successfully but set git config failed: file does not exist; "+
			"run 'git config armature.ops-worktree-path /repo/.armature' to complete migration (backup at /repo/.arm.collapsed-1)",
	)
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestPlanLayout_REQ_LNGHZN_S1(t *testing.T) {
	t.Parallel()
	repo := "/repo"
	worktrees := bootstrap.ExcludeStep{Add: ".worktrees/", WarnFormat: "Warning: failed to exclude .worktrees/ from git tracking: %v\n"}

	t.Run("default collapsed", func(t *testing.T) {
		t.Parallel()
		plan := bootstrap.PlanLayout(bootstrap.LayoutFacts{RepoPath: repo})
		require.Equal(t, "/repo/.armature", plan.WorktreePath)
		require.Equal(t, "/repo/.armature", plan.IssuesDir)
		require.True(t, plan.Collapsed)
		require.Equal(t, []bootstrap.ExcludeStep{
			{Add: ".armature/", WarnFormat: "Warning: failed to exclude .armature/ from git tracking: %v\n"},
			worktrees,
		}, plan.Excludes)
	})

	t.Run("already collapsed", func(t *testing.T) {
		t.Parallel()
		plan := bootstrap.PlanLayout(bootstrap.LayoutFacts{RepoPath: repo, AlreadyCollapsed: true, PreExistingArm: true})
		require.True(t, plan.Collapsed)
		require.Equal(t, "/repo/.armature", plan.WorktreePath)
		require.Equal(t, ".armature/", plan.Excludes[0].Add)
	})

	t.Run("dual migrated", func(t *testing.T) {
		t.Parallel()
		plan := bootstrap.PlanLayout(bootstrap.LayoutFacts{RepoPath: repo, DualMigrated: true})
		require.True(t, plan.Collapsed)
		require.Equal(t, []bootstrap.ExcludeStep{worktrees}, plan.Excludes)
	})

	t.Run("preexisting arm", func(t *testing.T) {
		t.Parallel()
		plan := bootstrap.PlanLayout(bootstrap.LayoutFacts{RepoPath: repo, PreExistingArm: true})
		require.False(t, plan.Collapsed)
		require.Equal(t, "/repo/.arm", plan.WorktreePath)
		require.Equal(t, "/repo/.arm/.armature", plan.IssuesDir)
		require.Equal(t, ".arm/", plan.Excludes[0].Add)
		require.Equal(t, "Warning: failed to exclude .arm/ from git tracking: %v\n", plan.Excludes[0].WarnFormat)
	})

	t.Run("custom inside repo", func(t *testing.T) {
		t.Parallel()
		plan := bootstrap.PlanLayout(bootstrap.LayoutFacts{
			RepoPath: repo, CustomPath: "/repo/custom-ops", CustomRel: "custom-ops",
		})
		require.Equal(t, "/repo/custom-ops", plan.WorktreePath)
		require.Equal(t, "/repo/custom-ops", plan.IssuesDir)
		require.True(t, plan.Collapsed)
		require.Equal(t, "custom-ops/", plan.Excludes[0].Add)
		require.Equal(t, "Warning: failed to exclude custom-ops/ from git tracking: %v\n", plan.Excludes[0].WarnFormat)
	})

	t.Run("custom escapes", func(t *testing.T) {
		t.Parallel()
		plan := bootstrap.PlanLayout(bootstrap.LayoutFacts{
			RepoPath: repo, CustomPath: "/elsewhere/custom-ops", CustomRel: "../elsewhere/custom-ops",
		})
		require.Equal(t, []bootstrap.ExcludeStep{worktrees}, plan.Excludes)
	})

	t.Run("custom rel error", func(t *testing.T) {
		t.Parallel()
		plan := bootstrap.PlanLayout(bootstrap.LayoutFacts{
			RepoPath: repo, CustomPath: "/repo/custom-ops", CustomRelErr: true,
		})
		require.Equal(t, []bootstrap.ExcludeStep{worktrees}, plan.Excludes)
	})

	t.Run("custom wins over dual and skips layout exclude", func(t *testing.T) {
		t.Parallel()
		plan := bootstrap.PlanLayout(bootstrap.LayoutFacts{
			RepoPath: repo, CustomPath: "/repo/custom-ops", CustomRel: "custom-ops", DualMigrated: true,
		})
		require.Equal(t, "/repo/custom-ops", plan.WorktreePath)
		require.Equal(t, []bootstrap.ExcludeStep{worktrees}, plan.Excludes)
	})
}

func TestDualExcludeAndMessages_REQ_LNGHZN_S1(t *testing.T) {
	t.Parallel()
	ex := bootstrap.DualExclude()
	require.Equal(t, ".armature/", ex.Add)
	require.Equal(t, ".arm/", ex.Remove)
	require.True(t, ex.Stderr)
	require.Equal(t, "Warning: failed to update .git/info/exclude after migration: %v\n", ex.WarnFormat)
	require.Equal(t,
		"Migrated legacy single-branch .armature layout to timestamped backup at /bak\n",
		bootstrap.LegacyMigratedLine("/bak"),
	)
	require.Equal(t,
		"Migrated dual-branch .arm/.armature layout to collapsed .armature at timestamped backup /bak\n",
		bootstrap.DualMigratedLine("/bak"),
	)
	require.Contains(t, bootstrap.CollapseBackupGuidance("/bak"), "safety snapshot of the pre-migration ops worktree left at /bak")
}

func TestPlanScaffold_REQ_SB_T9(t *testing.T) {
	t.Parallel()
	t.Run("fresh collapsed", func(t *testing.T) {
		t.Parallel()
		plan := bootstrap.PlanScaffold(bootstrap.ScaffoldFacts{
			Collapsed: true, OpsReadOK: true, ConfigMissing: true,
		})
		require.True(t, plan.Fresh)
		require.Equal(t, []bootstrap.StepKind{
			bootstrap.StepPrepareDirs,
			bootstrap.StepGitignore,
			bootstrap.StepSchema,
			bootstrap.StepNoteBackups,
			bootstrap.StepHookTemplates,
			bootstrap.StepInstallHooks,
			bootstrap.StepCommitObsoleteHooks,
			bootstrap.StepInitConfig,
			bootstrap.StepCommitInitConfig,
			bootstrap.StepEnsureWorker,
			bootstrap.StepCommitScaffolding,
			bootstrap.StepPrintStatus,
		}, stepKinds(plan.Steps))
		commit := plan.Steps[8]
		require.Equal(t, []string{"config.json"}, commit.Stage)
		require.Equal(t, ".", commit.Scope)
		require.Equal(t, bootstrap.CommitInitConfig, commit.CommitMsg)
		require.Equal(t, bootstrap.ConfigDefault, plan.Steps[7].ConfigSource)
	})

	t.Run("already initialized", func(t *testing.T) {
		t.Parallel()
		plan := bootstrap.PlanScaffold(bootstrap.ScaffoldFacts{
			Collapsed: true, OpsReadOK: true, OpsEntries: 2,
		})
		require.False(t, plan.Fresh)
		require.NotContains(t, stepKinds(plan.Steps), bootstrap.StepInitConfig)
		require.NotContains(t, stepKinds(plan.Steps), bootstrap.StepChainCollapse)
	})

	t.Run("unreadable ops stays fresh", func(t *testing.T) {
		t.Parallel()
		plan := bootstrap.PlanScaffold(bootstrap.ScaffoldFacts{Collapsed: true, OpsEntries: 4, ConfigMissing: true})
		require.True(t, plan.Fresh)
	})

	t.Run("legacy invalid config", func(t *testing.T) {
		t.Parallel()
		plan := bootstrap.PlanScaffold(bootstrap.ScaffoldFacts{
			Collapsed: true, LegacyMigrated: true, HasBackup: true, OpsReadOK: true,
			ConfigMissing: true, LegacyLoad: bootstrap.LegacyLoadInvalid,
		})
		require.Equal(t, []bootstrap.StepKind{
			bootstrap.StepPrepareDirs,
			bootstrap.StepLegacyConfigWarn,
			bootstrap.StepCopyLegacy,
			bootstrap.StepConfigWrite,
			bootstrap.StepCommitMigrated,
			bootstrap.StepGitignore,
			bootstrap.StepSchema,
			bootstrap.StepNoteBackups,
			bootstrap.StepHookTemplates,
			bootstrap.StepInstallHooks,
			bootstrap.StepCommitObsoleteHooks,
			bootstrap.StepEnsureWorker,
			bootstrap.StepCommitScaffolding,
			bootstrap.StepPrintStatus,
		}, stepKinds(plan.Steps))
		require.Equal(t, bootstrap.ConfigDefault, plan.Steps[3].ConfigSource)
		require.Equal(t, []string{"ops", "templates", "hooks", "review", "config.json"}, plan.Steps[4].Stage)
		require.Equal(t, ".", plan.Steps[4].Scope)
		require.Equal(t, bootstrap.CommitMigratedLegacy, plan.Steps[4].CommitMsg)
	})

	t.Run("legacy parsed config", func(t *testing.T) {
		t.Parallel()
		plan := bootstrap.PlanScaffold(bootstrap.ScaffoldFacts{
			Collapsed: true, LegacyMigrated: true, HasBackup: true, ConfigMissing: true,
			LegacyLoad: bootstrap.LegacyLoadOK,
		})
		require.Equal(t, bootstrap.ConfigFromLegacy, stepByKind(t, plan.Steps, bootstrap.StepConfigWrite).ConfigSource)
		require.NotContains(t, stepKinds(plan.Steps), bootstrap.StepLegacyConfigWarn)
	})

	t.Run("legacy missing config", func(t *testing.T) {
		t.Parallel()
		plan := bootstrap.PlanScaffold(bootstrap.ScaffoldFacts{
			Collapsed: true, LegacyMigrated: true, HasBackup: true, ConfigMissing: true,
			LegacyLoad: bootstrap.LegacyLoadMissing,
		})
		require.Equal(t, bootstrap.ConfigDefault, stepByKind(t, plan.Steps, bootstrap.StepConfigWrite).ConfigSource)
		require.NotContains(t, stepKinds(plan.Steps), bootstrap.StepLegacyConfigWarn)
		require.NotContains(t, stepKinds(plan.Steps), bootstrap.StepInitConfig)
	})

	t.Run("legacy keeps existing config", func(t *testing.T) {
		t.Parallel()
		plan := bootstrap.PlanScaffold(bootstrap.ScaffoldFacts{
			Collapsed: true, LegacyMigrated: true, HasBackup: true, LegacyLoad: bootstrap.LegacyLoadInvalid,
		})
		require.NotContains(t, stepKinds(plan.Steps), bootstrap.StepLegacyConfigWarn)
		require.NotContains(t, stepKinds(plan.Steps), bootstrap.StepConfigWrite)
		commit := stepByKind(t, plan.Steps, bootstrap.StepCommitMigrated)
		require.Equal(t, []string{"ops", "templates", "hooks", "review"}, commit.Stage)
	})

	t.Run("legacy without backup does not copy", func(t *testing.T) {
		t.Parallel()
		plan := bootstrap.PlanScaffold(bootstrap.ScaffoldFacts{
			Collapsed: true, LegacyMigrated: true, ConfigMissing: true,
		})
		require.NotContains(t, stepKinds(plan.Steps), bootstrap.StepCopyLegacy)
		require.Contains(t, stepKinds(plan.Steps), bootstrap.StepInitConfig)
	})

	t.Run("dual branch prefix and chain", func(t *testing.T) {
		t.Parallel()
		plan := bootstrap.PlanScaffold(bootstrap.ScaffoldFacts{
			LegacyMigrated: true, HasBackup: true, ConfigMissing: true, LegacyLoad: bootstrap.LegacyLoadOK,
		})
		require.Contains(t, stepKinds(plan.Steps), bootstrap.StepChainCollapse)
		commit := stepByKind(t, plan.Steps, bootstrap.StepCommitMigrated)
		require.Equal(t, ".armature", commit.Scope)
		require.Equal(t, []string{".armature/ops", ".armature/templates", ".armature/hooks", ".armature/review", ".armature/config.json"}, commit.Stage)
		initCommit := stepByKind(t, plan.Steps, bootstrap.StepCommitInitConfig)
		require.Equal(t, bootstrap.Step{}, initCommit)
		rel, scope := bootstrap.InitConfigPaths(false)
		require.Equal(t, ".armature/config.json", rel)
		require.Equal(t, ".armature", scope)
		rel, scope = bootstrap.InitConfigPaths(true)
		require.Equal(t, "config.json", rel)
		require.Equal(t, ".", scope)
	})
}

func TestFreshChainWorkerStatus_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	require.True(t, bootstrap.FreshInit(true, 0))
	require.True(t, bootstrap.FreshInit(false, 3))
	require.False(t, bootstrap.FreshInit(true, 1))
	require.False(t, bootstrap.FreshInit(true, 2))

	require.True(t, bootstrap.ShouldChainCollapse(false, false))
	require.False(t, bootstrap.ShouldChainCollapse(true, false))
	require.False(t, bootstrap.ShouldChainCollapse(false, true))
	require.False(t, bootstrap.ShouldChainCollapse(true, true))

	require.True(t, bootstrap.ShouldInitWorker(false))
	require.False(t, bootstrap.ShouldInitWorker(true))

	status, format := bootstrap.StatusLine(true, true)
	require.Equal(t, "initialized", status)
	require.Equal(t, "Initialized Armature in collapsed layout at %s\n", format)
	status, format = bootstrap.StatusLine(true, false)
	require.Equal(t, "initialized", status)
	require.Equal(t, "Initialized Armature in dual-branch mode at %s\n", format)
	status, format = bootstrap.StatusLine(false, true)
	require.Equal(t, "already_initialized", status)
	require.Equal(t, "Armature already initialized in collapsed layout at %s\n", format)
	status, format = bootstrap.StatusLine(false, false)
	require.Equal(t, "already_initialized", status)
	require.Equal(t, "Armature already initialized in dual-branch mode at %s\n", format)

	require.Equal(t, []string{"ops", "state", "state/issues", "templates", "hooks", "review"}, bootstrap.ScaffoldRelDirs())
}

func TestLegacyAndBackupNotes_REQ_LNGHZN_S1(t *testing.T) {
	t.Parallel()
	msg, ok := bootstrap.LegacySkipNote(0)
	require.False(t, ok)
	require.Empty(t, msg)
	_, ok = bootstrap.LegacySkipNote(-1)
	require.False(t, ok)
	msg, ok = bootstrap.LegacySkipNote(2)
	require.True(t, ok)
	require.Equal(t, "2 legacy file(s) already present in new worktree, not overwritten\n", msg)

	msg, ok = bootstrap.StrandedBackupNote(nil)
	require.False(t, ok)
	require.Empty(t, msg)
	_, ok = bootstrap.StrandedBackupNote([]string{})
	require.False(t, ok)
	msg, ok = bootstrap.StrandedBackupNote([]string{".arm.collapsed-1", ".armature.migrated-2"})
	require.True(t, ok)
	require.Equal(t, "Note: stranded migration backups remain: .arm.collapsed-1, .armature.migrated-2\n", msg)
}

func TestHumanArtifactLine_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	line, ok := bootstrap.HumanArtifactLine(bootstrap.HarnessArtifactResult{
		Platform: "claude", Artifact: "skills", Status: bootstrap.StatusOK, Action: bootstrap.ActionInstall,
	})
	require.False(t, ok)
	require.Empty(t, line)

	line, ok = bootstrap.HumanArtifactLine(bootstrap.HarnessArtifactResult{
		Platform: "codex", Artifact: "skills", Status: bootstrap.StatusUnsupported,
	})
	require.True(t, ok)
	require.Equal(t, "  skills (codex): unsupported\n", line)

	line, ok = bootstrap.HumanArtifactLine(bootstrap.HarnessArtifactResult{
		Platform: "claude", Artifact: "harness_hook_config", Status: bootstrap.StatusSkipped, Note: "kept",
	})
	require.True(t, ok)
	require.Equal(t, "  harness_hook_config (claude): kept\n", line)
}

func TestHarnessRequestAndReject_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	req, err := bootstrap.HarnessRequest(nil, false, false)
	require.NoError(t, err)
	require.Empty(t, req.Platforms)
	require.Equal(t, bootstrap.TargetLocal, req.Target)
	require.False(t, req.WithHooks)

	req, err = bootstrap.HarnessRequest([]string{"claude"}, true, true)
	require.NoError(t, err)
	require.Equal(t, []bootstrap.Platform{bootstrap.PlatformClaude}, req.Platforms)
	require.Equal(t, bootstrap.TargetGlobal, req.Target)
	require.True(t, req.WithHooks)

	_, err = bootstrap.HarnessRequest([]string{"nope"}, false, false)
	require.EqualError(t, err, "build harness setup plan: unknown platform: nope")

	plan, err := bootstrap.BuildPlan(bootstrap.PlanRequest{Platforms: []bootstrap.Platform{bootstrap.PlatformCodex}})
	require.NoError(t, err)
	require.NoError(t, bootstrap.RejectUnsupportedRequest(nil, plan, false))
	require.EqualError(t, bootstrap.RejectUnsupportedRequest([]string{"codex"}, plan, false),
		"platform codex has no supported requested artifacts")
	withHooks, err := bootstrap.BuildPlan(bootstrap.PlanRequest{
		Platforms: []bootstrap.Platform{bootstrap.PlatformCodex}, WithHooks: true,
	})
	require.NoError(t, err)
	require.NoError(t, bootstrap.RejectUnsupportedRequest([]string{"codex"}, withHooks, true))

	mixed, err := bootstrap.BuildPlan(bootstrap.PlanRequest{
		Platforms: []bootstrap.Platform{bootstrap.PlatformClaude, bootstrap.PlatformDevin},
		WithHooks: true,
	})
	require.NoError(t, err)
	require.EqualError(t, bootstrap.RejectUnsupportedRequest([]string{"claude", "devin"}, mixed, true),
		"platform devin has no supported requested artifacts")
}

func TestSetupPlannerImportsNoEffects(t *testing.T) {
	t.Parallel()
	_, thisFile, _, ok := runtime.Caller(0)
	require.True(t, ok)
	entries, err := os.ReadDir(filepath.Dir(thisFile))
	require.NoError(t, err)
	banned := map[string]bool{"os": true, "os/exec": true, "net": true, "net/http": true, "time": true, "io/fs": true}
	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, parseErr := parser.ParseFile(fset, filepath.Join(filepath.Dir(thisFile), name), nil, parser.ImportsOnly)
		require.NoError(t, parseErr)
		for _, imp := range file.Imports {
			path := strings.Trim(imp.Path.Value, `"`)
			require.Falsef(t, banned[path], "%s imports %s", name, path)
		}
	}
}

func stepKinds(steps []bootstrap.Step) []bootstrap.StepKind {
	kinds := make([]bootstrap.StepKind, len(steps))
	for i, step := range steps {
		kinds[i] = step.Kind
	}
	return kinds
}

func stepByKind(t *testing.T, steps []bootstrap.Step, kind bootstrap.StepKind) bootstrap.Step {
	t.Helper()
	for _, step := range steps {
		if step.Kind == kind {
			return step
		}
	}
	return bootstrap.Step{}
}
