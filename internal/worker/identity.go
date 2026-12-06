// Package worker resolves writer identity, log slots, and worktree-scoped git config.
package worker

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/scullxbones/armature/internal/claim"
	"github.com/scullxbones/armature/internal/filelock"
	"github.com/scullxbones/armature/internal/ports"
)

const gitConfigKey = "armature.worker-id"

var workerIDPattern = regexp.MustCompile(`^[a-z0-9_-]{1,64}$`)

func reservedDOSNames() map[string]bool {
	return map[string]bool{
		"con": true, "prn": true, "aux": true, "nul": true,
		"com1": true, "com2": true, "com3": true, "com4": true, "com5": true,
		"com6": true, "com7": true, "com8": true, "com9": true,
		"lpt1": true, "lpt2": true, "lpt3": true, "lpt4": true, "lpt5": true,
		"lpt6": true, "lpt7": true, "lpt8": true, "lpt9": true,
	}
}

// Identity is the resolved writer for this invocation.
type Identity struct {
	ID      string
	LogPath string
	Source  string
}

type IdentityInput struct {
	RepoPath            string
	IssuesDir           string
	FlagWorkerID        string
	EnvWorkerID         string
	EnvLogSlot          string
	WorktreeGitConfigID string
	CloneGitConfigID    string
}

type InitWorkerInput struct {
	RepoPath  string
	IssuesDir string
	ID        string
	Reuse     bool
}

// GetWorkerID reads the worker UUID from git config (worktree, then clone).
func GetWorkerID(pio ports.IO, repoPath string) (string, error) {
	ident, err := ResolveIdentity(pio, IdentityInput{RepoPath: repoPath})
	if err != nil {
		return "", fmt.Errorf("worker ID not configured — run 'arm worker-init': %w", err)
	}
	return ident.ID, nil
}

// CheckWorkerID returns whether a worker ID is configured, and if so, what it is.
func CheckWorkerID(pio ports.IO, repoPath string) (bool, string) {
	id, err := GetWorkerID(pio, repoPath)
	if err != nil {
		return false, ""
	}
	return true, id
}

func validateWorkerID(id string) error {
	if !workerIDPattern.MatchString(id) || reservedDOSNames()[id] {
		return claim.ErrWorkerIDInvalid
	}
	return nil
}

// ValidateLogSlot enforces the same charset as worker ids.
func ValidateLogSlot(slot string) error {
	if slot == "" {
		return nil
	}
	if !workerIDPattern.MatchString(slot) || reservedDOSNames()[slot] {
		return claim.ErrLogSlotInvalid
	}
	return nil
}

// ResolveIdentity: flag > worktree config > env > clone config.
func ResolveIdentity(pio ports.IO, in IdentityInput) (Identity, error) {
	gc := pio.Git.Open(in.RepoPath)
	worktreeEnabled := false
	if v, err := gc.ReadGitConfig("extensions.worktreeConfig"); err == nil {
		worktreeEnabled = strings.EqualFold(strings.TrimSpace(v), "true")
	}
	worktreeID := strings.TrimSpace(in.WorktreeGitConfigID)
	if worktreeID == "" && worktreeEnabled {
		if v, err := gc.ReadGitConfigWorktree(gitConfigKey); err == nil {
			worktreeID = strings.TrimSpace(v)
		}
	}
	cloneID := strings.TrimSpace(in.CloneGitConfigID)
	if cloneID == "" {
		if v, err := gc.ReadGitConfig(gitConfigKey); err == nil {
			cloneID = strings.TrimSpace(v)
		}
	}
	var id, source string
	switch {
	case strings.TrimSpace(in.FlagWorkerID) != "":
		id, source = strings.TrimSpace(in.FlagWorkerID), "flag"
	case worktreeID != "":
		id, source = worktreeID, "worktree-config"
	case strings.TrimSpace(in.EnvWorkerID) != "":
		id, source = strings.TrimSpace(in.EnvWorkerID), "env"
	case cloneID != "":
		id, source = cloneID, "clone-config"
	default:
		return Identity{}, claim.ErrWorkerIDMissing
	}
	if err := validateWorkerID(id); err != nil {
		return Identity{}, err
	}
	stem := id
	if slot := strings.TrimSpace(in.EnvLogSlot); slot != "" {
		if err := ValidateLogSlot(slot); err != nil {
			return Identity{}, err
		}
		stem = id + "~" + slot
	}
	opsDir := filepath.Join(in.IssuesDir, "ops")
	if in.IssuesDir == "" {
		opsDir = "ops"
	}
	return Identity{ID: stem, LogPath: filepath.Join(opsDir, stem+".log"), Source: source}, nil
}

