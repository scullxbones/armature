package ports

import (
	"errors"
	"strconv"
	"strings"
	"unicode"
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
	if v.Major != want.Major {
		return v.Major > want.Major
	}
	if v.Minor != want.Minor {
		return v.Minor > want.Minor
	}
	if v.Patch != want.Patch {
		return v.Patch > want.Patch
	}
	if v.PreRelease && !want.PreRelease {
		return false
	}
	return true
}

// ParseGitVersionOutput parses `git --version` stdout.
func ParseGitVersionOutput(out string) (Version, error) {
	line := strings.TrimSpace(out)
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = strings.TrimSpace(line[:i])
	}
	lower := strings.ToLower(line)
	const prefix = "git version "
	if !strings.HasPrefix(lower, prefix) {
		return Version{}, errors.New("unrecognized git --version output " + strconv.Quote(line))
	}
	rest := strings.TrimSpace(line[len(prefix):])
	if rest == "" {
		return Version{}, errors.New("unrecognized git --version output " + strconv.Quote(line))
	}
	if i := strings.IndexByte(rest, ' '); i >= 0 {
		rest = rest[:i]
	}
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
		patchPart := parts[2]
		digits := 0
		for digits < len(patchPart) && unicode.IsDigit(rune(patchPart[digits])) {
			digits++
		}
		if digits == 0 {
			return Version{}, errors.New("unrecognized git version " + strconv.Quote(rest))
		}
		patch, err = strconv.Atoi(patchPart[:digits])
		if err != nil {
			return Version{}, errors.New("unrecognized git version " + strconv.Quote(rest))
		}
		if digits < len(patchPart) {
			pre = true
		}
	}
	return Version{Major: major, Minor: minor, Patch: patch, PreRelease: pre}, nil
}
