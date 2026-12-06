package ports

import (
	"errors"
	"strings"
)

// ErrRemoteRefMissing reports that origin was reachable but the requested
// branch or ref is not advertised.
var ErrRemoteRefMissing = errors.New("couldn't find remote ref")

// IsRemoteRefMissing reports whether err is an absent advertised remote ref
// rather than an unreachable origin or other fetch failure.
func IsRemoteRefMissing(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrRemoteRefMissing) {
		return true
	}
	return remoteRefMissingText(err.Error())
}

func remoteRefMissingText(s string) bool {
	lower := strings.ToLower(s)
	return strings.Contains(lower, "couldn't find remote ref") ||
		strings.Contains(lower, "does not exist in remote") ||
		strings.Contains(lower, "no such ref") ||
		(strings.Contains(lower, "remote ref") && strings.Contains(lower, "not found"))
}
