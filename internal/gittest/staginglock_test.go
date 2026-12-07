package gittest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/scullxbones/armature/internal/filelock"
)

// TestRepoStagingLockGatesFetchAndRelease pins the #435 contract on the test
// double: while another run holds staging.lock, no clone-local fetch and no
// per-run ref delete may proceed. Without it, a peer's release lands inside
// a fetch's connectivity check (rev-list --not --all) and git 2.34 dies with
// "fatal: bad object refs/remotes/origin/_armature-run/<nonce>" (CI run
// 47876888315, ParallelMovingTip slot 11).
func TestRepoStagingLockGatesFetchAndRelease(t *testing.T) {
	t.Parallel()
	fx := InitWithOrigin(t)
	Git(t, fx.Dir, "commit", "--allow-empty", "-m", "init")
	Git(t, fx.Dir, "checkout", "-b", "_armature")
	Git(t, fx.Dir, "commit", "--allow-empty", "-m", "ops tip")
	Git(t, fx.Dir, "push", "-u", "origin", "_armature")
	r := Open(fx.Dir)
	tip, err := r.HeadSHA()
	if err != nil {
		t.Fatal(err)
	}
	bundle := filepath.Join(t.TempDir(), "seed.bundle")
	if err := r.BundleCreateAdvertised(bundle, tip, "refs/heads/_armature"); err != nil {
		t.Fatal(err)
	}
	peerRef, peerRelease, err := r.BeginPerRunRef("refs/remotes/origin/_armature-run")
	if err != nil {
		t.Fatal(err)
	}
	if err := r.UpdateRef(peerRef, tip); err != nil {
		t.Fatal(err)
	}
	victimRef, victimRelease, err := r.BeginPerRunRef("refs/remotes/origin/_armature-run")
	if err != nil {
		t.Fatal(err)
	}
	defer victimRelease()

	common, err := r.CommonGitDir()
	if err != nil {
		t.Fatal(err)
	}
	lockDir := filepath.Join(common, "armature-run-leases")
	if err := os.MkdirAll(lockDir, 0o750); err != nil {
		t.Fatal(err)
	}
	held, err := os.OpenFile(filepath.Join(lockDir, "staging.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := filelock.Lock(held); err != nil {
		t.Fatal(err)
	}

	type result struct {
		name string
		err  error
	}
	done := make(chan result, 3)
	go func() { done <- result{"fetch", r.FetchBranchToRef("_armature", victimRef)} }()
	go func() {
		_, _, _, _, _, restoreErr := r.RestoreEvidence(bundle, "refs/heads/_armature", "_armature")
		done <- result{"restore", restoreErr}
	}()
	go func() { peerRelease(); done <- result{"release", nil} }()

	select {
	case got := <-done:
		t.Fatalf("%s finished while a peer held staging.lock", got.name)
	case <-time.After(200 * time.Millisecond):
	}
	if _, err := r.ResolveRevision(peerRef); err != nil {
		t.Fatalf("peer ref deleted while staging.lock was held: %v", err)
	}

	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if got := <-done; got.err != nil {
			t.Fatalf("%s: %v", got.name, got.err)
		}
	}
	if _, err := r.ResolveRevision(peerRef); err == nil {
		t.Fatal("peer release did not delete its ref")
	}
	got, err := r.ResolveRevision(victimRef)
	if err != nil || strings.TrimSpace(got) != tip {
		t.Fatalf("victim ref %q %v, want %s", got, err, tip)
	}
}
