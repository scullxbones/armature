package evalstore

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadReopensRecordedID(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	store, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := store.Record("issue-1", true, false); err != nil {
		t.Fatalf("Record: %v", err)
	}

	reopened, err := New(dir)
	if err != nil {
		t.Fatalf("New again: %v", err)
	}
	workerReported, onDefault, ok, err := reopened.Load("issue-1")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !ok {
		t.Fatal("Load ok = false, want a recorded id")
	}
	if !workerReported {
		t.Fatal("workerReported = false, want true")
	}
	if onDefault {
		t.Fatal("onDefaultBranch = true, want false")
	}
}

func TestRecordAppendsAndLatestWins(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	store, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := store.Record("issue-2", false, false); err != nil {
		t.Fatalf("Record first: %v", err)
	}
	if err := store.Record("issue-2", false, true); err != nil {
		t.Fatalf("Record second: %v", err)
	}

	logPath := filepath.Join(dir, ".armature", "evalstore.log")
	body, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	lines := 0
	for _, b := range body {
		if b == '\n' {
			lines++
		}
	}
	if lines != 2 {
		t.Fatalf("log lines = %d, want 2 (append-only)", lines)
	}

	reopened, err := New(dir)
	if err != nil {
		t.Fatalf("New again: %v", err)
	}
	workerReported, onDefault, ok, err := reopened.Load("issue-2")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !ok || workerReported || !onDefault {
		t.Fatalf("Load = (%v, %v, %v), want (false, true, true)", workerReported, onDefault, ok)
	}
}

func TestLoadMissingID(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	workerReported, onDefault, ok, err := store.Load("absent")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if ok || workerReported || onDefault {
		t.Fatalf("Load = (%v, %v, %v), want zeros and ok false", workerReported, onDefault, ok)
	}
}

func TestNewAndRecordRejectEmpty(t *testing.T) {
	t.Parallel()
	if _, err := New("  "); err == nil {
		t.Fatal("New empty dir error = nil")
	}
	dir := t.TempDir()
	store, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := store.Record("  ", true, true); err == nil {
		t.Fatal("Record empty id error = nil")
	}
	if _, _, _, err := store.Load(" "); err == nil {
		t.Fatal("Load empty id error = nil")
	}
}