// enableWorktreeConfig turns on extensions.worktreeConfig in the shared repo
// config and moves core.bare / core.worktree into the main worktree config
// as git requires.
func enableWorktreeConfig(pio ports.IO, repoPath string) error {
	gc := pio.Git.Open(repoPath)
	if err := gc.SetGitConfig("extensions.worktreeConfig", "true"); err != nil {
		return err
	}
	for _, key := range []string{"core.bare", "core.worktree"} {
		val, err := gc.ReadGitConfig(key)
		if err != nil || strings.TrimSpace(val) == "" {
			continue
		}
		if setErr := gc.SetGitConfigWorktree(key, val); setErr != nil {
			return setErr
		}
		if unsetErr := gc.UnsetGitConfig(key); unsetErr != nil {
			return unsetErr
		}
	}
	return nil
}

// SeedWorktreeIdentity writes workerID into destWorktree's worktree-scoped
// config so follow-up commands in that worktree resolve the claim owner.
//
// Git 2.43+ copies the main worktree's config.worktree on `git worktree add`;
// Git 2.34 (the product floor) does not. Claim still seeds missing ids on
// 2.34; copy-replacement is kept for 2.43+ so `--worker-id` / ARM_WORKER_ID
// overrides do not keep writing the wrong ops log after Git's copy.
// Callers pass the effective claim owner (same ID as the claim op).
// A ~log-slot suffix is stripped; worktree config stores the bare worker id.
//
// An existing dest id is NEVER replaced unless it is a proven Git copy:
// main's worktree id must read OK, be non-empty, and equal the dest id.
// Any error or uncertainty (missing main id, read failure, distinct dest
// init) keeps the existing id (W21). Main path comes from the first entry of
// `git worktree list --porcelain` (not filepath.Dir of the common dir).
func SeedWorktreeIdentity(pio ports.IO, destWorktree, workerID string) error {
	destWorktree = strings.TrimSpace(destWorktree)
	workerID = strings.TrimSpace(workerID)
	if destWorktree == "" {
		return fmt.Errorf("seed worktree identity: destination is required")
	}
	if workerID == "" {
		return fmt.Errorf("seed worktree identity: worker id is required")
	}
	id := workerID
	if i := strings.IndexByte(id, '~'); i >= 0 {
		id = id[:i]
	}
	if err := validateWorkerID(id); err != nil {
		return fmt.Errorf("seed worktree identity: %w", err)
	}
	dest := pio.Git.Open(destWorktree)
	if existing, err := dest.ReadGitConfigWorktree(gitConfigKey); err == nil {
		existing = strings.TrimSpace(existing)
		if existing != "" {
			if existing == id {
				return nil
			}
			mainID, mainErr := mainWorktreeWorkerID(pio, destWorktree)
			if !replaceProvenGitCopiedID(existing, mainID, mainErr) {
				return nil
			}
		}
	}
	if err := enableWorktreeConfig(pio, destWorktree); err != nil {
		return fmt.Errorf("seed worktree identity: enable worktreeConfig: %w", err)
	}
	if err := dest.SetGitConfigWorktree(gitConfigKey, id); err != nil {
		return fmt.Errorf("seed worktree identity: set %s: %w", gitConfigKey, err)
	}
	return nil
}

// replaceProvenGitCopiedID is true only when existing is a proven Git 2.43+
// copy of main's worktree id. Error, empty main id, or mismatch → keep.
func replaceProvenGitCopiedID(existing, mainID string, mainErr error) bool {
	if strings.TrimSpace(existing) == "" {
		return false
	}
	if mainErr != nil {
		return false
	}
	mainID = strings.TrimSpace(mainID)
	if mainID == "" {
		return false
	}
	return existing == mainID
}

