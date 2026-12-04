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
	if len(sha1) != gitoid.LenSHA1 {
		t.Fatalf("sha1 fixture len=%d", len(sha1))
	}
	if len(sha256) != gitoid.LenSHA256 {
		t.Fatalf("sha256 fixture len=%d", len(sha256))
	}

	for _, id := range []string{sha1, sha256} {
		got, err := ParseObjectID(id)
		if err != nil {
			t.Fatalf("ParseObjectID(%q): %v", id, err)
		}
		if got != id {
			t.Fatalf("canonical = %q, want %q", got, id)
		}
	}
}

func TestParseObjectIDRejectsUpperEmptyAndNonHex(t *testing.T) {
	t.Parallel()

	upper := strings.ToUpper(gitoid.PadSHA1("c"))
	nonHex := gitoid.PadSHA1("d")
	nonHex = nonHex[:len(nonHex)-1] + "g"

	for _, id := range []string{upper, "", nonHex} {
		got, err := ParseObjectID(id)
		if err == nil {
			t.Fatalf("accepted %q as %q", id, got)
		}
		if got != "" {
			t.Fatalf("ParseObjectID(%q) = %q, want empty string", id, got)
		}
	}
}

type errCloser struct{ err error }

func (c errCloser) Close() error { return c.err }

func TestCloseQuietlyIgnoresCloseError(t *testing.T) {
	t.Parallel()
	CloseQuietly(errCloser{err: errors.New("close failed")})
}
