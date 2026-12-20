package gitlocal

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scullxbones/armature/internal/gitoid"
	"github.com/scullxbones/armature/internal/gitparse"
	"github.com/scullxbones/armature/internal/ports"
)

type fakeGit struct {
	out         map[string][]byte
	outErr      map[string]error
	combined    map[string][]byte
	combinedErr map[string]error
	runErr      map[string]error
	stdinOut    []byte
	stdinErr    error
	startProc   Proc
	startErr    error
}

func key(args []string) string { return strings.Join(args, "\x00") }

func (f *fakeGit) Output(args ...string) ([]byte, error) {
	k := key(args)
	if err, ok := f.outErr[k]; ok {
		return nil, err
	}
	if out, ok := f.out[k]; ok {
		return out, nil
	}
	return nil, fmt.Errorf("unexpected output %q", args)
}

func (f *fakeGit) CombinedOutput(args ...string) ([]byte, error) {
	k := key(args)
	if err, ok := f.combinedErr[k]; ok {
		return f.combined[k], err
	}
	if out, ok := f.combined[k]; ok {
		return out, nil
	}
	return nil, fmt.Errorf("unexpected combined %q", args)
}

func (f *fakeGit) Run(args ...string) error {
	if err, ok := f.runErr[key(args)]; ok {
		return err
	}
	return nil
}

func (f *fakeGit) OutputStdin(_ io.Reader, args ...string) ([]byte, error) {
	if f.stdinErr != nil {
		return nil, f.stdinErr
	}
	if f.stdinOut != nil {
		return f.stdinOut, nil
	}
	return nil, fmt.Errorf("unexpected stdin %q", args)
}

func (f *fakeGit) Start(args ...string) (Proc, error) {
	if f.startErr != nil {
		return nil, f.startErr
	}
	if f.startProc != nil {
		return f.startProc, nil
	}
	return nil, fmt.Errorf("unexpected start %q", args)
}

func exitStatus(t *testing.T, code int) error {
	t.Helper()
	cmd := exec.CommandContext(context.Background(), "sh", "-c", fmt.Sprintf("exit %d", code))
	err := cmd.Run()
	if err == nil {
		t.Fatalf("exit %d succeeded", code)
	}
	return err
}

func walkArgs(rev string) []string {
	return append(commitWalkConfigPins(),
		"log", "-z", "--reverse", "--diff-merges=separate", "--root", "--name-only",
		"--format="+gitparse.WalkFormat, rev)
}

func setOut(f *fakeGit, out []byte, args ...string) {
	if f.out == nil {
		f.out = map[string][]byte{}
	}
	f.out[key(args)] = out
}

func setOutErr(f *fakeGit, err error, args ...string) {
	if f.outErr == nil {
		f.outErr = map[string]error{}
	}
	f.outErr[key(args)] = err
}

