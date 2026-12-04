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

	upper := strings.ToUpper(sha1)
	if _, err := ParseObjectID(upper); err == nil {
		t.Fatalf("ParseObjectID(%q) accepted uppercase hex", upper)
	}
	if _, err := ParseObjectID(""); err == nil {
		t.Fatal("ParseObjectID accepted empty string")
	}

	bad := "z" + sha1[1:]
	if len(bad) != len(sha1) {
		t.Fatalf("non-hex fixture len = %d, want %d", len(bad), len(sha1))
	}
	if _, err := ParseObjectID(bad); err == nil {
		t.Fatalf("ParseObjectID(%q) accepted a non-hex character", bad)
	}
}

type errCloser struct{}

func (errCloser) Close() error { return errors.New("close failed") }

func TestCloseQuietlyIgnoresCloseError(t *testing.T) {
	t.Parallel()
	CloseQuietly(errCloser{})
}
