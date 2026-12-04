// Package evalstore persists two independent facts for an id: whether a worker
// reported completion, and whether that work is confirmed on the default branch.
//
// Each id owns one append-only log, <dir>/<id>.log, so two ids never share a
// file. Record only appends a positional JSON line. Load replays that file and
// returns the latest line. A later New(dir) reads the same files. The package
// does not open a database, listen, or start a process.
package evalstore

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const opRecord = "record"

// Store is a directory of per-id append-only logs.
type Store struct {
	dir string
}

// New opens a store rooted at dir, creating dir when needed.
// An empty dir is rejected. Existing log bytes are left untouched.
func New(dir string) (*Store, error) {
	if dir == "" {
		return nil, errors.New("evalstore: dir is empty")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("evalstore: mkdir: %w", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("evalstore: stat: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("evalstore: %s is not a directory", dir)
	}
	return &Store{dir: dir}, nil
}

// Record appends one observation for id. It does not rewrite earlier lines.
// A later Record for the same id wins on Load; both lines stay in the log.
func (s *Store) Record(id string, workerReported bool, onDefaultBranch bool) error {
	path, err := s.logPath(id)
	if err != nil {
		return err
	}
	line, err := json.Marshal([]any{opRecord, id, workerReported, onDefaultBranch})
	if err != nil {
		return fmt.Errorf("evalstore: encode: %w", err)
	}
	line = append(line, '\n')

	// G304: path is a validated id plus a fixed suffix, kept inside the store directory.
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // G304: validated id under store dir
	if err != nil {
		return fmt.Errorf("evalstore: open log: %w", err)
	}
	_, werr := f.Write(line)
	serr := f.Sync()
	cerr := f.Close()
	if werr != nil {
		return fmt.Errorf("evalstore: append: %w", werr)
	}
	if serr != nil {
		return fmt.Errorf("evalstore: sync: %w", serr)
	}
	if cerr != nil {
		return fmt.Errorf("evalstore: close: %w", cerr)
	}
	return nil
}

// Load replays id's log and returns the latest flags.
// ok is false when id has no log. A malformed line returns err.
func (s *Store) Load(id string) (workerReported bool, onDefaultBranch bool, ok bool, err error) {
	path, err := s.logPath(id)
	if err != nil {
		return false, false, false, err
	}
	f, err := os.Open(path) //nolint:gosec // G304: validated id under store dir
	if err != nil {
		if os.IsNotExist(err) {
			return false, false, false, nil
		}
		return false, false, false, fmt.Errorf("evalstore: open log: %w", err)
	}
	workerReported, onDefaultBranch, ok, err = readLog(f, id)
	cerr := f.Close()
	if err != nil {
		return false, false, false, err
	}
	if cerr != nil {
		return false, false, false, fmt.Errorf("evalstore: close: %w", cerr)
	}
	return workerReported, onDefaultBranch, ok, nil
}

func (s *Store) logPath(id string) (string, error) {
	if !validID(id) {
		return "", fmt.Errorf("evalstore: invalid id %q", id)
	}
	return filepath.Join(s.dir, id+".log"), nil
}

func validID(id string) bool {
	if id == "" || len(id) > 200 || id == "." || id == ".." {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '-' || r == '_' || r == '.' || r == '+':
		default:
			return false
		}
	}
	return true
}

func readLog(f *os.File, id string) (bool, bool, bool, error) {
	sc := bufio.NewScanner(f)
	var (
		workerReported  bool
		onDefaultBranch bool
		found           bool
		lineNo          int
	)
	for sc.Scan() {
		lineNo++
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		recID, recWR, recOnDefault, err := decodeRecord(line)
		if err != nil {
			return false, false, false, fmt.Errorf("evalstore: line %d: %w", lineNo, err)
		}
		if recID != id {
			return false, false, false, fmt.Errorf("evalstore: line %d id %q", lineNo, recID)
		}
		workerReported = recWR
		onDefaultBranch = recOnDefault
		found = true
	}
	if err := sc.Err(); err != nil {
		return false, false, false, fmt.Errorf("evalstore: read log: %w", err)
	}
	return workerReported, onDefaultBranch, found, nil
}

func decodeRecord(line []byte) (string, bool, bool, error) {
	var fields []json.RawMessage
	if err := json.Unmarshal(line, &fields); err != nil {
		return "", false, false, fmt.Errorf("decode: %w", err)
	}
	if len(fields) < 4 {
		return "", false, false, errors.New("record has fewer than 4 positions")
	}
	var op string
	if err := json.Unmarshal(fields[0], &op); err != nil {
		return "", false, false, fmt.Errorf("op: %w", err)
	}
	if op != opRecord {
		return "", false, false, fmt.Errorf("unknown op %q", op)
	}
	var recID string
	if err := json.Unmarshal(fields[1], &recID); err != nil {
		return "", false, false, fmt.Errorf("id: %w", err)
	}
	if recID == "" {
		return "", false, false, errors.New("id is empty")
	}
	var workerReported bool
	if err := json.Unmarshal(fields[2], &workerReported); err != nil {
		return "", false, false, fmt.Errorf("worker reported: %w", err)
	}
	var onDefaultBranch bool
	if err := json.Unmarshal(fields[3], &onDefaultBranch); err != nil {
		return "", false, false, fmt.Errorf("on default branch: %w", err)
	}
	return recID, workerReported, onDefaultBranch, nil
}
