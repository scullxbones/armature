// Package evalstore records whether work was self-reported complete and
// whether it is on the default branch. Those flags stay distinct.
//
// Records are append-only JSONL committed in a git repository rooted at dir.
// Nothing is rewritten, and the package does not start a server or daemon.
package evalstore

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const logName = "records.jsonl"

// Store is a git repository of append-only evaluation records.
type Store struct {
	dir string
}

type record struct {
	ID              string `json:"id"`
	WorkerReported  bool   `json:"worker_reported"`
	OnDefaultBranch bool   `json:"on_default_branch"`
}

// New opens the store at dir, creating the directory and its git repository
// when they are absent. A later New on the same directory sees committed records.
func New(dir string) (*Store, error) {
	if dir == "" {
		return nil, errors.New("evalstore: dir is empty")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("evalstore: mkdir: %w", err)
	}
	if err := ensureRepo(dir); err != nil {
		return nil, err
	}
	return &Store{dir: dir}, nil
}

// Record appends one observation and commits it. A repeated id appends a new
// line; earlier lines stay in the log.
func (s *Store) Record(id string, workerReported bool, onDefaultBranch bool) error {
	if id == "" {
		return errors.New("evalstore: id is empty")
	}
	if strings.ContainsAny(id, "\r\n") {
		return errors.New("evalstore: id contains a newline")
	}
	line, err := json.Marshal(record{
		ID:              id,
		WorkerReported:  workerReported,
		OnDefaultBranch: onDefaultBranch,
	})
	if err != nil {
		return fmt.Errorf("evalstore: encode: %w", err)
	}
	line = append(line, '\n')

	path := filepath.Join(s.dir, logName)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("evalstore: open log: %w", err)
	}
	if _, err := f.Write(line); err != nil {
		_ = f.Close() //nolint:errcheck // write error is returned; close is best-effort
		return fmt.Errorf("evalstore: append: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close() //nolint:errcheck // sync error is returned; close is best-effort
		return fmt.Errorf("evalstore: sync: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("evalstore: close: %w", err)
	}
	if err := git(s.dir, "add", "--", logName); err != nil {
		return err
	}
	return git(s.dir, "commit", "-m", "evalstore: record "+id)
}

// Load replays the log and returns the latest record for id.
// ok is false when id has never been recorded. A missing log is an empty store.
func (s *Store) Load(id string) (workerReported bool, onDefaultBranch bool, ok bool, err error) {
	path := filepath.Join(s.dir, logName)
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, false, false, nil
		}
		return false, false, false, fmt.Errorf("evalstore: open log: %w", err)
	}
	defer func() {
		if cerr := f.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("evalstore: close: %w", cerr)
		}
	}()

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	var latest record
	found := false
	lineNo := 0
	for sc.Scan() {
		lineNo++
		raw := bytes.TrimSpace(sc.Bytes())
		if len(raw) == 0 {
			continue
		}
		var rec record
		if err := json.Unmarshal(raw, &rec); err != nil {
			return false, false, false, fmt.Errorf("evalstore: line %d: %w", lineNo, err)
		}
		if rec.ID == id {
			latest = rec
			found = true
		}
	}
	if err := sc.Err(); err != nil {
		return false, false, false, fmt.Errorf("evalstore: read log: %w", err)
	}
	if !found {
		return false, false, false, nil
	}
	return latest.WorkerReported, latest.OnDefaultBranch, true, nil
}

func ensureRepo(dir string) error {
	info, err := os.Stat(filepath.Join(dir, ".git"))
	if err == nil && info.IsDir() {
		return nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("evalstore: stat git dir: %w", err)
	}
	return git(dir, "init", "-b", "main")
}

func git(dir string, args ...string) error {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = gitEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		return fmt.Errorf("evalstore: git %s: %w: %s", strings.Join(args, " "), err, msg)
	}
	return nil
}

func gitEnv() []string {
	src := os.Environ()
	env := make([]string, 0, len(src)+8)
	for _, e := range src {
		switch {
		case strings.HasPrefix(e, "GIT_DIR="),
			strings.HasPrefix(e, "GIT_WORK_TREE="),
			strings.HasPrefix(e, "GIT_INDEX_FILE="),
			strings.HasPrefix(e, "GIT_PREFIX="),
			strings.HasPrefix(e, "GIT_AUTHOR_"),
			strings.HasPrefix(e, "GIT_COMMITTER_"):
			continue
		default:
			env = append(env, e)
		}
	}
	env = append(env,
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=evalstore",
		"GIT_AUTHOR_EMAIL=evalstore@localhost",
		"GIT_COMMITTER_NAME=evalstore",
		"GIT_COMMITTER_EMAIL=evalstore@localhost",
	)
	return env
}
