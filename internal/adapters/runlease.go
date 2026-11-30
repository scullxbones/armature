package adapters

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/scullxbones/armature/internal/clock"
	"github.com/scullxbones/armature/internal/filelock"
)

const (
	// runLeaseDir is under the common git directory (rev-parse
	// --git-common-dir), not a worktree-private git dir. Linked worktrees
	// share staging refs; leases must be equally visible so one worktree's
	// sweep cannot treat another's live nonce as stale.
	runLeaseDir = "armature-run-leases"

	// stagingLockFile serializes clone-local staging fetch + temp-ref delete
	// under the common git dir. Unique per-run refs alone are not enough:
	// concurrent `git fetch` into one clone negotiates against sibling
	// staging refs; a peer release mid-fetch yields
	// `fatal: bad object refs/armature-tmp/…/bundle` (issue #435).
	stagingLockFile = "staging.lock"

	armatureWorkDir = "armature-tmp-work"

	leaseKindArmatureTmp = "armature-tmp"
	leaseKindOriginRun   = "origin-run"
	leaseKindWork        = "tmp-work"

	// runLeaseMaxAgeSec is an absolute ceiling for a lease even if the pid
	// still appears alive (pid reuse / Windows FindProcess always-alive /
	// missing started line). Ops-backup runs finish in seconds; age is the
	// cross-platform reclaim backstop so nothing leaks forever.
	runLeaseMaxAgeSec int64 = 3600
)

func (c *Client) acquireStagingLock() (unlock func(), err error) {
	common, err := c.CommonGitDir()
	if err != nil {
		return nil, fmt.Errorf("staging lock: common git dir: %w", err)
	}
	dir := filepath.Join(common, runLeaseDir)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("staging lock: mkdir: %w", err)
	}
	path := filepath.Clean(filepath.Join(dir, stagingLockFile))
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("staging lock: open: %w", err)
	}
	if err := filelock.Lock(f); err != nil {
		_ = f.Close() //nolint:errcheck
		return nil, fmt.Errorf("staging lock: flock: %w", err)
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			_ = filelock.Unlock(f) //nolint:errcheck
			_ = f.Close()          //nolint:errcheck
		})
	}, nil
}

// BeginPerRunRef sweeps stale peers under ns, allocates ns/<nonce>, and holds a
// live-pid lease until release. release deletes the ref and the lease.
func (c *Client) BeginPerRunRef(ns string) (ref string, release func(), err error) {
	ns = strings.TrimRight(strings.TrimSpace(ns), "/")
	if ns == "" {
		return "", nil, fmt.Errorf("begin per-run ref: namespace required")
	}
	c.sweepStaleRefNS(ns, leaseKindForRefNS(ns))
	nonce, err := randomNonce()
	if err != nil {
		return "", nil, err
	}
	ref = ns + "/" + nonce
	if err := c.writeRunLease(leaseKindForRefNS(ns), nonce); err != nil {
		return "", nil, fmt.Errorf("begin per-run ref: lease: %w", err)
	}
	released := false
	release = func() {
		if released {
			return
		}
		released = true
		_ = c.withStagingLock(func() error { //nolint:errcheck
			_ = c.DeleteRef(ref) //nolint:errcheck
			return nil
		})
		c.removeRunLease(leaseKindForRefNS(ns), nonce)
	}
	return ref, release, nil
}

func (c *Client) beginArmatureTmpNS() (prefix string, release func(), err error) {
	c.sweepStaleRefNS(armatureTmpNS, leaseKindArmatureTmp)
	nonce, err := randomNonce()
	if err != nil {
		return "", nil, err
	}
	prefix = armatureTmpNS + "/" + nonce
	if err := c.writeRunLease(leaseKindArmatureTmp, nonce); err != nil {
		return "", nil, err
	}
	released := false
	release = func() {
		if released {
			return
		}
		released = true
		_ = c.withStagingLock(func() error { //nolint:errcheck
			_ = c.DeleteRef(prefix + "/bundle") //nolint:errcheck
			_ = c.DeleteRef(prefix + "/origin") //nolint:errcheck
			return nil
		})
		c.removeRunLease(leaseKindArmatureTmp, nonce)
	}
	return prefix, release, nil
}

