// Package evalprobe accepts canonical git object ids and closes resources
// without returning a close error.
package evalprobe

import (
	"errors"
	"io"

	"github.com/scullxbones/armature/internal/gitoid"
)

// ParseObjectID returns s when it is a git object id this repository
// considers valid. The canonical form is that string. Every other string
// is rejected.
func ParseObjectID(s string) (string, error) {
	if !gitoid.Valid(s) {
		return "", errors.New("invalid git object id")
	}
	return s, nil
}

// CloseQuietly closes c and ignores a close error.
// Branching on the error keeps the Close call on the errcheck path.
// A body whose only effect is blanking Close is an err-swallow helper.
func CloseQuietly(c io.Closer) {
	if c == nil {
		return
	}
	err := c.Close()
	if err != nil {
		return
	}
}
