package promotion

import (
	"fmt"
	"strings"
)

// PlanOpts carries viewer identity and the CLI decision predicate so every
// printed argv is checked with the same code claim/transition use.
type PlanOpts struct {
	Viewer string // current worker ID; empty treats every non-empty holder as foreign when Decide is nil
	Now    int64  // unix seconds for TTL-aware Decide / guidance expiry

	// Decide is the CLI decision predicate for one suggested arm argv against
	// graph g (same refusals as claim/transition). Required in production
	// print paths; when nil, only wouldViolateTreeConsistency gates claims.
	Decide func(argv string, g Graph) error

	// SkipAssessment lets arm merged promote a landed delivery without a
	// recorded review assessment. Sync and land keep the assessment gate.
	SkipAssessment bool
}

func issueFlag(argv string) string {
	fields := strings.Fields(argv)
	for i := 0; i+1 < len(fields); i++ {
		if fields[i] == "--issue" {
			return fields[i+1]
		}
	}
	return ""
}

func defaultDecideOnlyTree() func(string, Graph) error {
	return func(argv string, g Graph) error {
		argv = strings.TrimSpace(argv)
		if !strings.HasPrefix(argv, "arm ") {
			return nil
		}
		issue := issueFlag(argv)
		if issue == "" {
			return nil
		}
		if strings.Contains(argv, "arm claim ") && wouldViolateTreeConsistency(issue, g) {
			return fmt.Errorf("cannot claim %s: under a merged ancestor (tree consistency)", issue)
		}
		return nil
	}
}
