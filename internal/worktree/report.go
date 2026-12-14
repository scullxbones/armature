package worktree

import "fmt"

// ListLines is the human `arm worktree list` report, one line per row.
// An empty classification is the single in-order sentence.
func ListLines(result ReconcileResult) []string {
	lines := appendSection(nil, "BOUND WORKTREES:", result.BoundWorktrees)
	lines = appendSection(lines, "ORPHANS (no live claim):", result.Orphans)
	lines = appendSection(lines, "GHOSTS (recorded but missing on disk):", result.Ghosts)
	lines = appendSection(lines, "GC-READY (merged/cancelled with worktree):", result.GCRemovalSet)
	lines = appendSection(lines, "UNRECOGNIZED (worktree maps to no known issue):", result.Unrecognized)
	lines = appendSection(lines, "AMBIGUOUS GC CANDIDATES (nothing removed):", result.GCAmbiguous)
	if len(lines) == 0 {
		return []string{"No worktrees found or all are in order."}
	}
	return lines
}

func appendSection(lines []string, heading string, ids []string) []string {
	if len(ids) == 0 {
		return lines
	}
	lines = append(lines, heading)
	for _, id := range ids {
		lines = append(lines, "  "+id)
	}
	return lines
}

// GCAttempts keeps removals whose binding is present in the loaded issue set.
// A missing binding is omitted. The shell does not record that omission as a skip.
func GCAttempts(removals []Meta, present map[string]bool) []Meta {
	attempts := make([]Meta, 0, len(removals))
	for _, meta := range removals {
		if present[meta.Binding] {
			attempts = append(attempts, meta)
		}
	}
	return attempts
}

// PartitionGC classifies each removal the shell attempted.
// A removal error outranks a successful remove. Anything else was skipped.
// The three slices are always non-nil so a JSON report encodes [].
func PartitionGC(bindings []string, removeFailed, removed []bool) (removedIDs, skippedIDs, failedIDs []string) {
	removedIDs = []string{}
	skippedIDs = []string{}
	failedIDs = []string{}
	for i, id := range bindings {
		switch {
		case removeFailed[i]:
			failedIDs = append(failedIDs, id)
		case removed[i]:
			removedIDs = append(removedIDs, id)
		default:
			skippedIDs = append(skippedIDs, id)
		}
	}
	return removedIDs, skippedIDs, failedIDs
}

// GCExit is the gc process status. Failures outrank ambiguous candidates.
// A clean pass returns nil.
func GCExit(failed, ambiguous []string) error {
	if len(failed) > 0 {
		return fmt.Errorf("failed to remove %d worktree(s)", len(failed))
	}
	if len(ambiguous) > 0 {
		return fmt.Errorf("%d ambiguous GC candidate(s) not removed; resolve manually", len(ambiguous))
	}
	return nil
}

// GCReportLines is the human gc report.
// When dryRun is set, removed is the preview set and skipped and failed are ignored.
// Stdout is the removal section. Stderr is skips, failures, then ambiguous candidates.
func GCReportLines(dryRun bool, removed, skipped, failed, ambiguous []string) (stdout, stderr []string) {
	if dryRun {
		return dryRunStdout(removed), ambiguousLines(ambiguous, "AMBIGUOUS GC CANDIDATES (nothing would be removed):")
	}
	stdout = countSection(removed, "Removed %d worktree(s):")
	stderr = append(stderr, countSection(skipped, "Skipped %d worktree(s) (not found or binding mismatch):")...)
	stderr = append(stderr, countSection(failed, "Failed to remove %d worktree(s):")...)
	stderr = append(stderr, ambiguousLines(ambiguous, "AMBIGUOUS GC CANDIDATES (nothing removed):")...)
	return stdout, stderr
}

func dryRunStdout(ids []string) []string {
	if len(ids) == 0 {
		return []string{"dry-run: no worktrees to remove"}
	}
	return countSection(ids, "dry-run: would remove %d worktree(s):")
}

func countSection(ids []string, heading string) []string {
	if len(ids) == 0 {
		return nil
	}
	lines := []string{fmt.Sprintf(heading, len(ids))}
	return append(lines, indentIDs(ids)...)
}

func ambiguousLines(ids []string, heading string) []string {
	if len(ids) == 0 {
		return nil
	}
	lines := []string{heading}
	return append(lines, indentIDs(ids)...)
}

func indentIDs(ids []string) []string {
	lines := make([]string, 0, len(ids))
	for _, id := range ids {
		lines = append(lines, "  "+id)
	}
	return lines
}