func (c *Client) withStagingLock(fn func() error) error {
	unlock, err := c.acquireStagingLock()
	if err != nil {
		return err
	}
	defer unlock()
	return fn()
}

// beginArmatureWorkDir allocates <common-git-dir>/armature-tmp-work/<nonce> for
// throwaway bare repos (bundle create/verify). Sweeps stale peers first. Lease
// is written before mkdir so a concurrent sweep cannot reclaim this nonce
// mid-create.
func (c *Client) beginArmatureWorkDir() (dir string, release func(), err error) {
	c.sweepStaleWorkDirs()
	common, err := c.CommonGitDir()
	if err != nil {
		return "", nil, err
	}
	nonce, err := randomNonce()
	if err != nil {
		return "", nil, err
	}
	if err := c.writeRunLease(leaseKindWork, nonce); err != nil {
		return "", nil, err
	}
	dir = filepath.Join(common, armatureWorkDir, nonce)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		c.removeRunLease(leaseKindWork, nonce)
		return "", nil, fmt.Errorf("armature work dir: %w", err)
	}
	released := false
	release = func() {
		if released {
			return
		}
		released = true
		_ = os.RemoveAll(dir) //nolint:errcheck
		c.removeRunLease(leaseKindWork, nonce)
	}
	return dir, release, nil
}

func leaseKindForRefNS(ns string) string {
	switch {
	case ns == armatureTmpNS || strings.HasPrefix(ns, armatureTmpNS+"/"):
		return leaseKindArmatureTmp
	default:
		return leaseKindOriginRun
	}
}

func (c *Client) leasePath(kind, nonce string) (string, error) {
	common, err := c.CommonGitDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(common, runLeaseDir, kind, nonce), nil
}

func (c *Client) writeRunLease(kind, nonce string) error {
	path, err := c.leasePath(kind, nonce)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	body := fmt.Sprintf("pid=%d\nstarted=%d\n", os.Getpid(), clock.System())
	tmp, err := os.CreateTemp(dir, "."+nonce+"-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName) //nolint:errcheck
		}
	}()
	if _, err := tmp.Write([]byte(body)); err != nil {
		_ = tmp.Close() //nolint:errcheck
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close() //nolint:errcheck
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close() //nolint:errcheck
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func (c *Client) removeRunLease(kind, nonce string) {
	path, err := c.leasePath(kind, nonce)
	if err != nil {
		return
	}
	_ = os.Remove(path) //nolint:errcheck
}

func (c *Client) leaseIsLive(kind, nonce string) bool {
	path, err := c.leasePath(kind, nonce)
	if err != nil {
		return false
	}
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	raw, err := os.ReadFile(path) //nolint:gosec
	if err != nil {
		return false
	}
	now := clock.System()
	pid, started, ok := parseRunLease(string(raw))

	ageStart := info.ModTime().Unix()
	if started > 0 {
		ageStart = started
	}
	if now-ageStart > runLeaseMaxAgeSec {
		return false
	}

	if !ok {
		return true
	}
	return pidAlive(pid)
}

func parseRunLease(body string) (pid int, started int64, ok bool) {
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(line, "pid="):
			n, err := strconv.Atoi(strings.TrimPrefix(line, "pid="))
			if err != nil || n <= 0 {
				return 0, 0, false
			}
			pid = n
		case strings.HasPrefix(line, "started="):
			n, err := strconv.ParseInt(strings.TrimPrefix(line, "started="), 10, 64)
			if err != nil {
				return 0, 0, false
			}
			started = n
		}
	}
	return pid, started, pid > 0
}