func TestLocalReadsAndWrites(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o750); err != nil {
		t.Fatal(err)
	}
	sha := gitoid.PadSHA1("a")
	parent := gitoid.PadSHA1("b")
	logLine := sha + "\x00subj\x00a@b\x00date\x00\n"
	f := &fakeGit{
		combined: map[string][]byte{
			key([]string{"config", "--local", "k", "v"}):       nil,
			key([]string{"config", "--worktree", "wk", "wv"}):  nil,
			key([]string{"config", "--local", "--unset", "k"}): nil,
			key([]string{"update-ref", "refs/x", sha}):         nil,
			key([]string{"update-ref", "-d", "refs/x"}):        nil,
		},
		stdinOut: []byte(sha + " 123\n"),
	}
	setOut(f, []byte("main\n"), "rev-parse", "--abbrev-ref", "HEAD")
	setOut(f, []byte(sha+"\n"), "merge-base", "a", "b")
	setOut(f, []byte(" M file.go\n"), "status", "--porcelain", "--ignored")
	setOut(f, []byte("v\n"), "config", "--local", "k")
	setOut(f, []byte("wv\n"), "config", "--worktree", "--get", "wk")
	setOut(f, []byte(".git\n"), "rev-parse", "--git-common-dir")
	setOut(f, []byte("3\n"), "rev-list", "--count", "HEAD")
	setOut(f, []byte(logLine), "log", "a..b", "--format="+gitparse.LogPretty, "--")
	setOut(f, []byte("a.go\nb.go\n"), "ls-tree", "-r", "--name-only", sha)
	setOut(f, []byte("body"), "show", sha+":a.go")
	setOut(f, []byte(sha+"\n"), "rev-parse", "HEAD")
	setOut(f, []byte("M\x00a.go\x00"), "diff", "--name-status", "-M", "-z", "a", "b")
	setOut(f, []byte(sha+"\n"), "rev-parse", "--verify", "HEAD^{object}")
	setOut(f, []byte("a.go\x00"), "diff", "--name-only", "-z", "a...b", "--")
	setOut(f, []byte(sha+"\n"), "rev-list", "--reverse", "HEAD")
	setOut(f, []byte("11\n"), "log", "--format=%ct", "HEAD")
	setOut(f, []byte(parent+"\n"), "rev-parse", "--verify", sha+"^")
	setOut(f, []byte(sha+"\n"), "rev-list", "--first-parent", "--reverse", "a..b")
	setOut(f, []byte("diff"), "diff", "--no-ext-diff", "--no-color", "--no-renames", "a", "b", "--")
	setOut(f, []byte("a.go\x00"), "diff", "--name-only", "--no-renames", "-z", "a", "b", "--")
	setOut(f, []byte("100644 blob "+sha+"\ta.go\x00"), "ls-tree", "-z", "HEAD", "--", "a.go")
	setOut(f, []byte("pdiff"), "diff", "--no-ext-diff", "--no-color", "--no-renames", parent, sha, "--")
	setOut(f, []byte(sha+"\n"), "rev-parse", "--verify", "refs/x^{object}")
	setOut(f, []byte(sha+"\t11\t"+parent+"\x00\nfile.go\x00\x00"), walkArgs("HEAD")...)

	r := Open(dir, f)
	if got, err := r.CurrentBranch(); err != nil || got != "main" {
		t.Fatalf("branch %q %v", got, err)
	}
	if got, err := r.MergeBase("a", "b"); err != nil || got != sha {
		t.Fatalf("merge-base %q %v", got, err)
	}
	dirty, err := r.DirtyEntries()
	if err != nil || len(dirty) != 1 || dirty[0].Path != "file.go" {
		t.Fatalf("dirty %+v %v", dirty, err)
	}
	if err := r.SetGitConfig("k", "v"); err != nil {
		t.Fatal(err)
	}
	if err := r.SetGitConfigWorktree("wk", "wv"); err != nil {
		t.Fatal(err)
	}
	if got, err := r.ReadGitConfig("k"); err != nil || got != "v" {
		t.Fatalf("config %q %v", got, err)
	}
	if got, err := r.ReadGitConfigWorktree("wk"); err != nil || got != "wv" {
		t.Fatalf("wt %q %v", got, err)
	}
	if err := r.UnsetGitConfig("k"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.CommonGitDir(); err != nil {
		t.Fatal(err)
	}
	if n, err := r.RevListCount("HEAD"); err != nil || n != 3 {
		t.Fatalf("count %d %v", n, err)
	}
	logs, err := r.LogRange("a", "b")
	if err != nil || len(logs) != 1 || logs[0].Subject != "subj" {
		t.Fatalf("log %+v %v", logs, err)
	}
	files, err := r.ListFilesAtCommit(sha)
	if err != nil || len(files) != 2 {
		t.Fatalf("files %v %v", files, err)
	}
	body, err := r.ShowFileAtCommit(sha, "a.go")
	if err != nil || string(body) != "body" {
		t.Fatalf("show %q %v", body, err)
	}
	if !r.BlobExists(sha, "a.go") {
		t.Fatal("blob exists")
	}
	if got, err := r.HeadSHA(); err != nil || got != sha {
		t.Fatalf("head %q %v", got, err)
	}
	status, err := r.DiffNameStatusRange("a", "b")
	if err != nil || len(status) != 1 || status[0].Path != "a.go" {
		t.Fatalf("status %+v %v", status, err)
	}
	if got, err := r.ResolveRevision("HEAD"); err != nil || got != sha {
		t.Fatalf("resolve %q %v", got, err)
	}
	names, err := r.DiffNameOnlyRange("a", "b")
	if err != nil || len(names) != 1 {
		t.Fatalf("names %v %v", names, err)
	}
	revs, err := r.RevListReverse("HEAD")
	if err != nil || len(revs) != 1 {
		t.Fatalf("revs %v %v", revs, err)
	}
	unix, err := r.CommitterUnixRange("HEAD")
	if err != nil || len(unix) != 1 || unix[0] != 11 {
		t.Fatalf("unix %v %v", unix, err)
	}
	walk, err := r.CommitWalkReverse("HEAD")
	if err != nil || len(walk) != 1 || walk[0].SHA != sha {
		t.Fatalf("walk %+v %v", walk, err)
	}
	ok, err := r.IsAncestor("a", "b")
	if err != nil || !ok {
		t.Fatalf("ancestor %v %v", ok, err)
	}
	gotParent, hasParent, err := r.FirstParent(sha)
	if err != nil || !hasParent || gotParent != parent {
		t.Fatalf("parent %q %v %v", gotParent, hasParent, err)
	}
	if err := r.UpdateRef("refs/x", sha); err != nil {
		t.Fatal(err)
	}
	if err := r.DeleteRef("refs/x"); err != nil {
		t.Fatal(err)
	}
	after, err := r.FirstParentAfter("a", "b")
	if err != nil || len(after) != 1 {
		t.Fatalf("after %v %v", after, err)
	}
	diff, err := r.DiffTwoDot("a", "b")
	if err != nil || diff != "diff" {
		t.Fatalf("diff %q %v", diff, err)
	}
	two, err := r.DiffNameOnlyTwoDot("a", "b")
	if err != nil || len(two) != 1 {
		t.Fatalf("two %v %v", two, err)
	}
	id, err := r.StablePatchID("diff")
	if err != nil || id != sha {
		t.Fatalf("patch %q %v", id, err)
	}
	gotDiff, err := r.CommitDiff(sha)
	if err != nil || gotDiff != "pdiff" {
		t.Fatalf("commit diff %q %v", gotDiff, err)
	}
	mode, oid, err := r.TreeEntry("HEAD", "a.go")
	if err != nil || mode != "100644" || oid != sha {
		t.Fatalf("tree %s %s %v", mode, oid, err)
	}
}

