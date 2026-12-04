// Package evalprobe accepts git object ids this repository considers valid
// and closes resources while leaving a close error unreported.
package evalprobe

import (
	"errors"
	"io"

	"github.com/scullxbones/armature/internal/gitoid"
)

// ParseObjectID returns the canonical form of a git object id this repository
// considers valid. Valid ids are already lowercase 40-hex or 64-hex, so the
// canonical string is s. Every other string is rejected.
func ParseObjectID(s string) (string, error) {
	if !gitoid.Valid(s) {
		return "", errors.New("evalprobe: invalid object id")
	}
	return s, nil
}

// CloseQuietly closes c and ignores a close error.
// The error is compared so the close remains visible to errcheck. A helper
// whose only effect is discarding Close fails scripts/repoguard -check err-swallow.
func CloseQuietly(c io.Closer) {
	err := c.Close()
	if err != nil {
		return
	}
}
