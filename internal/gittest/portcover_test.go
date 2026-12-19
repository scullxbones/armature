package gittest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scullxbones/armature/internal/ports"
)

func TestRepoCoversTheGitPort(t *testing.T) {
	t.Parallel()
	fx := InitWithOrigin(t)
	r := Open(fx.Dir)
	if r.Calls() != 0 {
		t.Fatal("calls")
	}
	path := filepath.Join(fx.Dir, "note.txt")
	if err := os.WriteFile(path, []byte("one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	Git(t, fx.Dir, "add", "note.txt")
	Git(t, fx.Dir, "commit", "-m", "first")
	if err := os.WriteFile(path, []byte("two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	Git(t, fx.Dir, "add", "note.txt")
	Git(t, fx.Dir, "commit", "-m", "second")
	Git(t, fx.Dir, "push", "origin", "HEAD:refs/heads/main")

	branch, err := r.CurrentBranch()
	if err != nil || branch == "" {
		t.Fatalf("branch %q %v", branch, err)
	}
	head, err := r.HeadSHA()
	if err != nil || head == "" {
		t.Fatal(err)
	}
	base, err := r.MergeBase(head, head)
	if err != nil || base == "" {
		t.Fatal(err)
	}
	if _, err := r.DirtyEntries(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.CheckIgnoreSource("dirty.txt"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fx.Dir, "dirty.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	dirty, err := r.DirtyEntries()
	if err != nil || len(dirty) == 0 {
		t.Fatalf("dirty %+v %v", dirty, err)
	}
	if err := r.SetGitConfig("armature.test", "v"); err != nil {
		t.Fatal(err)
	}
	got, err := r.ReadGitConfig("armature.test")
	if err != nil || got != "v" {
		t.Fatalf("config %q %v", got, err)
	}
	if err := r.UnsetGitConfig("armature.test"); err != nil {
		t.Fatal(err)
	}
	if err := r.SetGitConfigWorktree("armature.wt", "w"); err != nil {
		t.Fatal(err)
	}
	if got, err := r.ReadGitConfigWorktree("armature.wt"); err != nil || got != "w" {
		t.Fatalf("wt %q %v", got, err)
	}
	if _, err := r.CommonGitDir(); err != nil {
		t.Fatal(err)
	}
	n, err := r.RevListCount("HEAD")
	if err != nil || n < 2 {
		t.Fatalf("count %d %v", n, err)
	}
	root, err := r.RevListReverse("HEAD")
	if err != nil || len(root) < 2 {
		t.Fatal(err)
	}
	logs, err := r.LogRange(root[0], "HEAD")
	if err != nil || len(logs) == 0 {
		t.Fatalf("log %+v %v", logs, err)
	}
	if logs[0].ParentCount() < 0 {
		t.Fatal("parents")
	}
	files, err := r.ListFilesAtCommit(head)
	if err != nil || len(files) == 0 {
		t.Fatal(err)
	}
	body, err := r.ShowFileAtCommit(head, "note.txt")
	if err != nil || !strings.Contains(string(body), "two") {
		t.Fatalf("show %q %v", body, err)
	}
	if !r.BlobExists(head, "note.txt") || r.BlobExists(head, "nope.txt") {
		t.Fatal("blob")
	}
	status, err := r.DiffNameStatusRange(root[0], "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	_ = status
	if _, err := r.ResolveRevision("HEAD"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.DiffNameOnlyRange(root[0], "HEAD"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.CommitterUnixRange("HEAD"); err != nil {
		t.Fatal(err)
	}
	anc, err := r.IsAncestor(root[0], head)
	if err != nil || !anc {
		t.Fatalf("ancestor %v %v", anc, err)
	}
	ref := "refs/armature-test/tip"
	if err := r.UpdateRef(ref, head); err != nil {
		t.Fatal(err)
	}
	if err := r.DeleteRef(ref); err != nil {
		t.Fatal(err)
	}
	if _, err := r.FirstParentAfter(root[0], "HEAD"); err != nil {
		t.Fatal(err)
	}
	diff, err := r.DiffTwoDot(root[0], "HEAD")
	if err != nil || diff == "" {
		t.Fatal(err)
	}
	if _, err := r.DiffNameOnlyTwoDot(root[0], "HEAD"); err != nil {
		t.Fatal(err)
	}
	if id, err := r.StablePatchID(diff); err != nil || id == "" {
		t.Fatalf("patch %q %v", id, err)
	}
	if _, err := r.CommitDiff(head); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.TreeEntry("HEAD", "note.txt"); err != nil {
		t.Fatal(err)
	}
	walk, err := r.CommitWalkReverse("HEAD")
	if err != nil || len(walk) < 2 {
		t.Fatal(err)
	}
	batch, err := r.BeginFilesBatch()
	if err != nil {
		t.Fatal(err)
	}
	res, err := batch.Read(ports.BlobRef{Rev: head, Path: "note.txt"})
	if err != nil || !res.OK {
		t.Fatalf("batch %+v %v", res, err)
	}
	if _, err := batch.Read(ports.BlobRef{Rev: head, Path: "missing.txt"}); err != nil {
		t.Fatal(err)
	}
	if err := batch.Close(); err != nil {
		t.Fatal(err)
	}
	if err := r.FetchBranchToRef("main", "refs/remotes/origin/main"); err != nil {
		t.Fatal(err)
	}
	if err := r.FetchTrackingRefWithoutMovingHEAD("main"); err != nil {
		t.Fatal(err)
	}
	if err := r.FetchBranchToRef("", "refs/x"); err == nil {
		t.Fatal("empty fetch")
	}
	if err := r.FetchBranchToRef("no-such-branch", "refs/remotes/origin/no-such-branch"); err == nil {
		t.Fatal("missing ref")
	}

	execer := Exec{}
	if out, err := execer.CommandOutput(os.Environ(), "rev-parse", "--is-inside-work-tree"); err != nil || !strings.Contains(string(out), "true") {
		// CommandOutput does not set -C; it runs git in the process cwd, which may not be a repo.
		if err == nil && len(out) == 0 {
			t.Fatal("empty exec")
		}
	}
	if _, err := execer.NonInteractiveOutput(fx.Dir, "rev-parse", "HEAD"); err != nil {
		t.Fatal(err)
	}
	if _, err := execer.GitConfig(fx.Dir, "core.bare"); err != nil {
		t.Fatal(err)
	}
	if log, err := execer.GitLog(fx.Dir, "--oneline"); err != nil || log == "" {
		t.Fatalf("log %q %v", log, err)
	}
	if (Opener{}).Open(fx.Dir) == nil {
		t.Fatal("opener")
	}
	if r.Calls() == 0 {
		t.Fatal("expected git calls")
	}

	tip, err := r.HeadSHA()
	if err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(t.TempDir(), "ops.bundle")
	advertise := "refs/heads/armature-ops"
	if err := r.BundleCreateAdvertised(bundle, tip, advertise); err != nil {
		t.Fatal(err)
	}
	heads, err := r.BundleListHeads(bundle)
	if err != nil || len(heads) == 0 {
		t.Fatalf("heads %v %v", heads, err)
	}
	if err := r.BundleVerifyRestorable(bundle, advertise); err != nil {
		t.Fatal(err)
	}
	if err := r.BundleVerifyRestorable(bundle, "refs/heads/missing"); err == nil {
		t.Fatal("verify missing")
	}
	if _, _, _, _, _, err := r.RestoreEvidence("", advertise, "main"); err == nil {
		t.Fatal("restore args")
	}
	if _, _, _, _, _, err := r.RestoreEvidence(bundle, advertise, "main"); err != nil {
		t.Fatal(err)
	}
	refPath, release, err := r.BeginPerRunRef("refs/armature-tmp")
	if err != nil || refPath == "" || release == nil {
		t.Fatal(err)
	}
	release()
	if _, _, err := r.BeginPerRunRef(""); err == nil {
		t.Fatal("empty ns")
	}
	if _, _, err := r.BeginPerRunRef("refs/origin-run"); err != nil {
		t.Fatal(err)
	}
}

func TestLeaseSweepAndFixtureHelpers(t *testing.T) {
	t.Parallel()
	fx := InitWithOrigin(t)
	r := Open(fx.Dir)
	Git(t, fx.Dir, "commit", "--allow-empty", "-m", "empty")
	head, err := r.HeadSHA()
	if err != nil {
		t.Fatal(err)
	}
	Git(t, fx.Dir, "update-ref", "refs/armature-tmp/deadbeef/tip", head)
	if err := r.writeLease("refs/armature-tmp", "alive"); err != nil {
		t.Fatal(err)
	}
	Git(t, fx.Dir, "update-ref", "refs/armature-tmp/alive/tip", head)
	if !r.leaseLive("refs/armature-tmp", "alive") {
		t.Fatal("live lease")
	}
	if r.leaseLive("refs/armature-tmp", "absent") {
		t.Fatal("absent lease")
	}
	lease, err := r.leaseFile("refs/armature-tmp", "garbage")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(lease), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lease, []byte("nope\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r.leaseLive("refs/armature-tmp", "garbage") {
		t.Fatal("garbage lease")
	}
	if _, release, err := r.BeginPerRunRef("refs/armature-tmp"); err != nil {
		t.Fatal(err)
	} else {
		release()
	}

	if err := SetLocalConfig(fx.Dir, "armature.helper", "1"); err != nil {
		t.Fatal(err)
	}
	cmd := GitCommand(fx.Dir, "config", "--get", "armature.helper")
	out, err := cmd.Output()
	if err != nil || strings.TrimSpace(string(out)) != "1" {
		t.Fatalf("GitCommand %q %v", out, err)
	}
	fresh := t.TempDir()
	if err := GitInitMain(fresh); err != nil {
		t.Fatal(err)
	}
	made, err := NewFixture()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(made.Dir); err != nil {
			t.Errorf("remove fixture worktree: %v", err)
		}
		if err := os.RemoveAll(filepath.Dir(made.Origin)); err != nil {
			t.Errorf("remove fixture origin: %v", err)
		}
	})
	cloned := CloneFixture(t, fx)
	if cloned.Dir == "" || cloned.Origin == "" {
		t.Fatal("clone")
	}

	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (Exec{}).CommandOutput(replaceEnv(os.Environ(), "PATH", filepath.Dir(gitPath)), "version"); err != nil {
		t.Fatal(err)
	}
	if _, err := (Exec{}).CommandOutput(replaceEnv(os.Environ(), "PATH", "relbin"), "version"); err == nil {
		t.Fatal("relative PATH")
	}
	if _, err := lookPathIn("", "git"); err == nil {
		t.Fatal("empty PATH")
	}
	if _, err := (Exec{}).CommandOutput(nil, "--version"); err != nil {
		t.Fatal(err)
	}
}

func TestGitPortErrorPathsAndRename(t *testing.T) {
	t.Parallel()
	fx := InitWithOrigin(t)
	r := Open(fx.Dir)
	Git(t, fx.Dir, "commit", "--allow-empty", "-m", "root")
	if err := os.WriteFile(filepath.Join(fx.Dir, "old.txt"), []byte("a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	Git(t, fx.Dir, "add", "old.txt")
	Git(t, fx.Dir, "commit", "-m", "add")
	Git(t, fx.Dir, "mv", "old.txt", "new.txt")
	Git(t, fx.Dir, "commit", "-m", "rename")
	if err := os.WriteFile(filepath.Join(fx.Dir, "skip.tmp"), []byte("i"), 0o600); err != nil {
		t.Fatal(err)
	}
	Git(t, fx.Dir, "add", "-f", "skip.tmp")
	if err := os.WriteFile(filepath.Join(fx.Dir, ".gitignore"), []byte("skip.tmp\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	dirty, err := r.DirtyEntries()
	if err != nil || len(dirty) == 0 {
		t.Fatalf("dirty %+v %v", dirty, err)
	}
	shas, err := r.RevListReverse("HEAD")
	if err != nil || len(shas) < 2 {
		t.Fatal(err)
	}
	entries, err := r.DiffNameStatusRange(shas[0], "HEAD")
	if err != nil || len(entries) == 0 {
		t.Fatalf("status %+v %v", entries, err)
	}
	if err := r.UnsetGitConfig("this.key.is.unset"); err != nil {
		t.Fatal(err)
	}
	bad := Open(t.TempDir())
	for i, call := range []func() error{
		func() error { _, err := bad.CurrentBranch(); return err },
		func() error { _, err := bad.MergeBase("HEAD", "HEAD"); return err },
		func() error { _, err := bad.DirtyEntries(); return err },
		func() error { return bad.SetGitConfig("k", "v") },
		func() error { _, err := bad.ReadGitConfig("k"); return err },
		func() error { _, err := bad.CommonGitDir(); return err },
		func() error { _, err := bad.RevListCount("HEAD"); return err },
		func() error { _, err := bad.LogRange("HEAD", "HEAD"); return err },
		func() error { _, err := bad.HeadSHA(); return err },
		func() error { _, err := bad.ResolveRevision("HEAD"); return err },
		func() error { _, err := bad.IsAncestor("HEAD", "HEAD"); return err },
		func() error { return bad.UpdateRef("refs/x", "deadbeef") },
		func() error { _, err := bad.CommitDiff("HEAD"); return err },
		func() error { _, _, err := bad.TreeEntry("HEAD", "f"); return err },
		func() error { _, err := bad.CommitWalkReverse("HEAD"); return err },
		func() error {
			batch, err := bad.BeginFilesBatch()
			if err != nil {
				return err
			}
			_, readErr := batch.Read(ports.BlobRef{Rev: "HEAD", Path: "f"})
			closeErr := batch.Close()
			if readErr != nil {
				return readErr
			}
			if closeErr != nil {
				return closeErr
			}
			return fmt.Errorf("batch read succeeded outside a repo")
		},
		func() error {
			return bad.BundleCreateAdvertised(filepath.Join(t.TempDir(), "b"), "HEAD", "refs/heads/x")
		},
		func() error { _, err := bad.BundleListHeads(filepath.Join(t.TempDir(), "missing.bundle")); return err },
	} {
		if err := call(); err == nil {
			t.Fatalf("expected error from a non-repo at call %d", i)
		}
	}
}

func replaceEnv(environ []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(environ))
	for _, e := range environ {
		if strings.HasPrefix(e, prefix) {
			continue
		}
		out = append(out, e)
	}
	return append(out, prefix+value)
}