func TestLocalErrorPaths(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	f := &fakeGit{
		combinedErr: map[string]error{
			key([]string{"config", "--local", "k", "v"}):       boom,
			key([]string{"config", "--worktree", "wk", "wv"}):  boom,
			key([]string{"config", "--local", "--unset", "k"}): boom,
			key([]string{"update-ref", "refs/x", "sha"}):       boom,
		},
		combined: map[string][]byte{
			key([]string{"config", "--local", "k", "v"}):       []byte("boom"),
			key([]string{"config", "--worktree", "wk", "wv"}):  []byte("boom"),
			key([]string{"config", "--local", "--unset", "k"}): []byte("boom"),
			key([]string{"update-ref", "refs/x", "sha"}):       []byte("boom"),
		},
		runErr: map[string]error{
			key([]string{"cat-file", "-e", "sha:missing"}):         boom,
			key([]string{"merge-base", "--is-ancestor", "a", "b"}): boom,
		},
		stdinErr: boom,
	}
	setOutErr(f, boom, "rev-parse", "--abbrev-ref", "HEAD")
	setOutErr(f, boom, "merge-base", "a", "b")
	setOutErr(f, boom, "status", "--porcelain", "--ignored")
	setOutErr(f, boom, "config", "--local", "k")
	setOutErr(f, boom, "config", "--worktree", "--get", "wk")
	setOutErr(f, boom, "rev-parse", "--git-common-dir")
	setOutErr(f, boom, "rev-list", "--count", "HEAD")
	setOutErr(f, boom, "log", "a..b", "--format="+gitparse.LogPretty, "--")
	setOutErr(f, boom, "ls-tree", "-r", "--name-only", "sha")
	setOutErr(f, boom, "show", "sha:a.go")
	setOutErr(f, boom, "rev-parse", "HEAD")
	setOutErr(f, boom, "diff", "--name-status", "-M", "-z", "a", "b")
	setOutErr(f, boom, "rev-parse", "--verify", "HEAD^{object}")
	setOutErr(f, boom, "diff", "--name-only", "-z", "a...b", "--")
	setOutErr(f, boom, "rev-list", "--reverse", "HEAD")
	setOutErr(f, boom, "log", "--format=%ct", "HEAD")
	setOutErr(f, boom, "rev-parse", "--verify", "sha^")
	setOutErr(f, boom, "rev-list", "--first-parent", "--reverse", "a..b")
	setOutErr(f, boom, "diff", "--no-ext-diff", "--no-color", "--no-renames", "a", "b", "--")
	setOutErr(f, boom, "diff", "--name-only", "--no-renames", "-z", "a", "b", "--")
	setOutErr(f, boom, "ls-tree", "-z", "HEAD", "--", "a.go")
	setOutErr(f, boom, walkArgs("HEAD")...)

	r := Open(t.TempDir(), f)
	checks := []func() error{
		func() error { _, err := r.CurrentBranch(); return err },
		func() error { _, err := r.MergeBase("a", "b"); return err },
		func() error { _, err := r.DirtyEntries(); return err },
		func() error { return r.SetGitConfig("k", "v") },
		func() error { return r.SetGitConfigWorktree("wk", "wv") },
		func() error { _, err := r.ReadGitConfig("k"); return err },
		func() error { _, err := r.ReadGitConfigWorktree("wk"); return err },
		func() error { return r.UnsetGitConfig("k") },
		func() error { _, err := r.CommonGitDir(); return err },
		func() error { _, err := r.RevListCount("HEAD"); return err },
		func() error { _, err := r.LogRange("a", "b"); return err },
		func() error { _, err := r.ListFilesAtCommit("sha"); return err },
		func() error { _, err := r.ShowFileAtCommit("sha", "a.go"); return err },
		func() error { _, err := r.HeadSHA(); return err },
		func() error { _, err := r.DiffNameStatusRange("a", "b"); return err },
		func() error { _, err := r.ResolveRevision("HEAD"); return err },
		func() error { _, err := r.DiffNameOnlyRange("a", "b"); return err },
		func() error { _, err := r.RevListReverse("HEAD"); return err },
		func() error { _, err := r.CommitterUnixRange("HEAD"); return err },
		func() error { _, err := r.CommitWalkReverse("HEAD"); return err },
		func() error { _, err := r.IsAncestor("a", "b"); return err },
		func() error { _, _, err := r.FirstParent("sha"); return err },
		func() error { return r.UpdateRef("refs/x", "sha") },
		func() error { _, err := r.FirstParentAfter("a", "b"); return err },
		func() error { _, err := r.DiffTwoDot("a", "b"); return err },
		func() error { _, err := r.DiffNameOnlyTwoDot("a", "b"); return err },
		func() error { _, err := r.StablePatchID("diff"); return err },
		func() error { _, err := r.CommitDiff("sha"); return err },
		func() error { _, _, err := r.TreeEntry("HEAD", "a.go"); return err },
	}
	for i, check := range checks {
		if err := check(); err == nil {
			t.Fatalf("call %d succeeded", i)
		}
	}
	if r.BlobExists("sha", "missing") {
		t.Fatal("missing blob reported present")
	}
	if _, err := r.CommitterUnixRange("  "); err == nil {
		t.Fatal("empty range")
	}
	if _, err := r.CommitWalkReverse(" "); err == nil {
		t.Fatal("empty walk rev")
	}
	if id, err := r.StablePatchID("  "); err != nil || id != "" {
		t.Fatalf("empty patch %q %v", id, err)
	}
}

