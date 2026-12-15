package bootstrap

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
)

type harnessLog struct {
	skills    []string
	flat      []string
	repo      []string
	plugins   []string
	name      string
	nameErr   error
	names     int
	skillErr  error
	flatErr   error
	repoErr   error
	pluginErr error
	opens     []string
	openErr   error
	owned     bool
	ownsErr   error
	ownsCalls int
	ownsDest  []string
	writes    []string
	writeErr  error
	prints    []string
}

func (h *harnessLog) run(plan Plan, global bool, home string, homeErr error) ([]HarnessArtifactResult, error) {
	const repo = "/repo"
	return RunHarness(plan, repo, global, home, homeErr,
		func(dest string) error {
			h.skills = append(h.skills, dest)
			return h.skillErr
		},
		func(dest string) error {
			h.flat = append(h.flat, dest)
			return h.flatErr
		},
		func(repoPath, dest string) error {
			h.repo = append(h.repo, repoPath+"|"+dest)
			return h.repoErr
		},
		func() (string, error) {
			h.names++
			return h.name, h.nameErr
		},
		func(dest string) error {
			h.plugins = append(h.plugins, dest)
			return h.pluginErr
		},
		func(platform string) (func(string) (bool, error), func(string) error, error) {
			h.opens = append(h.opens, platform)
			if h.openErr != nil {
				return nil, nil, h.openErr
			}
			return func(dest string) (bool, error) {
					h.ownsCalls++
					h.ownsDest = append(h.ownsDest, dest)
					return h.owned, h.ownsErr
				}, func(dest string) error {
					h.writes = append(h.writes, dest)
					return h.writeErr
				}, nil
		},
		func(format string, args ...any) {
			h.prints = append(h.prints, fmt.Sprintf(format, args...))
		},
	)
}

func claudeRow(skills, plugin, hooks ActionKind) platformRow {
	return platformRow{Platform: platformClaude, Skills: skills, PluginMetadata: plugin, HarnessHookConfig: hooks}
}

func TestRunHarnessLocalInstall_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	log := &harnessLog{name: "armature", owned: true}
	homeErr := errors.New("no home")
	results, err := log.run(Plan{Rows: []platformRow{claudeRow(ActionInstall, ActionInstall, ActionInstall)}}, false, "/home", homeErr)
	require.NoError(t, err)
	require.Equal(t, []string{"/repo/.claude/skills"}, log.skills)
	require.Equal(t, []string{"/repo/.claude/skills"}, log.flat)
	require.Equal(t, []string{"/repo|/repo/.claude/skills"}, log.repo)
	require.Equal(t, 1, log.names)
	require.Equal(t, []string{"/repo/.claude/plugins/armature"}, log.plugins)
	require.Equal(t, []string{"claude"}, log.opens)
	require.Equal(t, []string{"/repo"}, log.ownsDest)
	require.Equal(t, []string{"/repo"}, log.writes)
	require.Equal(t, []string{
		"Deployed skills to /repo/.claude/skills for claude\n",
		"Deployed plugin configuration to /repo/.claude/plugins/armature for claude\n",
		"Deployed harness hook config for claude\n",
	}, log.prints)
	require.Equal(t, []HarnessArtifactResult{
		{Platform: platformClaude, Artifact: ArtifactSkills, Status: StatusOK, Action: ActionInstall, Note: "Deployed to /repo/.claude/skills"},
		{Platform: platformClaude, Artifact: ArtifactPluginMetadata, Status: StatusOK, Action: ActionInstall, Note: "Deployed to /repo/.claude/plugins/armature"},
		{Platform: platformClaude, Artifact: ArtifactHarnessHookConfig, Status: StatusOK, Action: ActionInstall},
	}, results)
}

