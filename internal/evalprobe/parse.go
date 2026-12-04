// Package evalprobe accepts git object ids this repository treats as valid
// and closes resources without returning a close error.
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
		return "", fmt.Errorf("parse object id: %q is not a valid git object id", s)
	}
	return s, nil
}

// CloseQuietly closes c and ignores a close error. A nil closer is a no-op.
func CloseQuietly(c io.Closer) {
	if c == nil {
		return
	}
	err := c.Close()
	if err != nil {
		return
	}
}