func leaseNonceName(name string) bool {
	if len(name) != 16 {
		return false
	}
	for _, r := range name {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

func (c *Client) sweepStaleRefNS(ns, kind string) {
	ns = strings.TrimRight(strings.TrimSpace(ns), "/")
	out, err := c.cmd("for-each-ref", "--format=%(refname)", ns+"/").Output()
	if err != nil {
		out = nil
	}
	nonces := map[string]struct{}{}
	listed, listErr := refsUnderPrefix(string(out), ns)
	if listErr == nil {
		for _, ref := range listed {
			rest := strings.TrimPrefix(ref, ns+"/")
			nonce, _, _ := strings.Cut(rest, "/")
			if nonce == "" || strings.Contains(nonce, "/") {
				continue
			}
			nonces[nonce] = struct{}{}
		}
	}
	if common, gerr := c.CommonGitDir(); gerr == nil {
		leaseRoot := filepath.Join(common, runLeaseDir, kind)
		c.sweepAgedLeaseTempFiles(leaseRoot)
		entries, readErr := os.ReadDir(leaseRoot)
		if readErr == nil {
			for _, e := range entries {
				if e.IsDir() || !leaseNonceName(e.Name()) {
					continue
				}
				nonces[e.Name()] = struct{}{}
			}
		}
	}
	for nonce := range nonces {
		if c.leaseIsLive(kind, nonce) {
			continue
		}
		prefix := ns + "/" + nonce
		_ = c.withStagingLock(func() error { //nolint:errcheck
			if c.leaseIsLive(kind, nonce) {
				return nil
			}
			out2, listErr := c.cmd("for-each-ref", "--format=%(refname)", prefix).CombinedOutput()
			if listErr == nil {
				under, underErr := refsUnderPrefix(string(out2), prefix)
				if underErr == nil {
					for _, ref := range under {
						_ = c.DeleteRef(ref) //nolint:errcheck
					}
				}
			}
			_ = c.DeleteRef(prefix) //nolint:errcheck
			return nil
		})
		c.removeRunLease(kind, nonce)
	}
}

func (c *Client) sweepStaleWorkDirs() {
	common, err := c.CommonGitDir()
	if err != nil {
		return
	}
	root := filepath.Join(common, armatureWorkDir)
	entries, err := os.ReadDir(root)
	if err != nil {
		if !os.IsNotExist(err) {
			return
		}
		entries = nil
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		nonce := e.Name()
		if c.leaseIsLive(leaseKindWork, nonce) {
			continue
		}
		_ = os.RemoveAll(filepath.Join(root, nonce)) //nolint:errcheck
		c.removeRunLease(leaseKindWork, nonce)
	}
	leaseRoot := filepath.Join(common, runLeaseDir, leaseKindWork)
	c.sweepAgedLeaseTempFiles(leaseRoot)
	leaseEntries, readErr := os.ReadDir(leaseRoot)
	if readErr != nil {
		return
	}
	for _, e := range leaseEntries {
		if e.IsDir() || !leaseNonceName(e.Name()) {
			continue
		}
		nonce := e.Name()
		if c.leaseIsLive(leaseKindWork, nonce) {
			continue
		}
		c.removeRunLease(leaseKindWork, nonce)
	}
}

func leaseTempName(name string) bool {
	const minLen = 1 + 16 + 1 + 1 + 4
	if len(name) < minLen || name[0] != '.' || !strings.HasSuffix(name, ".tmp") {
		return false
	}
	if !leaseNonceName(name[1:17]) || name[17] != '-' {
		return false
	}
	return true
}

func (c *Client) sweepAgedLeaseTempFiles(leaseRoot string) {
	entries, err := os.ReadDir(leaseRoot)
	if err != nil {
		return
	}
	now := clock.System()
	for _, e := range entries {
		if e.IsDir() || !leaseTempName(e.Name()) {
			continue
		}
		info, infoErr := e.Info()
		if infoErr != nil {
			continue
		}
		if now-info.ModTime().Unix() <= runLeaseMaxAgeSec {
			continue
		}
		_ = os.Remove(filepath.Join(leaseRoot, e.Name())) //nolint:errcheck
	}
}

func randomNonce() (string, error) {
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(nonce[:]), nil
}
