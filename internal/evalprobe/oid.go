// Package evalprobe parses git object ids and closes resources.
package evalprobe

import (
	"fmt"

	"github.com/scullxbones/armature/internal/gitoid"
)

// ParseObjectID accepts a git object id this repository considers valid and
// returns that canonical string.
func ParseObjectID(s string) (string, error) {
	if !gitoid.Valid(s) {
		return "", fmt.Errorf("invalid git object id %q", s)
	}
	return s, nil
}
