package evalstore

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReopen_LoadRecordedID(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := s.Record("task-1", true, false); err != nil {
		t.Fatalf("Record: %v", err)
	}

	reopened, err := New(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	workerReported, onDefaultBranch, ok, err := reopened.Load("task-1")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !ok {
		t.Fatal("Load ok = false, want true")
	}
	if !workerReported {
		t.Fatal("workerReported = false, want true")
	}
	if onDefaultBranch {
		t.Fatal("onDefaultBranch = true, want false")
	}
}

func TestLoad_MissingID(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	_, _, ok, err := s.Load("absent")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if ok {
		t.Fatal("Load ok = true, want false")
	}
}

func TestRecord_AppendOnlyKeepsPriorLine(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := s.Record("task-1", true, false); err != nil {
		t.Fatalf("first Record: %v", err)
	}
	before, err := os.ReadFile(filepath.Join(dir, "task-1.log"))
	if err != nil {
		t.Fatalf("read log: %v", err)
	}

	if err := s.Record("task-1", true, true); err != nil {
		t.Fatalf("second Record: %v", err)
	}
	after, err := os.ReadFile(filepath.Join(dir, "task-1.log"))
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	if !strings.HasPrefix(string(after), string(before)) {
		t.Fatalf("second Record rewrote history\nbefore: %s\nafter: %s", before, after)
	}

	reopened, err := New(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	workerReported, onDefaultBranch, ok, err := reopened.Load("task-1")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !ok || !workerReported || !onDefaultBranch {
		t.Fatalf("got workerReported=%v onDefaultBranch=%v ok=%v", workerReported, onDefaultBranch, ok)
	}
}

func TestRecord_DistinctFlags(t *testing.T) {
	dir := t.TempDir()
	s, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := s.Record("task-2", false, true); err != nil {
		t.Fatalf("Record: %v", err)
	}
	reopened, err := New(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	workerReported, onDefaultBranch, ok, err := reopened.Load("task-2")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !ok || workerReported || !onDefaultBranch {
		t.Fatalf("got workerReported=%v onDefaultBranch=%v ok=%v", workerReported, onDefaultBranch, ok)
	}
}

func TestRecord_RejectsPathID(t *testing.T) {
	s, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	for _, id := range []string{"", ".", "..", "a/b", `a\b`, "/abs"} {
		if err := s.Record(id, true, true); err == nil {
			t.Fatalf("Record(%q) err = nil, want error", id)
		}
	}
}
