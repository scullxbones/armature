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

// DecideGC chooses the gc report and which worktrees to remove.
// remove is called once per selected worktree when dryRun is false. It reports
// whether that removal deleted the worktree and whether it returned an error.
// An error outranks a successful delete. A binding absent from present is omitted,
// not recorded as a skip. dryRun does not call remove.
// On a dry run, removed is the preview set and skipped and failed are nil.
// Otherwise those three slices are non-nil so a JSON report encodes [].
func DecideGC(
	result ReconcileResult,
	present map[string]bool,
	dryRun bool,
	remove func(Meta) (removed, failed bool),
) (stdout, stderr, removed, skipped, failed, ambiguous []string, err error) {
	ambiguous = result.GCAmbiguous
	if dryRun {
		stdout, stderr = gcReportLines(true, result.GCRemovalSet, nil, nil, ambiguous)
		return stdout, stderr, result.GCRemovalSet, nil, nil, ambiguous, gcExit(nil, ambiguous)
	}
	attempts := gcAttempts(result.GCRemovals, present)
	bindings := make([]string, len(attempts))
	removeFailed := make([]bool, len(attempts))
	removedFlags := make([]bool, len(attempts))
	for i, meta := range attempts {
		okRemoved, didFail := remove(meta)
		bindings[i] = meta.Binding
		removeFailed[i] = didFail
		removedFlags[i] = okRemoved
	}
	removed, skipped, failed = partitionGC(bindings, removeFailed, removedFlags)
	stdout, stderr = gcReportLines(false, removed, skipped, failed, ambiguous)
	return stdout, stderr, removed, skipped, failed, ambiguous, gcExit(failed, ambiguous)
}

// gcAttempts keeps removals whose binding is present in the loaded issue set.
// A missing binding is omitted. The shell does not record that omission as a skip.
func gcAttempts(removals []Meta, present map[string]bool) []Meta {
	attempts := make([]Meta, 0, len(removals))
	for _, meta := range removals {
		if present[meta.Binding] {
			attempts = append(attempts, meta)
		}
	}
	return attempts
}

// partitionGC classifies each removal the shell attempted.
// A removal error outranks a successful remove. Anything else was skipped.
// The three slices are always non-nil so a JSON report encodes [].
func partitionGC(bindings []string, removeFailed, removed []bool) (removedIDs, skippedIDs, failedIDs []string) {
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

// gcExit is the gc process status. Failures outrank ambiguous candidates.
// A clean pass returns nil.
func gcExit(failed, ambiguous []string) error {
	if len(failed) > 0 {
		return fmt.Errorf("failed to remove %d worktree(s)", len(failed))
	}
	if len(ambiguous) > 0 {
		return fmt.Errorf("%d ambiguous GC candidate(s) not removed; resolve manually", len(ambiguous))
	}
	return nil
}

// gcReportLines is the human gc report.
// When dryRun is set, removed is the preview set and skipped and failed are ignored.
// Stdout is the removal section. Stderr is skips, failures, then ambiguous candidates.
func gcReportLines(dryRun bool, removed, skipped, failed, ambiguous []string) (stdout, stderr []string) {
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
