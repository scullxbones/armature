package ready

// QueueScreen names the effect the arm ready shell applies.
type QueueScreen int

const (
	// QueueExplainText prints one "id: reason" line per excluded open issue.
	QueueExplainText QueueScreen = iota
	// QueueExplainStructured prints those rows in the command envelope.
	QueueExplainStructured
	// QueueStructured prints the ready envelope. The wave rows are non-nil when --waves was requested.
	QueueStructured
	// QueueInteractive runs the ready TUI. A selection is claimed by the shell.
	QueueInteractive
	// QueuePlain prints the human ready list, then expired claims.
	QueuePlain
)

// PlanQueue decides one arm ready screen and the rows that screen shows.
// queue is the ready-queue fact set. claims is the claim fact set, including
// the assignee used by --assigned-to on expired claims. The two maps may have
// been stamped at different instants; this function does not read a clock.
// explain, waves, structured, and interactive are the shell's flags and TTY bit.
// Structured wins when both structured and interactive are set. waves applies
// only on the structured screen.
func PlanQueue(
	queue, claims map[string]Facts,
	workerID, parent, assignedTo string,
	explain, waves, structured, interactive bool,
) (QueueScreen, []ReadyEntry, []ExpiredClaimEntry, [][]ReadyEntry, map[string]string) {
	if explain {
		return queueScreen(explain, structured, interactive), nil, nil, nil, explainNotReady(queue)
	}
	entries := computeReady(queue, workerID)
	expired := expiredClaims(claims)
	entries = filterByAssignedTo(entries, assignedTo)
	if assignedTo != "" {
		expired = filterExpiredAssigned(expired, claims, assignedTo)
	}
	if parent != "" {
		entries, expired = narrowToParent(entries, expired, queue, parent)
	}
	screen := queueScreen(explain, structured, interactive)
	var waveRows [][]ReadyEntry
	if screen == QueueStructured && waves {
		waveRows = partitionWaves(entries, queue)
	}
	return screen, entries, expired, waveRows, nil
}

func queueScreen(explain, structured, interactive bool) QueueScreen {
	if explain {
		if structured {
			return QueueExplainStructured
		}
		return QueueExplainText
	}
	if structured {
		return QueueStructured
	}
	if interactive {
		return QueueInteractive
	}
	return QueuePlain
}

// filterExpiredAssigned keeps expired claims whose issue is assigned to worker.
// The match is the assignee on Facts. ClaimedBy is ignored. An issue missing
// from claims is dropped.
func filterExpiredAssigned(expired []ExpiredClaimEntry, claims map[string]Facts, worker string) []ExpiredClaimEntry {
	filtered := expired[:0]
	for _, e := range expired {
		if claims[e.Issue].assignedWorker == worker {
			filtered = append(filtered, e)
		}
	}
	return filtered
}

func narrowToParent(entries []ReadyEntry, expired []ExpiredClaimEntry, queue map[string]Facts, parent string) ([]ReadyEntry, []ExpiredClaimEntry) {
	keep := collectDescendants(parent, queue)
	return keepReady(entries, keep), keepExpired(expired, keep)
}

func keepReady(entries []ReadyEntry, keep map[string]bool) []ReadyEntry {
	filtered := entries[:0]
	for _, e := range entries {
		if keep[e.Issue] {
			filtered = append(filtered, e)
		}
	}
	return filtered
}

func keepExpired(expired []ExpiredClaimEntry, keep map[string]bool) []ExpiredClaimEntry {
	filtered := expired[:0]
	for _, e := range expired {
		if keep[e.Issue] {
			filtered = append(filtered, e)
		}
	}
	return filtered
}
