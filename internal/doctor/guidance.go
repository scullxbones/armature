package doctor

type checkGuidance struct {
	explanation string
	suggested   []string
}

// Guidance is the --explain text for a doctor check that does not need the
// promotion graph. D14 stays in promotion.DoctorD14Guidance because this
// package cannot import promotion.
func Guidance(check string) (explanation string, suggested []string) {
	g, ok := guidanceByCheck()[check]
	if !ok {
		return "Doctor reported a non-OK check; see the validation codes reference for remediation.",
			[]string{"see docs/validation-codes.md"}
	}
	return g.explanation, g.suggested
}

func guidanceByCheck() map[string]checkGuidance {
	return map[string]checkGuidance{
		"D1": {
			explanation: "Git commits reference issue IDs that are not done or merged, so history and the issue graph have drifted.",
			suggested:   []string{"arm transition <issue-id> --to done"},
		},
		"D2": {
			explanation: "A worker's claim TTL expired without a heartbeat, which can block other workers from taking the issue.",
			suggested:   []string{"arm doctor --fix"},
		},
		"D3": {
			explanation: "Ops reference issue IDs that are not in the materialized graph, usually after a revert or a truncated log.",
			suggested:   []string{"arm log --json"},
		},
		"D4": {
			explanation: "A child issue names a missing parent, or an issue names itself as its parent (self-parent). D5 only walks blocked_by cycles.",
			suggested:   []string{"arm reparent --issue <child-id> --parent <parent-id>"},
		},
		"D5": {
			explanation: "A blocked_by cycle makes every issue in the loop permanently unready.",
			suggested:   []string{"arm unlink --source <issue-id> --dep <issue-id>"},
		},
		"D6": {
			explanation: "Uncited issues have no documented origin, so they cannot be promoted until they cite a source or accept citation risk.",
			suggested:   []string{"arm sources link <issue-id> --source-id <source-uuid>"},
		},
		"D7": {
			explanation: "Ops were excluded because the log file name does not match the worker ID recorded in the op.",
			suggested:   []string{"mv .armature/ops/<expected>.log .armature/ops/<got>.log"},
		},
		"D8": {
			explanation: "Dirty or untracked paths sit outside the active task's declared scope.",
			suggested:   []string{"arm scope-rename or remove the stray path"},
		},
		"D9": {
			explanation: "A checkout lives under .worktrees/ with no issue binding, so it is an unmanaged stray worktree.",
			suggested:   []string{"arm claim --issue <issue-id> --worktree <path>; or git worktree remove --force <path>"},
		},
		"D10": {
			explanation: "config.json failed a strict decode or a present field is out of range.",
			suggested:   []string{"edit .armature/config.json and re-run arm doctor"},
		},
		"D11": {
			explanation: "origin/_armature is missing, local-only ops are stale past local_only_ops_stale_hours, or the ops remote tip could not be verified.",
			suggested:   []string{"arm push-ops"},
		},
		"D12": {
			explanation: "The ops worktree is behind origin/_armature so the DAG cannot " +
				"be confirmed fresh, or origin/_armature could not be fetched so " +
				"the lag number may be stale. Warnings are ignored; behind is an error.",
			suggested: []string{"git -C .armature fetch origin _armature && git -C .armature rebase origin/_armature"},
		},
		"D13": {
			explanation: "A merged leaf has no stored delivery match, so nothing in git proves its work landed; " +
				"it predates ADR 0022 or bypassed arm sync / arm merged. It stays merged: doctor never demotes it.",
			suggested: []string{"arm show --issue <issue-id>"},
		},
		"D15": {
			explanation: "A done issue's delivery tip is not on the integration branch. done is not merged: " +
				"merge the tip, then promote with arm merged.",
			suggested: []string{"arm merged --issue <issue-id>"},
		},
	}
}
