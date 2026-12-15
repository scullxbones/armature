package promotion

import "strings"

// d14ExplanationText is the standing D14 narrative. Tree repair is appended
// only when a finding's plan carries guidance.
func d14ExplanationText() string {
	return strings.Join([]string{
		"An issue is still done while its parent is already merged — a stuck ",
		"done→merged promotion — or open/claimed work sits under a merged ancestor. ",
		"Merged-under-cancelled parents are not this check.",
	}, "")
}

// DoctorD14Guidance is the --explain text for one D14 finding list.
// Live-lease lines are emitted once per call, not once per item.
// The doctor package cannot import promotion, so the shell asks for this
// from the explain callback instead of folding it into doctor.Command.
func DoctorD14Guidance(items []string, graph Graph, opts PlanOpts) (explanation string, suggested []string) {
	explanation = d14ExplanationText()
	if len(items) == 0 || graph == nil {
		return explanation, []string{FallbackGuidance}
	}

	var cmds []string
	var needsTreeRepair bool
	seenLive := map[string]bool{}
	for _, item := range items {
		plan := RemediationsPlanOpts(FindingID(item), graph, opts)
		if len(plan.Guidance) > 0 {
			needsTreeRepair = true
		}
		plan.Guidance = dedupeLiveLease(plan.Guidance, seenLive)
		cmds = append(cmds, RenderGroupedNextActions(item, plan)...)
	}
	if needsTreeRepair {
		explanation += " " + TreeRepairGuidance
	}
	return explanation, cmds
}

// dedupeLiveLease drops blank lines and repeats of the same live-lease sentence.
func dedupeLiveLease(lines []string, seen map[string]bool) []string {
	var out []string
	for _, g := range lines {
		g = strings.TrimSpace(g)
		if g == "" {
			continue
		}
		if IsGuidanceRemediation(g) && strings.Contains(g, " lease on ") {
			if seen[g] {
				continue
			}
			seen[g] = true
		}
		out = append(out, g)
	}
	return out
}
