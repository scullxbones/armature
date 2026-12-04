package evalprobe

import (
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/scullxbones/armature/internal/gitoid"
)

func TestParseObjectID(t *testing.T) {
	t.Parallel()

	sha1 := gitoid.PadSHA1("ab")
	sha256 := gitoid.PadSHA256("cd")
	for _, s := range []string{sha1, sha256} {
		got, err := ParseObjectID(s)
		if err != nil {
			t.Fatalf("ParseObjectID(%q) error: %v", s, err)
		}
		if got != s {
			t.Fatalf("ParseObjectID(%q) = %q", s, got)
		}
	}

	nonHex := strings.Repeat("a", gitoid.LenSHA1-1) + "g"
	rejected := []string{
		strings.ToUpper(sha1),
		strings.Repeat("A", gitoid.LenSHA256),
		"",
		nonHex,
	}
	for _, s := range rejected {
		got, err := ParseObjectID(s)
		if err == nil {
			t.Fatalf("ParseObjectID(%q) = %q, want error", s, got)
		}
		if got != "" {
			t.Fatalf("ParseObjectID(%q) returned %q with error", s, got)
		}
	}
}

type errCloser struct {
	err error
}

func (e errCloser) Close() error { return e.err }

func TestCloseQuietlyIgnoresCloseError(t *testing.T) {
	t.Parallel()
	var c io.Closer = errCloser{err: errors.New("close failed")}
	CloseQuietly(c)
}
