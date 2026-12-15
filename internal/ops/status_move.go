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

var statusMoves = buildStatusMoves()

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

// KnownStatus reports whether status is one of the seven issue statuses.
// An empty string is not a known status.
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
	for _, move := range statusMoves {
		if move.command == command && move.from == from && move.to == to {
			return true
		}
	}
	return false
}
