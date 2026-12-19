package gittest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/scullxbones/armature/internal/filelock"
	"github.com/scullxbones/armature/internal/gitparse"
)

func (r *Repo) BeginPerRunRef(ns string) (string, func(), error) {
	ns = strings.TrimRight(strings.TrimSpace(ns), "/")
	if ns == "" {
		return "", nil, fmt.Errorf("begin per-run ref: namespace required")
	}
	r.sweepLeaseless(ns)
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", nil, err
	}
	nonce := hex.EncodeToString(buf[:])
	if err := r.writeLease(ns, nonce); err != nil {
		return "", nil, err
	}
	ref := ns + "/" + nonce
	release := func() {
		_ = r.withStagingLock(func() error { //nolint:errcheck // best-effort per-run cleanup
			r.sweepRefNS(ref)
			return r.DeleteRef(ref)
		})
		r.removeLease(ns, nonce)
	}
	return ref, release, nil
}

func (r *Repo) leaseKind(ns string) string {
	if ns == "refs/armature-tmp" || strings.HasPrefix(ns, "refs/armature-tmp/") {
		return "armature-tmp"
	}
	return "origin-run"
}

func (r *Repo) leaseFile(ns, nonce string) (string, error) {
	common, err := r.CommonGitDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(common, "armature-run-leases", r.leaseKind(ns), nonce), nil
}

func (r *Repo) writeLease(ns, nonce string) error {
	path, err := r.leaseFile(ns, nonce)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	body := fmt.Sprintf("pid=%d\n", os.Getpid())
	return os.WriteFile(path, []byte(body), 0o600)
}

func (r *Repo) removeLease(ns, nonce string) {
	path, err := r.leaseFile(ns, nonce)
	if err != nil {
		return
	}
	_ = os.Remove(path) //nolint:errcheck // best-effort lease cleanup
}

func (r *Repo) leaseLive(ns, nonce string) bool {
	path, err := r.leaseFile(ns, nonce)
	if err != nil {
		return false
	}
	raw, err := os.ReadFile(path) //nolint:gosec // lease file under the test repo
	if err != nil {
		return false
	}
	var pid int
	if _, scanErr := fmt.Sscanf(string(raw), "pid=%d", &pid); scanErr != nil || pid <= 0 {
		return false
	}
	proc, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	return proc.Signal(syscall.Signal(0)) == nil
}

func (r *Repo) sweepLeaseless(ns string) {
	out, err := r.cmd("for-each-ref", "--format=%(refname)", ns).Output()
	if err != nil {
		return
	}
	prefix := strings.TrimRight(ns, "/") + "/"
	for _, ref := range gitparse.Lines(out) {
		ref = strings.TrimSpace(ref)
		if !strings.HasPrefix(ref, prefix) {
			continue
		}
		rest := strings.TrimPrefix(ref, prefix)
		nonce, _, _ := strings.Cut(rest, "/")
		if nonce == "" || r.leaseLive(ns, nonce) {
			continue
		}
		_ = r.withStagingLock(func() error { //nolint:errcheck // leaseless per-run ref
			return r.DeleteRef(ref)
		})
	}
}

// withStagingLock runs fn under the same clone-wide flock as the adapter
// (<common-git-dir>/armature-run-leases/staging.lock, issue #435). Git
// defaults GIT_REF_PARANOIA on, so a fetch's connectivity check
// (rev-list --not --all) keeps a ref that vanishes between readdir and read
// as a null OID and dies with "bad object <ref>". Every clone-local fetch
// and every per-run ref delete holds this lock so a peer's release cannot
// land inside another run's fetch. Not reentrant: fn must not call it again.
func (r *Repo) withStagingLock(fn func() error) error {
	unlock, err := r.acquireStagingLock()
	if err != nil {
		return err
	}
	defer unlock()
	return fn()
}

// acquireStagingLock takes the lock and returns its release. The caller must
// not hold it already (flock on a fresh descriptor is not reentrant).
func (r *Repo) acquireStagingLock() (func(), error) {
	common, err := r.CommonGitDir()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(common, "armature-run-leases")
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "staging.lock"), os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // lock file under the test repo
	if err != nil {
		return nil, err
	}
	if err := filelock.Lock(f); err != nil {
		_ = f.Close() //nolint:errcheck // lock never taken
		return nil, err
	}
	return func() { _ = f.Close() }, nil //nolint:errcheck // closing releases the flock
}

func (r *Repo) sweepRefNS(ns string) {
	out, err := r.cmd("for-each-ref", "--format=%(refname)", ns).Output()
	if err != nil {
		return
	}
	for _, ref := range gitparse.Lines(out) {
		ref = strings.TrimSpace(ref)
		if ref != "" {
			_ = r.DeleteRef(ref) //nolint:errcheck // stale per-run ref sweep
		}
	}
}

