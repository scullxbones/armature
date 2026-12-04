// Package evalprobe accepts canonical git object ids and closes resources
// without treating a close error as fatal.
package evalprobe

import (
	"fmt"

	"github.com/scullxbones/armature/internal/gitoid"
)

// ParseObjectID returns s when it is a canonical object id: lowercase hex of
// length gitoid.LenSHA1 or gitoid.LenSHA256. Every other string is rejected.
func ParseObjectID(s string) (string, error) {
	if !gitoid.Valid(s) {
		return "", fmt.Errorf("evalprobe: invalid object id")
	}
	return s, nil
}
