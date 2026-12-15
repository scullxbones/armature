package bootstrap

import (
	"fmt"
	"path/filepath"
)

// harnessFX is the effect set for one harness deploy. The shell owns the
// filesystem, the harness adapters, and stdout.
type harnessFX struct {
	deploySkills func(dest string) error
	deployFlat   func(dest string) error
	deployRepo   func(repoPath, dest string) error
	pluginName   func() (string, error)
	deployPlugin func(dest string) error
	openHook     func(platform string) (owns func(destBase string) (bool, error), write func(destBase string) error, err error)
	printf       func(format string, args ...any)
}

// RunHarness deploys one harness plan. repoPath is the checkout. When global
// is set, home is the destination root and homeErr is the failure to resolve
// it; otherwise the destination root is repoPath. The callbacks perform
// deploys, ownership checks, and printing. This function does not touch the
// filesystem, git, the network, or the clock.
func RunHarness(
	plan Plan,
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
	fx := harnessFX{
		deploySkills: deploySkills,
		deployFlat:   deployFlat,
		deployRepo:   deployRepo,
		pluginName:   pluginName,
		deployPlugin: deployPlugin,
		openHook:     openHook,
		printf:       printf,
	}
	dest, err := harnessDestBase(global, home, homeErr, repoPath)
	if err != nil {
		return nil, err
	}
	var results []HarnessArtifactResult
	for _, row := range plan.Rows {
		results, err = runHarnessRow(results, row, dest, repoPath, fx)
		if err != nil {
			return results, err
		}
	}
	return results, nil
}

func harnessDestBase(global bool, home string, homeErr error, repoPath string) (string, error) {
	if !global {
		return repoPath, nil
	}
	if homeErr != nil {
		return "", fmt.Errorf("resolve home directory: %w", homeErr)
	}
	return home, nil
}

func runHarnessRow(results []HarnessArtifactResult, row platformRow, dest, repo string, fx harnessFX) ([]HarnessArtifactResult, error) {
	var err error
	results, err = runSkills(results, row, dest, repo, fx)
	if err != nil {
		return results, err
	}
	results, err = runPlugin(results, row, dest, fx)
	if err != nil {
		return results, err
	}
	return runHook(results, row, dest, fx)
}

func runSkills(results []HarnessArtifactResult, row platformRow, destBase, repo string, fx harnessFX) ([]HarnessArtifactResult, error) {
	if row.Skills != ActionInstall {
		return recordArtifact(results, row.Platform, ArtifactSkills, row.Skills), nil
	}
	name := string(row.Platform)
	dest := filepath.Join(destBase, ".claude", "skills")
	if err := fx.deploySkills(dest); err != nil {
		return failHarness(results, row.Platform, ArtifactSkills, "deploy skills", name, err)
	}
	if err := fx.deployFlat(dest); err != nil {
		return failHarness(results, row.Platform, ArtifactSkills, "deploy flat skills", name, err)
	}
	if err := fx.deployRepo(repo, dest); err != nil {
		return failHarness(results, row.Platform, ArtifactSkills, "deploy repo agent skills", name, err)
	}
	results = append(results, installedArtifact(row.Platform, ArtifactSkills, fmt.Sprintf("Deployed to %s", dest)))
	fx.printf("Deployed skills to %s for %s\n", dest, name)
	return results, nil
}

func runPlugin(results []HarnessArtifactResult, row platformRow, destBase string, fx harnessFX) ([]HarnessArtifactResult, error) {
	if row.PluginMetadata != ActionInstall {
		return recordArtifact(results, row.Platform, ArtifactPluginMetadata, row.PluginMetadata), nil
	}
	name := string(row.Platform)
	pluginName, err := fx.pluginName()
	if err != nil {
		return results, fmt.Errorf("extract plugin name: %w", err)
	}
	dest := filepath.Join(destBase, ".claude", "plugins", pluginName)
	if err := fx.deployPlugin(dest); err != nil {
		return failHarness(results, row.Platform, ArtifactPluginMetadata, "deploy plugin metadata", name, err)
	}
	results = append(results, installedArtifact(row.Platform, ArtifactPluginMetadata, fmt.Sprintf("Deployed to %s", dest)))
	fx.printf("Deployed plugin configuration to %s for %s\n", dest, name)
	return results, nil
}

func runHook(results []HarnessArtifactResult, row platformRow, destBase string, fx harnessFX) ([]HarnessArtifactResult, error) {
	if row.HarnessHookConfig != ActionInstall {
		return recordArtifact(results, row.Platform, ArtifactHarnessHookConfig, row.HarnessHookConfig), nil
	}
	name := string(row.Platform)
	owns, write, err := fx.openHook(name)
	if err != nil {
		return failHarness(results, row.Platform, ArtifactHarnessHookConfig, "create adapter", name, err)
	}
	owned, err := owns(destBase)
	if err != nil {
		return results, fmt.Errorf("check config ownership for %s: %w", name, err)
	}
	if !owned {
		results = append(results, HarnessArtifactResult{
			Platform: row.Platform,
			Artifact: ArtifactHarnessHookConfig,
			Status:   StatusSkipped,
			Action:   ActionInstall,
			Note:     "existing config not managed by Armature",
		})
		fx.printf("Skipped harness hook config for %s (not managed by Armature)\n", name)
		return results, nil
	}
	if err := write(destBase); err != nil {
		return failHarness(results, row.Platform, ArtifactHarnessHookConfig, "write harness hook config", name, err)
	}
	results = append(results, installedArtifact(row.Platform, ArtifactHarnessHookConfig, ""))
	fx.printf("Deployed harness hook config for %s\n", name)
	return results, nil
}

func recordArtifact(results []HarnessArtifactResult, platform Platform, artifact ArtifactKind, action ActionKind) []HarnessArtifactResult {
	switch action {
	case ActionInstall:
		return results
	case ActionUnsupported:
		return append(results, quietArtifact(platform, artifact, StatusUnsupported, action))
	case ActionSkip:
		return append(results, quietArtifact(platform, artifact, StatusSkipped, action))
	}
	return results
}

func quietArtifact(platform Platform, artifact ArtifactKind, status ArtifactStatus, action ActionKind) HarnessArtifactResult {
	return HarnessArtifactResult{Platform: platform, Artifact: artifact, Status: status, Action: action}
}

func installedArtifact(platform Platform, artifact ArtifactKind, note string) HarnessArtifactResult {
	return HarnessArtifactResult{
		Platform: platform,
		Artifact: artifact,
		Status:   StatusOK,
		Action:   ActionInstall,
		Note:     note,
	}
}

func failHarness(
	results []HarnessArtifactResult,
	platform Platform,
	artifact ArtifactKind,
	verb, platformName string,
	err error,
) ([]HarnessArtifactResult, error) {
	results = append(results, HarnessArtifactResult{
		Platform: platform,
		Artifact: artifact,
		Status:   StatusError,
		Action:   ActionInstall,
		Error:    err.Error(),
	})
	return results, fmt.Errorf("%s for %s: %w", verb, platformName, err)
}
