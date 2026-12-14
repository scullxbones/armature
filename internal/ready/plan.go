package ready

// QueueScreen names the effect the arm ready shell applies.
type QueueScreen int

const (
	// QueueExplainText prints one "id: reason" line per excluded open issue.
	QueueExplainText QueueScreen = iota
	// QueueExplainStructured prints those rows in the command envelope.
	QueueExplainStructured
	// QueueStructured prints the ready envelope. Waves is set when --waves was requested.
	QueueStructured
	// QueueInteractive runs the ready TUI. A selection is claimed by the shell.
	QueueInteractive
	// QueuePlain prints the human ready list, then expired claims.
	QueuePlain
)

// QueueRequest is the flag set and the screen facts for one arm ready invocation.
// Structured is the shell's "json, agent, or non-interactive" bit. Interactive is
// the TTY bit. Structured wins when both are set.
type QueueRequest struct {
	WorkerID    string
	Parent      string
	AssignedTo  string
	Explain     bool
	Waves       bool
	Structured  bool
	Interactive bool
}

// QueuePlan is the screen and the rows that screen prints.
// NotReady is set only for the explain screens. Waves is non-nil only when
// the structured screen was asked to partition waves.
type QueuePlan struct {
	Screen   QueueScreen
	Entries  []ReadyEntry
	Expired  []ExpiredClaimEntry
	Waves    [][]ReadyEntry
	NotReady map[string]string
}

// PlanQueue decides the arm ready screen and the rows it shows.
// queue is the ready-queue fact set. claims is the claim fact set, including
// AssignedWorker for the --assigned-to filter on expired claims. The two maps
// may have been stamped at different instants; this function does not read a clock.
func PlanQueue(queue, claims map[string]Facts, req QueueRequest) QueuePlan {
	if req.Explain {
		return QueuePlan{
			Screen:   queueScreen(req),
			NotReady: ExplainNotReady(queue),
		}
	}
	entries := ComputeReady(queue, req.WorkerID)
	expired := ExpiredClaims(claims)
	entries = FilterByAssignedTo(entries, req.AssignedTo)
	if req.AssignedTo != "" {
		expired = filterExpiredAssigned(expired, claims, req.AssignedTo)
	}
	if req.Parent != "" {
		entries, expired = narrowToParent(entries, expired, queue, req.Parent)
	}
	plan := QueuePlan{
		Screen:  queueScreen(req),
		Entries: entries,
		Expired: expired,
	}
	if plan.Screen == QueueStructured && req.Waves {
		plan.Waves = PartitionWaves(entries, queue)
	}
	return plan
}

func queueScreen(req QueueRequest) QueueScreen {
	if req.Explain {
		if req.Structured {
			return QueueExplainStructured
		}
		return QueueExplainText
	}
	if req.Structured {
		return QueueStructured
	}
	if req.Interactive {
		return QueueInteractive
	}
	return QueuePlain
}

// filterExpiredAssigned keeps expired claims whose issue is assigned to worker.
// The match is Facts.AssignedWorker. ClaimedBy is ignored. An issue missing
// from claims is dropped.
func filterExpiredAssigned(expired []ExpiredClaimEntry, claims map[string]Facts, worker string) []ExpiredClaimEntry {
	filtered := expired[:0]
	for _, e := range expired {
		if claims[e.Issue].AssignedWorker == worker {
			filtered = append(filtered, e)
		}
	}
	return filtered
}

func narrowToParent(entries []ReadyEntry, expired []ExpiredClaimEntry, queue map[string]Facts, parent string) ([]ReadyEntry, []ExpiredClaimEntry) {
	keep := CollectDescendants(parent, queue)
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
