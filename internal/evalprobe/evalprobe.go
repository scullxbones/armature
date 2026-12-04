// Package evalprobe accepts canonical git object ids and closes resources
// without treating a close error as fatal.
package evalprobe

import (
	"fmt"
	"io"

	"github.com/scullxbones/armature/internal/gitoid"
)

// ParseObjectID accepts a git object id this repository considers valid and
// returns that canonical string. Every other string is rejected.
func ParseObjectID(s string) (string, error) {
	if !gitoid.Valid(s) {
		return "", fmt.Errorf("invalid git object id %q", s)
	}
	return s, nil
}

// CloseQuietly closes c and ignores a close error. A nil closer is a no-op.
// The error value is observed so the close stays on the errcheck path.
func CloseQuietly(c io.Closer) {
	if c == nil {
		return
	}
	if err := c.Close(); err != nil {
		return
	}
}
