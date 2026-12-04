package evalprobe

import (
	"errors"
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
			t.Fatalf("ParseObjectID(%q) error = %v", id, err)
		}
		if got != id {
			t.Fatalf("ParseObjectID(%q) = %q", id, got)
		}
	}

	nonHex := sha1[:len(sha1)-1] + "g"
	rejected := []string{
		strings.ToUpper(sha1),
		strings.ToUpper(sha256),
		"",
		nonHex,
	}
	for _, id := range rejected {
		got, err := ParseObjectID(id)
		if err == nil {
			t.Fatalf("ParseObjectID(%q) = %q, want error", id, got)
		}
		if got != "" {
			t.Fatalf("ParseObjectID(%q) = %q, want empty", id, got)
		}
	}
}

type errCloser struct {
	err error
}

func (c errCloser) Close() error { return c.err }

func TestCloseQuietlyIgnoresCloseError(t *testing.T) {
	t.Parallel()
	CloseQuietly(errCloser{err: errors.New("close failed")})
	CloseQuietly(errCloser{})
	CloseQuietly(nil)
}
