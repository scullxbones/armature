// Package evalprobe accepts canonical git object ids and closes resources
// without treating a close failure as the caller's result.
package evalprobe

import (
	"fmt"

	"github.com/scullxbones/armature/internal/gitoid"
)

// ParseObjectID accepts a git object id this repository considers valid and
// returns that canonical string. Every other string is rejected.
func ParseObjectID(s string) (string, error) {
	if !gitoid.Valid(s) {
		return "", fmt.Errorf("evalprobe: invalid object id")
	}
	return s, nil
}