// mainWorktreePath returns the first path from `git worktree list --porcelain`
// (the main worktree). Avoids filepath.Dir(common-dir), which breaks for bare
// repos and some linked layouts.
func mainWorktreePath(pio ports.IO, from string) (string, error) {
	out, err := pio.Exec.CommandOutput(nil, "-C", from, "worktree", "list", "--porcelain")
	if err != nil {
		return "", fmt.Errorf("git worktree list --porcelain: %w", err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "worktree ") {
			path := strings.TrimSpace(strings.TrimPrefix(line, "worktree "))
			if path == "" {
				return "", fmt.Errorf("git worktree list --porcelain: empty main path")
			}
			return path, nil
		}
	}
	return "", fmt.Errorf("git worktree list --porcelain: no worktree entries")
}

// mainWorktreeWorkerID reads armature.worker-id from the main worktree
// (source of Git 2.43+ worktree-add copies).
func mainWorktreeWorkerID(pio ports.IO, destWorktree string) (string, error) {
	mainPath, err := mainWorktreePath(pio, destWorktree)
	if err != nil {
		return "", err
	}
	v, err := pio.Git.Open(mainPath).ReadGitConfigWorktree(gitConfigKey)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(v), nil
}

// Init writes a worktree-scoped id (never copies a baked clone id).
func Init(pio ports.IO, in InitWorkerInput) (Identity, error) {
	if in.RepoPath == "" {
		return Identity{}, fmt.Errorf("worker-init: repo path is required")
	}
	if err := enableWorktreeConfig(pio, in.RepoPath); err != nil {
		return Identity{}, err
	}
	id := strings.TrimSpace(in.ID)
	if id == "" {
		id = uuid.New().String()
	}
	if err := validateWorkerID(id); err != nil {
		return Identity{}, err
	}
	if !in.Reuse {
		if used := workerIDInUse(pio, in, id); used {
			return Identity{}, claim.ErrWorkerIDInUse
		}
	}
	gc := pio.Git.Open(in.RepoPath)
	if err := gc.SetGitConfigWorktree(gitConfigKey, id); err != nil {
		if err := gc.SetGitConfig(gitConfigKey, id); err != nil {
			return Identity{}, fmt.Errorf("failed to set worker ID: %w", err)
		}
	}
	return ResolveIdentity(pio, IdentityInput{RepoPath: in.RepoPath, IssuesDir: in.IssuesDir})
}

func workerIDInUse(pio ports.IO, in InitWorkerInput, id string) bool {
	candidates := []string{
		filepath.Join(in.RepoPath, "ops", id+".log"),
		filepath.Join(in.IssuesDir, "ops", id+".log"),
		filepath.Join(in.RepoPath, ".armature", "ops", id+".log"),
	}
	for _, p := range candidates {
		if p == "" || strings.Contains(p, string(filepath.ListSeparator)) {
			continue
		}
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return true
		}
	}
	gc := pio.Git.Open(in.RepoPath)
	for _, path := range []string{"ops/" + id + ".log", ".armature/ops/" + id + ".log"} {
		if gc.BlobExists("origin/_armature", path) || gc.BlobExists("_armature", path) || gc.BlobExists("HEAD", path) {
			return true
		}
	}
	return false
}

// LockLogID takes a non-blocking flock on <common-dir>/armature-log-<id>.lock.
func LockLogID(pio ports.IO, repoPath, workerID string) (unlock func(), err error) {
	if repoPath == "" || workerID == "" {
		return func() {}, nil
	}
	common, err := pio.Git.Open(repoPath).CommonGitDir()
	if err != nil {
		return func() {}, nil
	}
	lockPath := filepath.Join(common, "armature-log-"+workerID+".lock")
	f, err := openLogLockFile(lockPath)
	if err != nil {
		return nil, err
	}
	locked, lockErr := filelock.TryLock(f)
	if lockErr != nil {
		if cerr := f.Close(); cerr != nil {
			return nil, fmt.Errorf("%w: close lock: %v", lockErr, cerr)
		}
		return nil, lockErr
	}
	if !locked {
		if cerr := f.Close(); cerr != nil {
			return nil, fmt.Errorf("%w: close lock: %v", claim.ErrLogSlotCollision, cerr)
		}
		return nil, claim.ErrLogSlotCollision
	}
	return func() {
		if err := filelock.Unlock(f); err != nil {
			fmt.Fprintf(os.Stderr, "unlock log flock: %v\n", err)
		}
		if err := f.Close(); err != nil {
			fmt.Fprintf(os.Stderr, "close log flock: %v\n", err)
		}
	}, nil
}

func openLogLockFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // G304: trusted lock path under git common dir
}