func TestRunHarnessGlobalHome_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	log := &harnessLog{name: "plug"}
	results, err := log.run(Plan{Rows: []platformRow{claudeRow(ActionInstall, ActionSkip, ActionSkip)}}, true, "/home", nil)
	require.NoError(t, err)
	require.Equal(t, []string{"/home/.claude/skills"}, log.skills)
	require.Empty(t, log.plugins)
	require.Empty(t, log.opens)
	require.Equal(t, StatusOK, results[0].Status)
	require.Equal(t, StatusSkipped, results[1].Status)
	require.Equal(t, ActionSkip, results[1].Action)
	require.Equal(t, ArtifactPluginMetadata, results[1].Artifact)
	require.Equal(t, StatusSkipped, results[2].Status)
	require.Equal(t, ActionSkip, results[2].Action)
}

func TestRunHarnessHomeError_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	log := &harnessLog{}
	results, err := log.run(Plan{Rows: []platformRow{claudeRow(ActionInstall, ActionInstall, ActionInstall)}}, true, "", errors.New("missing"))
	require.EqualError(t, err, "resolve home directory: missing")
	require.Nil(t, results)
	require.Empty(t, log.skills)
}

func TestRunHarnessEmptyPlan_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	log := &harnessLog{}
	results, err := log.run(Plan{}, false, "", nil)
	require.NoError(t, err)
	require.Nil(t, results)
}

func TestRunHarnessSkillFailuresStopTheRow_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	log := &harnessLog{skillErr: errors.New("skills broke")}
	results, err := log.run(Plan{Rows: []platformRow{claudeRow(ActionInstall, ActionInstall, ActionInstall)}}, false, "", nil)
	require.EqualError(t, err, "deploy skills for claude: skills broke")
	require.Equal(t, []HarnessArtifactResult{{
		Platform: platformClaude, Artifact: ArtifactSkills, Status: StatusError, Action: ActionInstall, Error: "skills broke",
	}}, results)
	require.Empty(t, log.flat)
	require.Zero(t, log.names)

	log = &harnessLog{flatErr: errors.New("flat broke")}
	results, err = log.run(Plan{Rows: []platformRow{claudeRow(ActionInstall, ActionInstall, ActionInstall)}}, false, "", nil)
	require.EqualError(t, err, "deploy flat skills for claude: flat broke")
	require.Len(t, results, 1)
	require.Empty(t, log.repo)

	log = &harnessLog{repoErr: errors.New("repo broke")}
	results, err = log.run(Plan{Rows: []platformRow{claudeRow(ActionInstall, ActionInstall, ActionInstall)}}, false, "", nil)
	require.EqualError(t, err, "deploy repo agent skills for claude: repo broke")
	require.Equal(t, "repo broke", results[0].Error)
	require.Zero(t, log.names)
}

func TestRunHarnessPluginNameAndDeploy_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	log := &harnessLog{nameErr: errors.New("no name")}
	results, err := log.run(Plan{Rows: []platformRow{claudeRow(ActionSkip, ActionInstall, ActionSkip)}}, false, "", nil)
	require.EqualError(t, err, "extract plugin name: no name")
	require.Len(t, results, 1)
	require.Equal(t, ArtifactSkills, results[0].Artifact)
	require.Equal(t, StatusSkipped, results[0].Status)
	require.Empty(t, log.plugins)

	log = &harnessLog{name: "plug", pluginErr: errors.New("plugin broke")}
	results, err = log.run(Plan{Rows: []platformRow{claudeRow(ActionUnsupported, ActionInstall, ActionUnsupported)}}, false, "", nil)
	require.EqualError(t, err, "deploy plugin metadata for claude: plugin broke")
	require.Equal(t, ArtifactSkills, results[0].Artifact)
	require.Equal(t, StatusUnsupported, results[0].Status)
	require.Equal(t, ActionUnsupported, results[0].Action)
	require.Equal(t, StatusError, results[1].Status)
	require.Equal(t, "plugin broke", results[1].Error)
	require.Len(t, results, 2)
}

