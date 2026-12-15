// Package bootstrap provides the harness setup planner for arm bootstrap.
package bootstrap

import (
	"encoding/json"
	"fmt"
	"slices"
)

// platform identifies a supported AI harness.
type platform string

const (
	platformClaude      platform = "claude"
	platformCodex       platform = "codex"
	platformAntigravity platform = "antigravity"
	platformDevin       platform = "devin"
)

// actionKind is the per-cell plan decision.
type actionKind string

const (
	actionInstall     actionKind = "install"
	actionSkip        actionKind = "skip"
	actionUnsupported actionKind = "unsupported"
)

type platformRow struct {
	platform          platform
	Skills            actionKind
	PluginMetadata    actionKind
	HarnessHookConfig actionKind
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

// artifactKind is a harness artifact cell in a plan row.
type artifactKind string

const (
	artifactSkills            artifactKind = "skills"
	artifactPluginMetadata    artifactKind = "plugin_metadata"
	artifactHarnessHookConfig artifactKind = "harness_hook_config"
)

// artifactStatus is the recorded outcome of deploying one artifact.
type artifactStatus string

const (
	statusOK          artifactStatus = "ok"
	statusSkipped     artifactStatus = "skipped"
	statusUnsupported artifactStatus = "unsupported"
	statusError       artifactStatus = "error"
)

// plan is the full declarative harness setup plan.
type harnessPlan struct {
	Target deployTarget
	Rows   []platformRow
}

// HarnessArtifactResult is one harness deploy row in bootstrap JSON.
type HarnessArtifactResult struct {
	platform platform
	artifact artifactKind
	status   artifactStatus
	action   actionKind
	note     string
	failure  string
}

type harnessArtifactJSON struct {
	Platform string `json:"platform"`
	Artifact string `json:"artifact"`
	Status   string `json:"status"`
	Action   string `json:"action,omitempty"`
	Note     string `json:"note,omitempty"`
	Error    string `json:"error,omitempty"`
}

// MarshalJSON writes the bootstrap harness row. Empty action, note, and error are omitted.
func (r HarnessArtifactResult) MarshalJSON() ([]byte, error) {
	return json.Marshal(harnessArtifactJSON{
		Platform: string(r.platform),
		Artifact: string(r.artifact),
		Status:   string(r.status),
		Action:   string(r.action),
		Note:     r.note,
		Error:    r.failure,
	})
}

// UnmarshalJSON reads a harness row, including unknown artifact and status strings.
func (r *HarnessArtifactResult) UnmarshalJSON(data []byte) error {
	var payload harnessArtifactJSON
	if err := json.Unmarshal(data, &payload); err != nil {
		return err
	}
	r.platform = platform(payload.Platform)
	r.artifact = artifactKind(payload.Artifact)
	r.status = artifactStatus(payload.Status)
	r.action = actionKind(payload.Action)
	r.note = payload.Note
	r.failure = payload.Error
	return nil
}

// planRequest holds the inputs to buildPlan.
type planRequest struct {
	Platforms []platform // empty = defaultPlatforms()
	Target    deployTarget
	WithHooks bool
}

// parsePlatform maps a CLI platform flag onto the known set.
func parsePlatform(s string) (platform, error) {
	p := platform(s)
	if !slices.Contains(allKnownPlatforms(), p) {
		return "", fmt.Errorf("unknown platform: %s", s)
	}
	return p, nil
}

func allKnownPlatforms() []platform {
	return []platform{
		platformClaude, platformCodex, platformAntigravity, platformDevin,
	}
}

type platformArtifacts struct {
	skills, pluginMetadata, harnessHookConfig bool
}

func verifiedArtifacts() map[platform]platformArtifacts {
	return map[platform]platformArtifacts{
		platformClaude: {skills: true, pluginMetadata: true, harnessHookConfig: true},
		platformCodex:  {harnessHookConfig: true},
	}
}

func installOrUnsupported(verified bool) actionKind {
	if verified {
		return actionInstall
	}
	return actionUnsupported
}

// defaultPlatforms returns the verified default platform set.
// A platform is included if it has verified skills or plugin_metadata support.
func defaultPlatforms() []platform {
	var result []platform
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
func buildPlan(req planRequest) (harnessPlan, error) {
	target, err := parseTarget(string(req.Target))
	if err != nil {
		return harnessPlan{}, err
	}

	platforms := req.Platforms
	if len(platforms) == 0 {
		platforms = defaultPlatforms()
	}

	for _, p := range platforms {
		if _, err := parsePlatform(string(p)); err != nil {
			return harnessPlan{}, err
		}
	}

	var rows []platformRow
	for _, p := range platforms {
		a := verifiedArtifacts()[p]
		row := platformRow{
			platform:       p,
			Skills:         installOrUnsupported(a.skills),
			PluginMetadata: installOrUnsupported(a.pluginMetadata),
		}

		switch {
		case !req.WithHooks:
			row.HarnessHookConfig = actionSkip
		default:
			row.HarnessHookConfig = installOrUnsupported(a.harnessHookConfig)
		}

		rows = append(rows, row)
	}

	return harnessPlan{
		Target: target,
		Rows:   rows,
	}, nil
}