func (r *Repo) BundleCreateAdvertised(outputPath, tipSHA, advertiseRef string) error {
	absOut, err := filepath.Abs(outputPath)
	if err != nil {
		return fmt.Errorf("bundle create: abs output: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(absOut), 0o750); err != nil {
		return fmt.Errorf("bundle create: mkdir: %w", err)
	}
	bare, err := os.MkdirTemp("", "gittest-bundle-bare-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(bare)                                                         //nolint:errcheck // temp bare
	init := exec.CommandContext(context.Background(), "git", "init", "--bare", bare) //nolint:gosec // G204: git is constant
	if out, err := init.CombinedOutput(); err != nil {
		return fmt.Errorf("git init bare: %w: %s", err, out)
	}
	spec := tipSHA + ":" + advertiseRef
	// gitnetallow: gittest-bundle-create-push local bare path, not a named remote
	if out, err := r.cmd("push", bare, spec).CombinedOutput(); err != nil {
		return fmt.Errorf("git push bare %s: %w\n%s", spec, err, out)
	}
	bundle := exec.CommandContext(context.Background(), "git", "-C", bare, "bundle", "create", absOut, advertiseRef) //nolint:gosec // G204: git is constant
	if out, err := bundle.CombinedOutput(); err != nil {
		return fmt.Errorf("git bundle create: %w\n%s", err, out)
	}
	return nil
}

func (r *Repo) BundleListHeads(bundlePath string) ([]string, error) {
	abs, err := filepath.Abs(bundlePath)
	if err != nil {
		return nil, err
	}
	out, err := r.cmd("bundle", "list-heads", abs).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("git bundle list-heads: %w\n%s", err, out)
	}
	var refs []string
	for _, line := range gitparse.Lines(out) {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) >= 2 {
			refs = append(refs, fields[1])
		}
	}
	return refs, nil
}

func (r *Repo) BundleVerifyRestorable(bundlePath, wantRef string) error {
	refs, err := r.BundleListHeads(bundlePath)
	if err != nil {
		return err
	}
	found := false
	for _, ref := range refs {
		if ref == wantRef {
			found = true
			break
		}
	}
	if !found {
		return fmt.Errorf("bundle verify: bundle does not advertise %s (got %v)", wantRef, refs)
	}
	abs, err := filepath.Abs(bundlePath)
	if err != nil {
		return err
	}
	bare, err := os.MkdirTemp("", "gittest-bundle-verify-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(bare)                                                         //nolint:errcheck // temp bare
	init := exec.CommandContext(context.Background(), "git", "init", "--bare", bare) //nolint:gosec // G204: git is constant
	if out, err := init.CombinedOutput(); err != nil {
		return fmt.Errorf("git init bare: %w: %s", err, out)
	}
	spec := "+" + wantRef + ":" + wantRef
	// gitnetallow: gittest-bundle-verify-fetch absolute bundle file into a throwaway local bare
	fetch := exec.CommandContext(context.Background(), "git", "-C", bare, "fetch", "--no-tags", abs, spec) //nolint:gosec // G204: git is constant
	if out, err := fetch.CombinedOutput(); err != nil {
		return fmt.Errorf("git fetch bundle into verify bare %s: %w\n%s", spec, err, out)
	}
	return nil
}

func (r *Repo) RestoreEvidence(bundlePath, advertiseRef, opsBranch string) (bool, string, string, bool, bool, error) {
	bundlePath = strings.TrimSpace(bundlePath)
	advertiseRef = strings.TrimSpace(advertiseRef)
	opsBranch = strings.TrimSpace(opsBranch)
	if bundlePath == "" || advertiseRef == "" || opsBranch == "" {
		return false, "", "", false, false, fmt.Errorf("restore evidence: bundle, advertise ref, and branch are required")
	}
	abs, err := filepath.Abs(bundlePath)
	if err != nil {
		return false, "", "", false, false, err
	}
	ref, release, err := r.BeginPerRunRef("refs/armature-tmp")
	if err != nil {
		return false, "", "", false, false, err
	}
	defer release()
	// Probe origin before taking the lock, as the adapter does: a slow remote must not stall peers.
	remoteRef := "refs/heads/" + opsBranch
	// gitnetallow: gittest-restore-ls-remote test double of the adapter origin probe
	ls, lsErr := r.cmd("ls-remote", "--refs", "origin", remoteRef).CombinedOutput()
	if lsErr != nil {
		return false, "", "", false, false, fmt.Errorf("restore evidence: ls-remote origin failed (fail-closed): %w\n%s", lsErr, ls)
	}
	unlock, err := r.acquireStagingLock()
	if err != nil {
		return false, "", "", false, false, err
	}
	defer unlock()
	bundleTmp := ref + "/bundle"
	spec := "+" + advertiseRef + ":" + bundleTmp
	// gitnetallow: gittest-restore-bundle-fetch absolute bundle file into a temp ref
	if out, fetchErr := r.cmd("fetch", "--no-tags", "--no-write-fetch-head", "--refmap=", abs, spec).CombinedOutput(); fetchErr != nil {
		return false, "", "", false, false, fmt.Errorf("restore evidence: load bundle: %w\n%s", fetchErr, out)
	}
	recovered, err := r.ResolveRevision(bundleTmp)
	if err != nil || recovered == "" {
		return false, "", "", false, false, fmt.Errorf("restore evidence: resolve recovered tip: %w", err)
	}
	if !strings.Contains(string(ls), remoteRef) {
		return true, "", recovered, false, false, nil
	}
	originTmp := ref + "/origin"
	originSpec := "+" + remoteRef + ":" + originTmp
	// gitnetallow: gittest-restore-origin-fetch test double of the adapter origin fetch
	if out, fetchErr := r.cmd("fetch", "--no-tags", "--no-write-fetch-head", "--refmap=", "origin", originSpec).CombinedOutput(); fetchErr != nil {
		return false, "", "", false, false, fmt.Errorf("restore evidence: fetch origin: %w\n%s", fetchErr, out)
	}
	originTip, err := r.ResolveRevision(originTmp)
	if err != nil || originTip == "" {
		return false, "", "", false, false, fmt.Errorf("restore evidence: resolve origin tip: %w", err)
	}
	originAnc, err := r.IsAncestor(originTip, recovered)
	if err != nil {
		return false, "", "", false, false, err
	}
	recoveredAnc, err := r.IsAncestor(recovered, originTip)
	if err != nil {
		return false, "", "", false, false, err
	}
	return false, originTip, recovered, originAnc, recoveredAnc, nil
}