func TestRunHarnessHookBranches_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	log := &harnessLog{openErr: errors.New("no adapter")}
	results, err := log.run(Plan{Rows: []platformRow{claudeRow(ActionSkip, ActionSkip, ActionInstall)}}, false, "", nil)
	require.EqualError(t, err, "create adapter for claude: no adapter")
	require.Equal(t, StatusError, results[2].Status)
	require.Equal(t, "no adapter", results[2].Error)
	require.Zero(t, log.ownsCalls)

	log = &harnessLog{ownsErr: errors.New("stat failed")}
	results, err = log.run(Plan{Rows: []platformRow{claudeRow(ActionSkip, ActionSkip, ActionInstall)}}, false, "", nil)
	require.EqualError(t, err, "check config ownership for claude: stat failed")
	require.Len(t, results, 2)
	require.Empty(t, log.writes)
	require.Equal(t, []string{"/repo"}, log.ownsDest)

	log = &harnessLog{owned: false}
	results, err = log.run(Plan{Rows: []platformRow{claudeRow(ActionSkip, ActionSkip, ActionInstall)}}, false, "", nil)
	require.NoError(t, err)
	require.Equal(t, HarnessArtifactResult{
		Platform: platformClaude, Artifact: ArtifactHarnessHookConfig, Status: StatusSkipped, Action: ActionInstall,
		Note: "existing config not managed by Armature",
	}, results[2])
	require.Equal(t, []string{"Skipped harness hook config for claude (not managed by Armature)\n"}, log.prints)
	require.Empty(t, log.writes)

	log = &harnessLog{owned: true, writeErr: errors.New("write broke")}
	results, err = log.run(Plan{Rows: []platformRow{claudeRow(ActionSkip, ActionSkip, ActionInstall)}}, false, "", nil)
	require.EqualError(t, err, "write harness hook config for claude: write broke")
	require.Equal(t, "write broke", results[2].Error)
	require.Equal(t, StatusError, results[2].Status)
}

func TestRunHarnessRecordsRowsInOrder_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	log := &harnessLog{owned: false}
	plan := Plan{Rows: []platformRow{
		{Platform: platformClaude, Skills: ActionUnsupported, PluginMetadata: ActionUnsupported, HarnessHookConfig: ActionSkip},
		{Platform: platformCodex, Skills: ActionUnsupported, PluginMetadata: ActionUnsupported, HarnessHookConfig: ActionInstall},
	}}
	results, err := log.run(plan, false, "", nil)
	require.NoError(t, err)
	require.Equal(t, []ArtifactKind{
		ArtifactSkills, ArtifactPluginMetadata, ArtifactHarnessHookConfig,
		ArtifactSkills, ArtifactPluginMetadata, ArtifactHarnessHookConfig,
	}, []ArtifactKind{
		results[0].Artifact, results[1].Artifact, results[2].Artifact,
		results[3].Artifact, results[4].Artifact, results[5].Artifact,
	})
	require.Equal(t, platformCodex, results[5].Platform)
	require.Equal(t, "existing config not managed by Armature", results[5].Note)
	require.Equal(t, []string{"codex"}, log.opens)

	log = &harnessLog{}
	results, err = log.run(Plan{Rows: []platformRow{claudeRow(ActionKind("later"), ActionInstall, ActionSkip)}}, false, "", nil)
	require.NoError(t, err)
	require.Equal(t, ArtifactPluginMetadata, results[0].Artifact)
	require.Len(t, results, 2)
}

func TestRunHarnessUnknownActionIsOmitted_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	skipped := recordArtifact(nil, platformClaude, ArtifactSkills, ActionSkip)
	require.Equal(t, StatusSkipped, skipped[0].Status)
	unsupported := recordArtifact(nil, platformClaude, ArtifactSkills, ActionUnsupported)
	require.Equal(t, StatusUnsupported, unsupported[0].Status)
	require.Nil(t, recordArtifact(nil, platformClaude, ArtifactSkills, ActionInstall))
	require.Nil(t, recordArtifact(nil, platformClaude, ArtifactSkills, ActionKind("other")))
}
