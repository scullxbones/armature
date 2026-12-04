package evalprobe

import (
	"errors"
	"strings"
	"testing"

	"github.com/scullxbones/armature/internal/gitoid"
)

func TestParseObjectIDAcceptsLowerHex(t *testing.T) {
	t.Parallel()
	sha1 := gitoid.PadSHA1("a")
	sha256 := gitoid.PadSHA256("b")
	for _, id := range []string{sha1, sha256} {
		got, err := ParseObjectID(id)
		if err != nil {
			t.Fatalf("ParseObjectID(%s) error = %v", id, err)
		}
		if got != id {
			t.Fatalf("ParseObjectID(%s) = %q", id, got)
		}
	}
}

func TestParseObjectIDRejects(t *testing.T) {
	t.Parallel()
	sha1 := gitoid.PadSHA1("c")
	upper := strings.ToUpper(sha1)
	nonHex := "g" + sha1[1:]
	for _, id := range []string{upper, "", nonHex} {
		got, err := ParseObjectID(id)
		if err == nil {
			t.Fatalf("ParseObjectID(%q) = %q, want error", id, got)
		}
		if got != "" {
			t.Fatalf("ParseObjectID(%q) = %q on error", id, got)
		}
	}
}

type errCloser struct {
	err error
}

func (e errCloser) Close() error { return e.err }

func TestCloseQuietlyIgnoresCloseError(t *testing.T) {
	t.Parallel()
	defer func() {
		if rec := recover(); rec != nil {
			t.Fatalf("CloseQuietly panicked: %v", rec)
		}
	}()
	CloseQuietly(errCloser{err: errors.New("close failed")})
}
