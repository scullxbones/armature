package sources

import (
	"testing"

	"github.com/scullxbones/armature/internal/portfake"
)

func TestWriteAndreadCache(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	data := []byte("cached content")

	if err := writeCache(portfake.IO(), dir, "entry-1", data); err != nil {
		t.Fatalf("writeCache: %v", err)
	}

	got, err := readCache(portfake.IO(), dir, "entry-1")
	if err != nil {
		t.Fatalf("readCache: %v", err)
	}
	if string(got) != string(data) {
		t.Errorf("readCache: got %q, want %q", string(got), string(data))
	}
}

func TestReadCache_Missing_ReturnsNil(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	got, err := readCache(portfake.IO(), dir, "nonexistent")
	if err != nil {
		t.Fatalf("readCache of missing entry returned error: %v", err)
	}
	if got != nil {
		t.Errorf("expected nil for missing cache, got %q", string(got))
	}
}

func TestManifestGet_NilEntries_ReturnsFalse(t *testing.T) {
	t.Parallel()
	var m manifest
	_, ok := m.get("any")
	if ok {
		t.Error("expected Get on nil-entries manifest to return false")
	}
}

func TestManifestGet_NotFound_ReturnsFalse(t *testing.T) {
	t.Parallel()
	m := manifest{}
	m.upsert(record{ID: "a", URL: "/a"})

	_, ok := m.get("b")
	if ok {
		t.Error("expected Get of missing ID to return false")
	}
}

func TestManifestGet_Found_ReturnsEntry(t *testing.T) {
	t.Parallel()
	m := manifest{}
	m.upsert(record{ID: "a", URL: "/a", Title: "Alpha"})

	got, ok := m.get("a")
	if !ok {
		t.Fatal("expected Get to return true for existing entry")
	}
	if got.Title != "Alpha" {
		t.Errorf("expected Title %q, got %q", "Alpha", got.Title)
	}
}

func TestWriteManifest_RoundTrip(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	m := manifest{}
	m.upsert(record{ID: "doc-1", URL: "/docs/1", Title: "Doc One"})

	if err := writeManifest(portfake.IO(), dir, m); err != nil {
		t.Fatalf("writeManifest: %v", err)
	}

	got, err := readManifest(portfake.IO(), dir)
	if err != nil {
		t.Fatalf("readManifest: %v", err)
	}
	entry, ok := got.get("doc-1")
	if !ok {
		t.Fatal("expected entry doc-1 in read manifest")
	}
	if entry.Title != "Doc One" {
		t.Errorf("expected Title %q, got %q", "Doc One", entry.Title)
	}
}
