package evalprobe

import (
	"errors"
	"strings"
	"testing"

	"github.com/scullxbones/armature/internal/gitoid"
)

func TestParseObjectIDAcceptsLowerHex(t *testing.T) {
	t.Parallel()
	for _, s := range []string{
		strings.Repeat("a", gitoid.LenSHA1),
		strings.Repeat("b", gitoid.LenSHA256),
	} {
		got, err := ParseObjectID(s)
		if err != nil {
			t.Fatalf("ParseObjectID(%q) error = %v", s, err)
		}
		if got != s {
			t.Fatalf("ParseObjectID(%q) = %q", s, got)
		}
	}
}

func TestParseObjectIDRejectsInvalid(t *testing.T) {
	t.Parallel()
	nonHex := strings.Repeat("a", gitoid.LenSHA1-1) + "g"
	cases := []string{
		strings.ToUpper(strings.Repeat("c", gitoid.LenSHA1)),
		strings.ToUpper(strings.Repeat("d", gitoid.LenSHA256)),
		"",
		nonHex,
	}
	for _, s := range cases {
		got, err := ParseObjectID(s)
		if err == nil {
			t.Fatalf("ParseObjectID(%q) accepted invalid object id", s)
		}
		if got != "" {
			t.Fatalf("ParseObjectID(%q) = %q, want empty", s, got)
		}
	}
}

type errCloser struct {
	closed bool
}

func (c *errCloser) Close() error {
	c.closed = true
	return errors.New("close failed")
}

func TestCloseQuietlyIgnoresCloseError(t *testing.T) {
	t.Parallel()
	c := &errCloser{}
	defer func() {
		if recover() != nil {
			t.Fatal("CloseQuietly panicked when Close returned an error")
		}
	}()
	CloseQuietly(c)
	if !c.closed {
		t.Fatal("CloseQuietly did not call Close")
	}
}
