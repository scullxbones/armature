// Package bootstrap provides the harness setup planner for arm bootstrap.
package bootstrap

import (
	"fmt"
	"slices"
)

// Platform identifies a supported AI harness.
type Platform string

const (
	platformClaude      Platform = "claude"
	platformCodex       Platform = "codex"
	platformAntigravity Platform = "antigravity"
	platformDevin       Platform = "devin"
)

// ActionKind is the per-cell plan decision.
type ActionKind string

const (
	ActionInstall     ActionKind = "install"
	ActionSkip        ActionKind = "skip"
	ActionUnsupported ActionKind = "unsupported"
)

type platformRow struct {
	Platform          Platform
	Skills            ActionKind
	PluginMetadata    ActionKind
	HarnessHookConfig ActionKind
}

// deployTarget is a bootstrap deploy destination: local checkout or global home.
type deployTarget string

const (
	targetLocal  deployTarget = "local"
	targetGlobal deployTarget = "global"
)

func parseTarget(s string) (deployTarget, error) {
	if s == "" {
		return targetLocal, nil
	}
	t := deployTarget(s)
	if !slices.Contains(allKnownTargets(), t) {
		return "", fmt.Errorf("unknown target %q: allowed values are %q, %q", s, targetLocal, targetGlobal)
	}
	return t, nil
}

func allKnownTargets() []deployTarget {
	return []deployTarget{targetLocal, targetGlobal}
}

// ArtifactKind is a harness artifact cell in a plan row.
type ArtifactKind string

const (
	ArtifactSkills            ArtifactKind = "skills"
	ArtifactPluginMetadata    ArtifactKind = "plugin_metadata"
	ArtifactHarnessHookConfig ArtifactKind = "harness_hook_config"
)

// ArtifactStatus is the recorded outcome of deploying one artifact.
type ArtifactStatus string

const (
	StatusOK          ArtifactStatus = "ok"
	StatusSkipped     ArtifactStatus = "skipped"
	StatusUnsupported ArtifactStatus = "unsupported"
	StatusError       ArtifactStatus = "error"
)

// Plan is the full declarative harness setup plan.
type Plan struct {
	Target deployTarget
	Rows   []platformRow
}

// HarnessArtifactResult captures the outcome of deploying a single artifact.
type HarnessArtifactResult struct {
	Platform Platform       `json:"platform"`
	Artifact ArtifactKind   `json:"artifact"`
	Status   ArtifactStatus `json:"status"`
	Action   ActionKind     `json:"action,omitempty"`
	Note     string         `json:"note,omitempty"`
	Error    string         `json:"error,omitempty"`
}

// planRequest holds the inputs to buildPlan.
type planRequest struct {
	Platforms []Platform // empty = defaultPlatforms()
	Target    deployTarget
	WithHooks bool
}

// parsePlatform maps a CLI platform flag onto the known set.
func parsePlatform(s string) (Platform, error) {
	p := Platform(s)
	if !slices.Contains(allKnownPlatforms(), p) {
		return "", fmt.Errorf("unknown platform: %s", s)
	}
	return p, nil
}

func allKnownPlatforms() []Platform {
	return []Platform{
		platformClaude, platformCodex, platformAntigravity, platformDevin,
	}
}

type platformArtifacts struct {
	skills, pluginMetadata, harnessHookConfig bool
}

func verifiedArtifacts() map[Platform]platformArtifacts {
	return map[Platform]platformArtifacts{
		platformClaude: {skills: true, pluginMetadata: true, harnessHookConfig: true},
		platformCodex:  {harnessHookConfig: true},
	}
}

func installOrUnsupported(verified bool) ActionKind {
	if verified {
		return ActionInstall
	}
	return ActionUnsupported
}

// defaultPlatforms returns the verified default platform set.
// A platform is included if it has verified skills or plugin_metadata support.
func defaultPlatforms() []Platform {
	var result []Platform
	for _, p := range allKnownPlatforms() {
		a := verifiedArtifacts()[p]
		if a.skills || a.pluginMetadata {
			result = append(result, p)
		}
	}
	return result
}

// buildPlan validates the request and generates a declarative harness setup plan.
// Unknown platforms are rejected. An empty Platforms slice defaults to defaultPlatforms();
// an empty Target defaults to local. Unknown Target values are rejected.
func buildPlan(req planRequest) (Plan, error) {
	target, err := parseTarget(string(req.Target))
	if err != nil {
		return Plan{}, err
	}

	platforms := req.Platforms
	if len(platforms) == 0 {
		platforms = defaultPlatforms()
	}

	for _, p := range platforms {
		if _, err := parsePlatform(string(p)); err != nil {
			return Plan{}, err
		}
	}

	var rows []platformRow
	for _, p := range platforms {
		a := verifiedArtifacts()[p]
		row := platformRow{
			Platform:       p,
			Skills:         installOrUnsupported(a.skills),
			PluginMetadata: installOrUnsupported(a.pluginMetadata),
		}

		switch {
		case !req.WithHooks:
			row.HarnessHookConfig = ActionSkip
		default:
			row.HarnessHookConfig = installOrUnsupported(a.harnessHookConfig)
		}

		rows = append(rows, row)
	}

	return Plan{
		Target: target,
		Rows:   rows,
	}, nil
}
