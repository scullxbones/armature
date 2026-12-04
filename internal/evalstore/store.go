// Package evalstore persists evaluation facts for later reads.
//
// Each store directory holds an append-only log at .armature/evalstore.log.
// Record never rewrites earlier lines. Load replays the log and returns the
// latest line for an id. A later New on the same directory sees those lines.
// workerReported and onDefaultBranch stay independent facts.
package evalstore

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const logName = "evalstore.log"

// Store reads and appends evaluation facts under a directory.
type Store struct {
	path string
}

type record struct {
	ID              string `json:"id"`
	WorkerReported  bool   `json:"worker_reported"`
	OnDefaultBranch bool   `json:"on_default_branch"`
}

// New opens the append-only log rooted at dir/.armature.
// It creates that directory when it is missing. It does not create the log
// file until the first Record.
func New(dir string) (*Store, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil, errors.New("evalstore: dir is required")
	}
	stateDir := filepath.Join(dir, ".armature")
	if err := os.MkdirAll(stateDir, 0o750); err != nil {
		return nil, fmt.Errorf("evalstore: create state dir: %w", err)
	}
	return &Store{path: filepath.Join(stateDir, logName)}, nil
}

// Record appends one observation for id.
// workerReported is self-reported completion. onDefaultBranch is presence on
// the default branch. Both are stored as given. History is not rewritten.
func (s *Store) Record(id string, workerReported bool, onDefaultBranch bool) error {
	if s == nil {
		return errors.New("evalstore: nil store")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return errors.New("evalstore: id is required")
	}
	line, err := json.Marshal(record{
		ID:              id,
		WorkerReported:  workerReported,
		OnDefaultBranch: onDefaultBranch,
	})
	if err != nil {
		return fmt.Errorf("evalstore: encode record: %w", err)
	}
	return appendLine(s.path, line)
}

// Load returns the latest observation for id.
// ok is false when the id has no record. A missing log is an empty history,
// not an error.
func (s *Store) Load(id string) (workerReported bool, onDefaultBranch bool, ok bool, err error) {
	if s == nil {
		return false, false, false, errors.New("evalstore: nil store")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return false, false, false, errors.New("evalstore: id is required")
	}

	f, err := os.Open(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, false, false, nil
		}
		return false, false, false, fmt.Errorf("evalstore: open log: %w", err)
	}
	defer func() {
		cerr := f.Close()
		if err == nil && cerr != nil {
			err = fmt.Errorf("evalstore: close log: %w", cerr)
		}
	}()

	latest, ok, err := latestRecord(f, id)
	if err != nil || !ok {
		return false, false, false, err
	}
	return latest.WorkerReported, latest.OnDefaultBranch, true, nil
}

func latestRecord(f *os.File, id string) (record, bool, error) {
	sc := bufio.NewScanner(f)
	var found record
	var have bool
	for sc.Scan() {
		raw := bytes.TrimSpace(sc.Bytes())
		if len(raw) == 0 {
			continue
		}
		var rec record
		if err := json.Unmarshal(raw, &rec); err != nil {
			return record{}, false, fmt.Errorf("evalstore: decode log: %w", err)
		}
		if rec.ID == id {
			found = rec
			have = true
		}
	}
	if err := sc.Err(); err != nil {
		return record{}, false, fmt.Errorf("evalstore: read log: %w", err)
	}
	return found, have, nil
}

func appendLine(path string, line []byte) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // G304: path is the store log under the caller directory
	if err != nil {
		return fmt.Errorf("evalstore: open log: %w", err)
	}
	payload := make([]byte, len(line)+1)
	copy(payload, line)
	payload[len(line)] = '\n'

	_, werr := f.Write(payload)
	serr := f.Sync()
	cerr := f.Close()
	if werr != nil {
		return fmt.Errorf("evalstore: append log: %w", werr)
	}
	if serr != nil {
		return fmt.Errorf("evalstore: sync log: %w", serr)
	}
	if cerr != nil {
		return fmt.Errorf("evalstore: close log: %w", cerr)
	}
	return nil
}
