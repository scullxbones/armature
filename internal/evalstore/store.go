// Package evalstore records whether work was self-reported complete and
// whether it is on the default branch. Those are distinct facts (I6).
//
// Each id has its own append-only JSONL log under the store directory (I2, I3).
// Lines are only appended. A later New on the same directory replays them.
// The package does not start a process or open a socket (T1).
package evalstore

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Store is a directory of per-id append-only logs.
type Store struct {
	dir string
}

type line struct {
	ID              string `json:"id"`
	WorkerReported  bool   `json:"worker_reported"`
	OnDefaultBranch bool   `json:"on_default_branch"`
}

// New opens a store rooted at dir, creating dir if needed.
func New(dir string) (*Store, error) {
	if dir == "" {
		return nil, errors.New("evalstore: dir is required")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("evalstore: create dir: %w", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("evalstore: stat dir: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("evalstore: %s is not a directory", dir)
	}
	return &Store{dir: dir}, nil
}

// Record appends one observation for id. Earlier lines for id are left in place.
func (s *Store) Record(id string, workerReported bool, onDefaultBranch bool) error {
	path, err := s.logPath(id)
	if err != nil {
		return err
	}
	body, err := json.Marshal(line{
		ID:              id,
		WorkerReported:  workerReported,
		OnDefaultBranch: onDefaultBranch,
	})
	if err != nil {
		return fmt.Errorf("evalstore: encode %s: %w", id, err)
	}
	body = append(body, '\n')

	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("evalstore: open %s: %w", id, err)
	}
	_, werr := f.Write(body)
	serr := f.Sync()
	cerr := f.Close()
	if werr != nil {
		return fmt.Errorf("evalstore: append %s: %w", id, werr)
	}
	if serr != nil {
		return fmt.Errorf("evalstore: sync %s: %w", id, serr)
	}
	if cerr != nil {
		return fmt.Errorf("evalstore: close %s: %w", id, cerr)
	}
	return nil
}

// Load replays id's log and returns the latest observation.
// ok is false when id has no log yet. err is nil in that case.
func (s *Store) Load(id string) (workerReported bool, onDefaultBranch bool, ok bool, err error) {
	path, err := s.logPath(id)
	if err != nil {
		return false, false, false, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, false, false, nil
	}
	if err != nil {
		return false, false, false, fmt.Errorf("evalstore: read %s: %w", id, err)
	}
	if len(data) == 0 {
		return false, false, false, nil
	}
	if data[len(data)-1] != '\n' {
		return false, false, false, fmt.Errorf("evalstore: %s log does not end with a newline", id)
	}

	var latest line
	found := false
	for n, raw := range bytes.Split(data, []byte("\n")) {
		if len(raw) == 0 {
			continue
		}
		var rec line
		if err := json.Unmarshal(raw, &rec); err != nil {
			return false, false, false, fmt.Errorf("evalstore: parse %s line %d: %w", id, n+1, err)
		}
		if rec.ID != id {
			return false, false, false, fmt.Errorf("evalstore: %s line %d has id %q", id, n+1, rec.ID)
		}
		latest = rec
		found = true
	}
	if !found {
		return false, false, false, nil
	}
	return latest.WorkerReported, latest.OnDefaultBranch, true, nil
}

func (s *Store) logPath(id string) (string, error) {
	if err := validateID(id); err != nil {
		return "", err
	}
	path := filepath.Join(s.dir, id+".log")
	rel, err := filepath.Rel(s.dir, path)
	if err != nil {
		return "", fmt.Errorf("evalstore: locate %s: %w", id, err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("evalstore: id %q escapes the store directory", id)
	}
	return path, nil
}

func validateID(id string) error {
	if id == "" {
		return errors.New("evalstore: id is required")
	}
	if filepath.IsAbs(id) {
		return fmt.Errorf("evalstore: id %q must not be an absolute path", id)
	}
	if strings.ContainsAny(id, "/\\") {
		return fmt.Errorf("evalstore: id %q must not contain path separators", id)
	}
	if id == "." || id == ".." {
		return fmt.Errorf("evalstore: id %q must not be a path component", id)
	}
	for _, r := range id {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("evalstore: id %q must not contain control characters", id)
		}
	}
	return nil
}
