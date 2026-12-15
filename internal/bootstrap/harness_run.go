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

// runHarness deploys one harness plan. repoPath is the checkout. When global
// is set, home is the destination root and homeErr is the failure to resolve
// it; otherwise the destination root is repoPath. The callbacks perform
// deploys, ownership checks, and printing. This function does not touch the
// filesystem, git, the network, or the clock.
func runHarness(
	plan harnessPlan,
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
	if row.Skills != actionInstall {
		return recordArtifact(results, row.platform, artifactSkills, row.Skills), nil
	}
	name := string(row.platform)
	dest := filepath.Join(destBase, ".claude", "skills")
	if err := fx.deploySkills(dest); err != nil {
		return failHarness(results, row.platform, artifactSkills, "deploy skills", name, err)
	}
	if err := fx.deployFlat(dest); err != nil {
		return failHarness(results, row.platform, artifactSkills, "deploy flat skills", name, err)
	}
	if err := fx.deployRepo(repo, dest); err != nil {
		return failHarness(results, row.platform, artifactSkills, "deploy repo agent skills", name, err)
	}
	results = append(results, installedArtifact(row.platform, artifactSkills, fmt.Sprintf("Deployed to %s", dest)))
	fx.printf("Deployed skills to %s for %s\n", dest, name)
	return results, nil
}

func runPlugin(results []HarnessArtifactResult, row platformRow, destBase string, fx harnessFX) ([]HarnessArtifactResult, error) {
	if row.PluginMetadata != actionInstall {
		return recordArtifact(results, row.platform, artifactPluginMetadata, row.PluginMetadata), nil
	}
	name := string(row.platform)
	pluginName, err := fx.pluginName()
	if err != nil {
		return results, fmt.Errorf("extract plugin name: %w", err)
	}
	dest := filepath.Join(destBase, ".claude", "plugins", pluginName)
	if err := fx.deployPlugin(dest); err != nil {
		return failHarness(results, row.platform, artifactPluginMetadata, "deploy plugin metadata", name, err)
	}
	results = append(results, installedArtifact(row.platform, artifactPluginMetadata, fmt.Sprintf("Deployed to %s", dest)))
	fx.printf("Deployed plugin configuration to %s for %s\n", dest, name)
	return results, nil
}

func runHook(results []HarnessArtifactResult, row platformRow, destBase string, fx harnessFX) ([]HarnessArtifactResult, error) {
	if row.HarnessHookConfig != actionInstall {
		return recordArtifact(results, row.platform, artifactHarnessHookConfig, row.HarnessHookConfig), nil
	}
	name := string(row.platform)
	owns, write, err := fx.openHook(name)
	if err != nil {
		return failHarness(results, row.platform, artifactHarnessHookConfig, "create adapter", name, err)
	}
	owned, err := owns(destBase)
	if err != nil {
		return results, fmt.Errorf("check config ownership for %s: %w", name, err)
	}
	if !owned {
		results = append(results, HarnessArtifactResult{
			platform: row.platform,
			artifact: artifactHarnessHookConfig,
			status:   statusSkipped,
			action:   actionInstall,
			note:     "existing config not managed by Armature",
		})
		fx.printf("Skipped harness hook config for %s (not managed by Armature)\n", name)
		return results, nil
	}
	if err := write(destBase); err != nil {
		return failHarness(results, row.platform, artifactHarnessHookConfig, "write harness hook config", name, err)
	}
	results = append(results, installedArtifact(row.platform, artifactHarnessHookConfig, ""))
	fx.printf("Deployed harness hook config for %s\n", name)
	return results, nil
}

func recordArtifact(results []HarnessArtifactResult, platform platform, artifact artifactKind, action actionKind) []HarnessArtifactResult {
	switch action {
	case actionInstall:
		return results
	case actionUnsupported:
		return append(results, quietArtifact(platform, artifact, statusUnsupported, action))
	case actionSkip:
		return append(results, quietArtifact(platform, artifact, statusSkipped, action))
	}
	return results
}

func quietArtifact(platform platform, artifact artifactKind, status artifactStatus, action actionKind) HarnessArtifactResult {
	return HarnessArtifactResult{platform: platform, artifact: artifact, status: status, action: action}
}

func installedArtifact(platform platform, artifact artifactKind, note string) HarnessArtifactResult {
	return HarnessArtifactResult{
		platform: platform,
		artifact: artifact,
		status:   statusOK,
		action:   actionInstall,
		note:     note,
	}
}

func failHarness(
	results []HarnessArtifactResult,
	platform platform,
	artifact artifactKind,
	verb, platformName string,
	err error,
) ([]HarnessArtifactResult, error) {
	results = append(results, HarnessArtifactResult{
		platform: platform,
		artifact: artifact,
		status:   statusError,
		action:   actionInstall,
		failure:  err.Error(),
	})
	return results, fmt.Errorf("%s for %s: %w", verb, platformName, err)
}
