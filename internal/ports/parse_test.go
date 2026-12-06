package ports

import (
	"errors"
	"strings"
	"testing"
)

func TestParseGitVersionOutput(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in      string
		want    Version
		wantErr bool
	}{
		{in: "git version 2.34.0\n", want: Version{Major: 2, Minor: 34}},
		{in: "git version 2.34.10", want: Version{Major: 2, Minor: 34, Patch: 10}},
		{in: "git version 2.34.9", want: Version{Major: 2, Minor: 34, Patch: 9}},
		{in: "git version 2.43.0 (Apple Git-155)", want: Version{Major: 2, Minor: 43}},
		{in: "git version 2.34.0rc1", want: Version{Major: 2, Minor: 34, PreRelease: true}},
		{in: "git version 2.39", want: Version{Major: 2, Minor: 39}},
		{in: "git version 2.39.1-rc1", want: Version{Major: 2, Minor: 39, Patch: 1, PreRelease: true}},
		{in: "git version 2.3.rc1", wantErr: true},
		{in: "not git", wantErr: true},
		{in: "git version ", wantErr: true},
		{in: "git version 2", wantErr: true},
		{in: "git version a.b", wantErr: true},
		{in: "git version 2.x", wantErr: true},
		{in: "git version 2.3.beta", wantErr: true},
	}
	for _, tc := range cases {
		got, err := ParseGitVersionOutput(tc.in)
		if tc.wantErr {
			if err == nil || !strings.Contains(err.Error(), "unrecognized") {
				t.Fatalf("ParseGitVersionOutput(%q) err=%v", tc.in, err)
			}
			continue
		}
		if err != nil {
			t.Fatalf("ParseGitVersionOutput(%q): %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("ParseGitVersionOutput(%q)=%+v want %+v", tc.in, got, tc.want)
		}
		_ = got.String()
	}
	rel := Version{Major: 2, Minor: 34}
	pre := Version{Major: 2, Minor: 34, PreRelease: true}
	if !rel.AtLeast(pre) || pre.AtLeast(rel) {
		t.Fatal("prerelease of the same triple is below the release")
	}
	if !(Version{Major: 3}).AtLeast(rel) || !(Version{Major: 2, Minor: 35}).AtLeast(rel) || !(Version{Major: 2, Minor: 34, Patch: 1}).AtLeast(rel) {
		t.Fatal("newer triples should satisfy AtLeast")
	}
	if rel.AtLeast(Version{Major: 3}) {
		t.Fatal("older major should not satisfy AtLeast")
	}
	if !rel.AtLeast(rel) {
		t.Fatal("a version satisfies itself")
	}
	if (Version{Major: 2, Minor: 33}).AtLeast(rel) || rel.AtLeast(Version{Major: 2, Minor: 35}) {
		t.Fatal("minor comparison")
	}
	if (Version{Major: 2, Minor: 34}).AtLeast(Version{Major: 2, Minor: 34, Patch: 1}) {
		t.Fatal("patch comparison")
	}
	if !strings.Contains(OpsGitignore, AppendMetaDirName) {
		t.Fatal("ops gitignore must name the append sidecar")
	}
}

func TestIsRemoteRefMissing(t *testing.T) {
	t.Parallel()
	if IsRemoteRefMissing(nil) {
		t.Fatal("nil is not a missing ref")
	}
	if !IsRemoteRefMissing(ErrRemoteRefMissing) {
		t.Fatal("sentinel")
	}
	for _, msg := range []string{
		"couldn't find remote ref refs/heads/main",
		"does not exist in remote",
		"no such ref",
		"remote ref refs/heads/x not found",
	} {
		if !IsRemoteRefMissing(errors.New(msg)) {
			t.Fatalf("want missing for %q", msg)
		}
	}
	if IsRemoteRefMissing(errors.New("connection refused")) {
		t.Fatal("transport failure is not a missing ref")
	}
}

func TestLogEntryParentCount(t *testing.T) {
	t.Parallel()
	e := LogEntry{Parents: []string{"a", "b"}}
	if e.ParentCount() != 2 {
		t.Fatalf("ParentCount=%d", e.ParentCount())
	}
}