func TestUnsetAndAncestorExitCodes(t *testing.T) {
	t.Parallel()
	f := &fakeGit{
		combinedErr: map[string]error{
			key([]string{"config", "--local", "--unset", "missing"}): exitStatus(t, 5),
			key([]string{"config", "--local", "--unset", "bad"}):     exitStatus(t, 1),
			key([]string{"update-ref", "-d", "refs/x"}):              errors.New("locked"),
		},
		combined: map[string][]byte{
			key([]string{"config", "--local", "--unset", "bad"}): []byte("nope"),
			key([]string{"update-ref", "-d", "refs/x"}):          []byte("locked"),
		},
		runErr: map[string]error{
			key([]string{"merge-base", "--is-ancestor", "a", "b"}): exitStatus(t, 1),
			key([]string{"merge-base", "--is-ancestor", "a", "c"}): exitStatus(t, 128),
		},
		outErr: map[string]error{
			key([]string{"rev-parse", "--verify", "root^"}):         exitStatus(t, 128),
			key([]string{"rev-parse", "--verify", "gone^{object}"}): errors.New("missing"),
		},
		out: map[string][]byte{
			key([]string{"rev-parse", "--verify", "empty^"}):          []byte("\n"),
			key([]string{"rev-list", "--count", "HEAD"}):              []byte("nope\n"),
			key([]string{"rev-parse", "--verify", "refs/x^{object}"}): []byte("abc\n"),
		},
		stdinOut: []byte("\n"),
	}
	r := Open(t.TempDir(), f)
	if err := r.UnsetGitConfig("missing"); err != nil {
		t.Fatal(err)
	}
	if err := r.UnsetGitConfig("bad"); err == nil {
		t.Fatal("unset exit 1")
	}
	ok, err := r.IsAncestor("a", "b")
	if err != nil || ok {
		t.Fatalf("not ancestor %v %v", ok, err)
	}
	if _, err := r.IsAncestor("a", "c"); err == nil {
		t.Fatal("ancestor exit 128")
	}
	parent, has, err := r.FirstParent("root")
	if err != nil || has || parent != "" {
		t.Fatalf("root parent %q %v %v", parent, has, err)
	}
	parent, has, err = r.FirstParent("empty")
	if err != nil || has || parent != "" {
		t.Fatalf("empty parent %q %v %v", parent, has, err)
	}
	if _, err := r.CommitDiff("root"); err == nil {
		t.Fatal("root commit diff")
	}
	if _, err := r.RevListCount("HEAD"); err == nil {
		t.Fatal("bad count")
	}
	if err := r.DeleteRef("gone"); err != nil {
		t.Fatal(err)
	}
	if err := r.DeleteRef("refs/x"); err == nil {
		t.Fatal("delete locked")
	}
	if id, err := r.StablePatchID("diff"); err != nil || id != "" {
		t.Fatalf("blank patch-id %q %v", id, err)
	}
}

