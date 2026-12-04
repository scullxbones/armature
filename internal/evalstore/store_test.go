package evalstore

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRecordReopenLoad(t *testing.T) {
	dir := t.TempDir()

	s, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := s.Record("task-1", true, false); err != nil {
		t.Fatalf("Record: %v", err)
	}
	before, err := os.ReadFile(filepath.Join(dir, logName))
	if err != nil {
		t.Fatalf("read log: %v", err)
	}

	if err := s.Record("task-1", true, true); err != nil {
		t.Fatalf("Record update: %v", err)
	}
	after, err := os.ReadFile(filepath.Join(dir, logName))
	if err != nil {
		t.Fatalf("read log after second record: %v", err)
	}
	if !bytes.HasPrefix(after, before) {
		t.Fatalf("log was rewritten:\nbefore %q\nafter %q", before, after)
	}

	reopened, err := New(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	workerReported, onDefault, ok, err := reopened.Load("task-1")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !ok {
		t.Fatal("Load ok=false for recorded id")
	}
	if !workerReported || !onDefault {
		t.Fatalf("flags = %v %v, want true true", workerReported, onDefault)
	}

	workerReported, onDefault, ok, err = reopened.Load("missing")
	if err != nil {
		t.Fatalf("Load missing: %v", err)
	}
	if ok || workerReported || onDefault {
		t.Fatalf("missing id = %v %v ok=%v", workerReported, onDefault, ok)
	}

	log := exec.Command("git", "rev-list", "--count", "HEAD")
	log.Dir = dir
	log.Env = gitEnv()
	out, err := log.CombinedOutput()
	if err != nil {
		t.Fatalf("git rev-list: %v: %s", err, out)
	}
	if string(bytes.TrimSpace(out)) != "2" {
		t.Fatalf("commit count %q, want 2", bytes.TrimSpace(out))
	}
}

func TestDistinctFlagsReopen(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := s.Record("reported-only", true, false); err != nil {
		t.Fatalf("Record reported-only: %v", err)
	}
	if err := s.Record("landed-only", false, true); err != nil {
		t.Fatalf("Record landed-only: %v", err)
	}

	reopened, err := New(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	workerReported, onDefault, ok, err := reopened.Load("reported-only")
	if err != nil || !ok || !workerReported || onDefault {
		t.Fatalf("reported-only = %v %v ok=%v err=%v", workerReported, onDefault, ok, err)
	}
	workerReported, onDefault, ok, err = reopened.Load("landed-only")
	if err != nil || !ok || workerReported || !onDefault {
		t.Fatalf("landed-only = %v %v ok=%v err=%v", workerReported, onDefault, ok, err)
	}
}

func TestEmptyID(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := s.Record("", true, true); err == nil {
		t.Fatal("expected error for empty id")
	}
}
