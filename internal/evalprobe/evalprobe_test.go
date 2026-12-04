package evalprobe

import (
	"errors"
	"strings"
	"testing"

	"github.com/scullxbones/armature/internal/gitoid"
)

func TestParseObjectID_AcceptsLowerHex(t *testing.T) {
	t.Parallel()
	sha1 := gitoid.PadSHA1("a")
	sha256 := gitoid.PadSHA256("b")
	if len(sha1) != gitoid.LenSHA1 || !gitoid.Valid(sha1) {
		t.Fatalf("fixture sha1 = %q", sha1)
	}
	if len(sha256) != gitoid.LenSHA256 || !gitoid.Valid(sha256) {
		t.Fatalf("fixture sha256 = %q", sha256)
	}
	for _, want := range []string{sha1, sha256} {
		got, err := ParseObjectID(want)
		if err != nil {
			t.Fatalf("ParseObjectID(%q) error = %v", want, err)
		}
		if got != want {
			t.Fatalf("ParseObjectID(%q) = %q", want, got)
		}
	}
}

func TestParseObjectID_RejectsUpperEmptyAndNonHex(t *testing.T) {
	t.Parallel()
	sha1 := gitoid.PadSHA1("c")
	upper := strings.ToUpper(sha1)
	nonHex := sha1[:gitoid.LenSHA1-1] + "g"
	if gitoid.Valid(upper) || gitoid.Valid(nonHex) {
		t.Fatalf("rejection fixtures must be invalid: upper=%q nonHex=%q", upper, nonHex)
	}
	if len(nonHex) != gitoid.LenSHA1 {
		t.Fatalf("non-hex fixture len = %d", len(nonHex))
	}
	for _, bad := range []string{upper, "", nonHex} {
		got, err := ParseObjectID(bad)
		if err == nil {
			t.Fatalf("ParseObjectID(%q) = %q, want error", bad, got)
		}
		if got != "" {
			t.Fatalf("ParseObjectID(%q) = %q, want empty", bad, got)
		}
	}
}

type errCloser struct{}

func (errCloser) Close() error { return errors.New("close failed") }

func TestCloseQuietly_CloseErrorDoesNotPanic(t *testing.T) {
	t.Parallel()
	CloseQuietly(errCloser{})
}