func TestCommitWalkParseError(t *testing.T) {
	t.Parallel()
	f := &fakeGit{out: map[string][]byte{key(walkArgs("HEAD")): []byte("not-a-header\x00")}}
	if _, err := Open(t.TempDir(), f).CommitWalkReverse("HEAD"); err == nil {
		t.Fatal("parse error")
	}
}

func TestCommonGitDirEmpty(t *testing.T) {
	t.Parallel()
	f := &fakeGit{out: map[string][]byte{
		key([]string{"rev-parse", "--git-common-dir"}): []byte("\n"),
	}}
	if _, err := Open(t.TempDir(), f).CommonGitDir(); err == nil {
		t.Fatal("empty common dir")
	}
}

type stubProc struct {
	stdinErr  error
	stdoutErr error
	startErr  error
	waitErr   error
	stdout    io.ReadCloser
	stdin     io.WriteCloser
}

func (p *stubProc) StdinPipe() (io.WriteCloser, error) {
	if p.stdinErr != nil {
		return nil, p.stdinErr
	}
	if p.stdin != nil {
		return p.stdin, nil
	}
	r, w := io.Pipe()
	go func() {
		if _, err := io.Copy(io.Discard, r); err != nil {
			return
		}
	}()
	return w, nil
}

func (p *stubProc) StdoutPipe() (io.ReadCloser, error) {
	if p.stdoutErr != nil {
		return nil, p.stdoutErr
	}
	return p.stdout, nil
}

