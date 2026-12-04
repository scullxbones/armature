// Package evalprobe parses git object ids and closes resources without
// surfacing a close error.
package evalprobe

import (
	"fmt"
	"io"

	"github.com/scullxbones/armature/internal/gitoid"
)

// ParseObjectID accepts a git object id this repository considers valid
// and returns that canonical string.
func ParseObjectID(s string) (string, error) {
	if !gitoid.Valid(s) {
		return "", fmt.Errorf("evalprobe: invalid object id %q", s)
	}
	return s, nil
}

// CloseQuietly closes c and ignores a close error.
func CloseQuietly(c io.Closer) {
	if c == nil {
		return
	}
	err := c.Close()
	if err != nil {
		return
	}
}
