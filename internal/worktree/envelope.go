package worktree

// gcRow is one structured gc result. The JSON encoder reads ID and Action.
// The type stays unexported because the command passes the slice through.
type gcRow struct {
	ID     string `json:"id,omitempty"`
	Action string `json:"action,omitempty"`
}

const gcEnvelopeHint = "arm worktree list classifies bound, orphan, ghost, and gc-ready worktrees"

// GCEnvelope plans the structured `arm worktree gc` report.
// Rows are removed, then skipped, then failed, then ambiguous. A dry run omits
// skipped and failed and labels the preview rows would_remove. Adjuncts keep
// the id slices passed in, including a nil slice, and each slice's count.
// Help is the one-line or two-line contract text for that shape.
func GCEnvelope(removed, skipped, failed, ambiguous []string, dryRun bool) (rows []gcRow, help []string, adjuncts map[string]any) {
	rows = gcEnvelopeRows(removed, skipped, failed, ambiguous, dryRun)
	return rows, gcEnvelopeHelp(len(rows), dryRun), gcEnvelopeAdjuncts(removed, skipped, failed, ambiguous, dryRun)
}

func gcEnvelopeRows(removed, skipped, failed, ambiguous []string, dryRun bool) []gcRow {
	action := "removed"
	if dryRun {
		action = "would_remove"
	}
	rows := make([]gcRow, 0)
	rows = appendGCRows(rows, removed, action)
	if dryRun {
		return appendGCRows(rows, ambiguous, "ambiguous")
	}
	rows = appendGCRows(rows, skipped, "skipped")
	rows = appendGCRows(rows, failed, "failed")
	return appendGCRows(rows, ambiguous, "ambiguous")
}

func appendGCRows(rows []gcRow, ids []string, action string) []gcRow {
	for _, id := range ids {
		rows = append(rows, gcRow{ID: id, Action: action})
	}
	return rows
}

func gcEnvelopeHelp(rowCount int, dryRun bool) []string {
	if rowCount == 0 && dryRun {
		return []string{"dry-run: no worktrees would be removed", gcEnvelopeHint}
	}
	if rowCount == 0 {
		return []string{"no worktrees removed", gcEnvelopeHint}
	}
	if dryRun {
		return []string{"dry-run: no worktrees were removed", gcEnvelopeHint}
	}
	return []string{gcEnvelopeHint}
}

func gcEnvelopeAdjuncts(removed, skipped, failed, ambiguous []string, dryRun bool) map[string]any {
	adjuncts := map[string]any{}
	adjuncts["ambiguous"] = ambiguous
	adjuncts["ambiguous_count"] = len(ambiguous)
	if dryRun {
		adjuncts["dry_run"] = true
		adjuncts["would_remove"] = removed
		adjuncts["would_remove_count"] = len(removed)
		return adjuncts
	}
	adjuncts["removed"] = removed
	adjuncts["removed_count"] = len(removed)
	adjuncts["skipped"] = skipped
	adjuncts["skipped_count"] = len(skipped)
	adjuncts["failed"] = failed
	adjuncts["failed_count"] = len(failed)
	return adjuncts
}
