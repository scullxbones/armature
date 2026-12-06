package ports

import (
	"errors"
	"strconv"
	"strings"
)

// Version is a parsed Git X.Y.Z triple. Extra dotted segments after patch
// are ignored for comparison. A prerelease marker on the same X.Y.Z is
// strictly below the matching release.
type Version struct {
	Major      int
	Minor      int
	Patch      int
	PreRelease bool
}

// String renders X.Y.Z. Prereleases append "-pre".
func (v Version) String() string {
	s := strconv.Itoa(v.Major) + "." + strconv.Itoa(v.Minor) + "." + strconv.Itoa(v.Patch)
	if v.PreRelease {
		return s + "-pre"
	}
	return s
}

// AtLeast reports whether v is greater than or equal to want. A prerelease of
// the same X.Y.Z is below the release.
func (v Version) AtLeast(want Version) bool {
	if v.Major > want.Major {
		return true
	}
	if v.Major < want.Major {
		return false
	}
	if v.Minor > want.Minor {
		return true
	}
	if v.Minor < want.Minor {
		return false
	}
	if v.Patch > want.Patch {
		return true
	}
	if v.Patch < want.Patch {
		return false
	}
	if v.PreRelease && !want.PreRelease {
		return false
	}
	return true
}

// ParseGitVersionOutput parses `git --version` stdout.
func ParseGitVersionOutput(out string) (Version, error) {
	line := strings.TrimSpace(out)
	line, _, _ = strings.Cut(line, "\n")
	line = strings.TrimSpace(line)
	lower := strings.ToLower(line)
	const prefix = "git version "
	if !strings.HasPrefix(lower, prefix) {
		return Version{}, errors.New("unrecognized git --version output " + strconv.Quote(line))
	}
	rest := strings.TrimSpace(line[len(prefix):])
	rest, _, _ = strings.Cut(rest, " ")
	parts := strings.Split(rest, ".")
	if len(parts) < 2 {
		return Version{}, errors.New("unrecognized git version " + strconv.Quote(rest))
	}
	major, err := strconv.Atoi(parts[0])
	if err != nil {
		return Version{}, errors.New("unrecognized git version " + strconv.Quote(rest))
	}
	minor, err := strconv.Atoi(parts[1])
	if err != nil {
		return Version{}, errors.New("unrecognized git version " + strconv.Quote(rest))
	}
	patch := 0
	pre := false
	if len(parts) >= 3 {
		parsed, preRelease, patchErr := parsePatch(parts[2])
		if patchErr != nil {
			return Version{}, errors.New("unrecognized git version " + strconv.Quote(rest))
		}
		patch = parsed
		pre = preRelease
	}
	return Version{Major: major, Minor: minor, Patch: patch, PreRelease: pre}, nil
}

func parsePatch(patchPart string) (int, bool, error) {
	end := strings.IndexFunc(patchPart, func(r rune) bool {
		return r < '0' || r > '9'
	})
	if end < 0 {
		end = len(patchPart)
	}
	if end == 0 {
		return 0, false, errors.New("unrecognized git version patch")
	}
	patch, err := strconv.Atoi(patchPart[:end])
	if err != nil {
		return 0, false, err
	}
	return patch, end < len(patchPart), nil
}