func (p *stubProc) Start() error { return p.startErr }
func (p *stubProc) Wait() error  { return p.waitErr }

type closeFailWriter struct {
	io.WriteCloser
	err error
}

func (w closeFailWriter) Close() error {
	if err := w.WriteCloser.Close(); err != nil {
		return errors.Join(w.err, err)
	}
	return w.err
}

func TestFilesBatchSession(t *testing.T) {
	t.Parallel()
	oid := gitoid.PadSHA1("c")
	payload := "hello"
	raw := oid + " blob 5\n" + payload + "\nHEAD:missing missing\n"
	f := &fakeGit{startProc: &stubProc{stdout: io.NopCloser(strings.NewReader(raw))}}
	batch, err := Open(t.TempDir(), f).BeginFilesBatch()
	if err != nil {
		t.Fatal(err)
	}
	got, err := batch.Read(ports.BlobRef{Rev: "HEAD", Path: "note.txt"})
	if err != nil || !got.OK || string(got.Content) != payload {
		t.Fatalf("read %+v %v", got, err)
	}
	miss, err := batch.Read(ports.BlobRef{Rev: "HEAD", Path: "missing"})
	if err != nil || miss.OK {
		t.Fatalf("missing %+v %v", miss, err)
	}
	if err := batch.Close(); err != nil {
		t.Fatal(err)
	}
	if err := batch.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := batch.Read(ports.BlobRef{Rev: "HEAD", Path: "note.txt"}); err == nil {
		t.Fatal("read after close")
	}
	var nilBatch *filesBatch
	if err := nilBatch.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := nilBatch.Read(ports.BlobRef{}); err == nil {
		t.Fatal("nil read")
	}
}

func TestFilesBatchStartFailures(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	r := Open(t.TempDir(), &fakeGit{startErr: boom})
	if _, err := r.BeginFilesBatch(); err == nil {
		t.Fatal("runner start")
	}
	r = Open(t.TempDir(), &fakeGit{startProc: &stubProc{stdinErr: boom}})
	if _, err := r.BeginFilesBatch(); err == nil {
		t.Fatal("stdin pipe")
	}
	r = Open(t.TempDir(), &fakeGit{startProc: &stubProc{stdoutErr: boom}})
	if _, err := r.BeginFilesBatch(); err == nil {
		t.Fatal("stdout pipe")
	}
	r = Open(t.TempDir(), &fakeGit{startProc: &stubProc{startErr: boom, stdout: io.NopCloser(strings.NewReader(""))}})
	if _, err := r.BeginFilesBatch(); err == nil {
		t.Fatal("proc start")
	}
	r = Open(t.TempDir(), &fakeGit{startProc: &stubProc{
		stdout:  io.NopCloser(strings.NewReader("")),
		waitErr: boom,
	}})
	batch, err := r.BeginFilesBatch()
	if err != nil {
		t.Fatal(err)
	}
	if err := batch.Close(); err == nil {
		t.Fatal("wait")
	}
}

