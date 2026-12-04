package evalprobe

import (
	"errors"
	"strings"
	"testing"

	"github.com/scullxbones/armature/internal/gitoid"
)

func TestParseObjectID_acceptsLowerHex(t *testing.T) {
	t.Parallel()

	sha1 := gitoid.PadSHA1("ab")
	sha256 := gitoid.PadSHA256("cd")
	if len(sha1) != gitoid.LenSHA1 || len(sha256) != gitoid.LenSHA256 {
		t.Fatalf("fixtures len sha1=%d sha256=%d", len(sha1), len(sha256))
	}
	for _, id := range []string{sha1, sha256} {
		got, err := ParseObjectID(id)
		if err != nil {
			t.Fatalf("ParseObjectID(%q) error = %v", id, err)
		}
		if got != id {
			t.Fatalf("ParseObjectID(%q) = %q, want the canonical string", id, got)
		}
	}
}

func TestParseObjectID_rejectsInvalid(t *testing.T) {
	t.Parallel()

	upper := strings.ToUpper(gitoid.PadSHA1("ef"))
	withNonHex := gitoid.PadSHA1("ef")
	withNonHex = withNonHex[:len(withNonHex)-1] + "g"
	if len(withNonHex) != gitoid.LenSHA1 {
		t.Fatalf("non-hex fixture len=%d", len(withNonHex))
	}

	for _, id := range []string{upper, "", withNonHex} {
		got, err := ParseObjectID(id)
		if err == nil {
			t.Fatalf("ParseObjectID(%q) = %q, want error", id, got)
		}
		if got != "" {
			t.Fatalf("ParseObjectID(%q) = %q, want empty string", id, got)
		}
	}
}

type errCloser struct {
	err    error
	closed bool
}

func (c *errCloser) Close() error {
	c.closed = true
	return c.err
}

func TestCloseQuietly_closeErrorDoesNotPanic(t *testing.T) {
	t.Parallel()

	c := &errCloser{err: errors.New("close failed")}
	defer func() {
		if rec := recover(); rec != nil {
			t.Fatalf("CloseQuietly panicked: %v", rec)
		}
	}()
	CloseQuietly(c)
	if !c.closed {
		t.Fatal("Close was not called")
	}
}
