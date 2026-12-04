package evalprobe

import (
	"strings"
	"testing"

	"github.com/scullxbones/armature/internal/gitoid"
)

func TestParseObjectID(t *testing.T) {
	t.Parallel()

	sha1 := gitoid.PadSHA1("ab")
	sha256 := gitoid.PadSHA256("cd")
	for _, id := range []string{sha1, sha256} {
		got, err := ParseObjectID(id)
		if err != nil {
			t.Fatalf("ParseObjectID(%q) unexpected error: %v", id, err)
		}
		if got != id {
			t.Fatalf("ParseObjectID(%q) = %q, want the canonical id", id, got)
		}
	}

	nonHex := strings.Repeat("a", gitoid.LenSHA1-1) + "g"
	rejects := []string{
		strings.ToUpper(sha1),
		strings.ToUpper(sha256),
		"",
		nonHex,
	}
	for _, s := range rejects {
		if _, err := ParseObjectID(s); err == nil {
			t.Fatalf("ParseObjectID(%q) accepted an invalid object id", s)
		}
	}
}