func TestFilesBatchStdinCloseErrors(t *testing.T) {
	t.Parallel()
	boom := errors.New("close boom")
	pr, pw := io.Pipe()
	t.Cleanup(func() {
		if err := pr.Close(); err != nil {
			t.Errorf("pipe reader close: %v", err)
		}
	})
	r := Open(t.TempDir(), &fakeGit{startProc: &stubProc{
		stdoutErr: errors.New("stdout boom"),
		stdin:     closeFailWriter{WriteCloser: pw, err: boom},
	}})
	if _, err := r.BeginFilesBatch(); err == nil || !errors.Is(err, boom) {
		t.Fatalf("stdout abort close: %v", err)
	}

	pr2, pw2 := io.Pipe()
	t.Cleanup(func() {
		if err := pr2.Close(); err != nil {
			t.Errorf("pipe reader close: %v", err)
		}
	})
	r = Open(t.TempDir(), &fakeGit{startProc: &stubProc{
		startErr: errors.New("start boom"),
		stdout:   io.NopCloser(strings.NewReader("")),
		stdin:    closeFailWriter{WriteCloser: pw2, err: boom},
	}})
	if _, err := r.BeginFilesBatch(); err == nil || !errors.Is(err, boom) {
		t.Fatalf("start abort close: %v", err)
	}

	pr3, pw3 := io.Pipe()
	t.Cleanup(func() {
		if err := pr3.Close(); err != nil {
			t.Errorf("pipe reader close: %v", err)
		}
	})
	r = Open(t.TempDir(), &fakeGit{startProc: &stubProc{
		stdout: io.NopCloser(strings.NewReader("")),
		stdin:  closeFailWriter{WriteCloser: pw3, err: boom},
	}})
	batch, err := r.BeginFilesBatch()
	if err != nil {
		t.Fatal(err)
	}
	if err := batch.Close(); !errors.Is(err, boom) {
		t.Fatalf("session close: %v", err)
	}
}

func TestCatFileBatchItemErrors(t *testing.T) {
	t.Parallel()
	cases := []string{
		"short\n",
		"zzzz blob 1\nx\n",
		gitoid.PadSHA1("d") + " blob nope\n",
		gitoid.PadSHA1("d") + " blob -1\n",
		gitoid.PadSHA1("d") + " blob 4\nab",
		gitoid.PadSHA1("d") + " blob 2\nhi",
	}
	for _, raw := range cases {
		if _, err := readCatFileBatchItem(bufio.NewReader(strings.NewReader(raw))); err == nil {
			t.Fatalf("accepted %q", raw)
		}
	}
	if _, err := readCatFileBatchItem(bufio.NewReader(strings.NewReader(""))); err == nil {
		t.Fatal("empty header")
	}
	oid := gitoid.PadSHA1("e")
	got, err := readCatFileBatchItem(bufio.NewReader(strings.NewReader(oid + " blob 2\nhi\n")))
	if err != nil || !got.OK || string(got.Content) != "hi" {
		t.Fatalf("%+v %v", got, err)
	}
	empty, err := readCatFileBatchItem(bufio.NewReader(strings.NewReader(oid + " blob 0\n\n")))
	if err != nil || !empty.OK || len(empty.Content) != 0 {
		t.Fatalf("empty blob %+v %v", empty, err)
	}
	if _, err := readCatFileBatchItem(bufio.NewReader(strings.NewReader(oid + " blob 0\n"))); err == nil {
		t.Fatal("empty blob missing trailing LF")
	}
}

func TestFilesBatchWriteError(t *testing.T) {
	t.Parallel()
	pr, pw := io.Pipe()
	if err := pr.Close(); err != nil {
		t.Fatal(err)
	}
	f := &fakeGit{startProc: &stubProc{
		stdin:  pw,
		stdout: io.NopCloser(strings.NewReader("")),
	}}
	batch, err := Open(t.TempDir(), f).BeginFilesBatch()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := batch.Read(ports.BlobRef{Rev: "HEAD", Path: "x"}); err == nil {
		t.Fatal("write to closed pipe")
	}
}

func TestFilesBatchReadError(t *testing.T) {
	t.Parallel()
	f := &fakeGit{startProc: &stubProc{stdout: io.NopCloser(strings.NewReader("bad\n"))}}
	batch, err := Open(t.TempDir(), f).BeginFilesBatch()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := batch.Read(ports.BlobRef{Rev: "HEAD", Path: "x"}); err == nil {
		t.Fatal("bad header")
	}
}
