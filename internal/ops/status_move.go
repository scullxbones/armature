package ops

// Status moves are the one table command guards consult. Replay does not
// consult it for which move happened; it only rejects a status that is not
// one of the seven known values (see KnownStatus).

type statusMove struct {
	command string
	from    string
	to      string
}

const (
	moveClaim      = "claim"
	moveTransition = "transition"
	moveReopen     = "reopen"
	moveMerged     = "merged"
	moveDoctor     = "doctor"
)

func buildStatusMoves() []statusMove {
	var out []statusMove
	for _, from := range []string{StatusOpen, StatusClaimed, StatusInProgress, StatusBlocked, StatusCancelled, StatusMerged} {
		out = append(out, statusMove{moveClaim, from, StatusClaimed})
	}
	for _, from := range []string{StatusDone, StatusBlocked, StatusClaimed, StatusCancelled, StatusMerged} {
		out = append(out, statusMove{moveReopen, from, StatusOpen})
	}
	out = append(out, statusMove{moveMerged, StatusDone, StatusMerged})
	out = append(out,
		statusMove{moveDoctor, StatusClaimed, StatusOpen},
		statusMove{moveDoctor, StatusInProgress, StatusBlocked},
	)
	for _, from := range knownStatusList() {
		for _, to := range []string{StatusOpen, StatusInProgress, StatusDone, StatusBlocked, StatusCancelled} {
			out = append(out, statusMove{moveTransition, from, to})
		}
	}
	return out
}

func knownStatusList() []string {
	return []string{
		StatusOpen, StatusClaimed, StatusInProgress,
		StatusDone, StatusMerged, StatusBlocked, StatusCancelled,
	}
}

// legacyInProgress is the underscore spelling written before the canonical
// hyphen form. Append-only history cannot be rewritten (ops-schema-compatibility
// grandfather). One recorded line is ops commit b20fa979,
// ops/936c1188-4116-403f-a5ca-5ed7d9c6bf2b.log, E2-001.
const legacyInProgress = "in_progress"

// ReplayStatus is the load-time status. The historical spelling in_progress
// becomes in-progress. Writers still reject that spelling. An empty or other
// unknown value is not a status.
func ReplayStatus(to string) (string, bool) {
	if to == legacyInProgress {
		return StatusInProgress, true
	}
	if !KnownStatus(to) {
		return "", false
	}
	return to, true
}

// KnownStatus reports whether status is one of the seven issue statuses.
// An empty string is not a known status. The legacy spelling in_progress is
// not a known write target; ReplayStatus accepts it on load.
func KnownStatus(status string) bool {
	for _, known := range knownStatusList() {
		if status == known {
			return true
		}
	}
	return false
}

// ClaimMove reports whether arm claim may take an issue currently in from.
func ClaimMove(from string) bool { return allows(moveClaim, from, StatusClaimed) }

// TransitionMove reports whether arm transition may move from to to.
func TransitionMove(from, to string) bool { return allows(moveTransition, from, to) }

// ReopenMove reports whether arm reopen may move from to open.
func ReopenMove(from string) bool { return allows(moveReopen, from, StatusOpen) }

// MergedMove reports whether arm merged may move from to merged.
func MergedMove(from string) bool { return allows(moveMerged, from, StatusMerged) }

// DoctorMove reports whether arm doctor --fix may move from to to.
func DoctorMove(from, to string) bool { return allows(moveDoctor, from, to) }

func allows(command, from, to string) bool {
	for _, move := range buildStatusMoves() {
		if move.command == command && move.from == from && move.to == to {
			return true
		}
	}
	return false
}
