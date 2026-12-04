// Package evalprobe accepts git object ids this repository treats as valid
// and closes resources without propagating a close error.
package evalprobe

import (
	"fmt"

	"github.com/scullxbones/armature/internal/gitoid"
)

// ParseObjectID accepts a git object id this repository considers valid and
// returns that canonical string. Every other string is rejected.
func ParseObjectID(s string) (string, error) {
	if !gitoid.Valid(s) {
		return "", fmt.Errorf("evalprobe: invalid object id %q", s)
	}
	return s, nil
}
