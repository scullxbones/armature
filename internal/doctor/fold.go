package doctor

import "sort"

// FoldTree merges tree-consistency lines into the D14 check.
// The shell computes the lines with promotion.TreeConsistencyViolations;
// this package does not import promotion. An empty list leaves the report
// unchanged, including a done-under-merged D14 that tree consistency does
// not repeat.
func FoldTree(report *Report, viol []string) {
	if report == nil || len(viol) == 0 {
		return
	}
	idx := -1
	seen := map[string]bool{}
	for i := range report.Checks {
		if report.Checks[i].Check != "D14" {
			continue
		}
		idx = i
		for _, item := range report.Checks[i].Items {
			seen[item] = true
		}
		break
	}
	if idx < 0 {
		return
	}
	f := &report.Checks[idx]
	for _, v := range viol {
		if seen[v] {
			continue
		}
		f.Items = append(f.Items, v)
		seen[v] = true
	}
	sort.Strings(f.Items)
	f.Severity = SeverityWarning
	f.Message = "Done or open/claimed work under a merged ancestor"
}
