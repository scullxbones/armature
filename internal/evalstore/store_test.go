package evalstore

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReopenReadsRecordedID(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	store, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	const id = "task-1"
	if err := store.Record(id, true, false); err != nil {
		t.Fatalf("Record: %v", err)
	}

	reopened, err := New(dir)
	if err != nil {
		t.Fatalf("New reopen: %v", err)
	}
	workerReported, onDefaultBranch, ok, err := reopened.Load(id)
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

func TestLoadMissingID(t *testing.T) {
	t.Parallel()

	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	workerReported, onDefaultBranch, ok, err := store.Load("absent")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if ok || workerReported || onDefaultBranch {
		t.Fatalf("Load = (%v, %v, %v), want (false, false, false)", workerReported, onDefaultBranch, ok)
	}
}

func TestRecordAppendsLatestObservation(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	store, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	const id = "task-2"
	if err := store.Record(id, true, false); err != nil {
		t.Fatalf("Record first: %v", err)
	}
	if err := store.Record(id, true, true); err != nil {
		t.Fatalf("Record second: %v", err)
	}

	reopened, err := New(dir)
	if err != nil {
		t.Fatalf("New reopen: %v", err)
	}
	workerReported, onDefaultBranch, ok, err := reopened.Load(id)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !ok || !workerReported || !onDefaultBranch {
		t.Fatalf("Load = (%v, %v, %v), want (true, true, true)", workerReported, onDefaultBranch, ok)
	}

	body, err := os.ReadFile(filepath.Join(dir, id+".log"))
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	lines := strings.Split(strings.TrimSuffix(string(body), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("log lines = %d, want 2", len(lines))
	}
	if lines[0] != `["record","task-2",true,false]` {
		t.Fatalf("first line = %s", lines[0])
	}
	if lines[1] != `["record","task-2",true,true]` {
		t.Fatalf("second line = %s", lines[1])
	}
}

func TestFlagsStayIndependent(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	store, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := store.Record("only-default", false, true); err != nil {
		t.Fatalf("Record: %v", err)
	}
	if err := store.Record("only-reported", true, false); err != nil {
		t.Fatalf("Record second id: %v", err)
	}
	reopened, err := New(dir)
	if err != nil {
		t.Fatalf("New reopen: %v", err)
	}
	workerReported, onDefaultBranch, ok, err := reopened.Load("only-default")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !ok || workerReported || !onDefaultBranch {
		t.Fatalf("Load = (%v, %v, %v), want (false, true, true)", workerReported, onDefaultBranch, ok)
	}
	workerReported, onDefaultBranch, ok, err = reopened.Load("only-reported")
	if err != nil {
		t.Fatalf("Load second: %v", err)
	}
	if !ok || !workerReported || onDefaultBranch {
		t.Fatalf("Load second = (%v, %v, %v), want (true, false, true)", workerReported, onDefaultBranch, ok)
	}
	for _, name := range []string{"only-default.log", "only-reported.log"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("Stat %s: %v", name, err)
		}
	}
}

func TestEmptyIDRejected(t *testing.T) {
	t.Parallel()

	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := store.Record("", true, true); err == nil {
		t.Fatal("Record empty id succeeded")
	}
	if _, _, _, err := store.Load(""); err == nil {
		t.Fatal("Load empty id succeeded")
	}
}

func TestNewRequiresDirectory(t *testing.T) {
	t.Parallel()

	if _, err := New(""); err == nil {
		t.Fatal("New empty dir succeeded")
	}
}

func TestLoadCorruptLine(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	store, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	const id = "task-corrupt"
	if err := store.Record(id, false, false); err != nil {
		t.Fatalf("Record: %v", err)
	}
	path := filepath.Join(dir, id+".log")
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	if _, err := f.WriteString("{not-json}\n"); err != nil {
		t.Fatalf("WriteString: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, _, _, err := store.Load(id); err == nil {
		t.Fatal("Load corrupt log succeeded")
	}
}

func TestRejectsPathSeparatorID(t *testing.T) {
	t.Parallel()

	store, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := store.Record("../escape", true, true); err == nil {
		t.Fatal("Record path id succeeded")
	}
}
