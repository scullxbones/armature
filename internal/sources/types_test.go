package sources

import (
	"testing"
	"time"

	"github.com/scullxbones/armature/internal/gitoid"
)

func TestManifestGetByURL(t *testing.T) {
	t.Parallel()
	entry := record{
		ID:           "src-abc",
		URL:          "https://example.com/doc",
		Title:        "Example Document",
		ProviderType: "github",
	}

	var m manifest
	m.upsert(entry)

	got, ok := m.getByURL("https://example.com/doc")
	if !ok {
		t.Fatal("GetByURL: expected entry not found")
	}
	if got.ID != "src-abc" {
		t.Errorf("ID: got %q, want %q", got.ID, "src-abc")
	}

	_, ok = m.getByURL("https://example.com/other")
	if ok {
		t.Error("GetByURL: expected not found for unknown URL")
	}

	var empty manifest
	_, ok = empty.getByURL("https://example.com/doc")
	if ok {
		t.Error("GetByURL on empty manifest: expected not found")
	}
}

func TestManifestUnmarshalRejectsMalformedEntries(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		raw  string
	}{
		{name: "non_object_entry", raw: `{"entries":{"src":42}}`},
		{name: "garbage_last_synced", raw: `{"entries":{"src":{"last_synced":"garbage"}}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var m manifest
			if err := m.unmarshal([]byte(tc.raw)); err == nil {
				t.Fatalf("Unmarshal(%s) succeeded; json.RawMessage would skip this", tc.name)
			}
		})
	}
}

func TestManifestRoundTrip(t *testing.T) {
	t.Parallel()
	entry := record{
		ID:           "src-001",
		URL:          "https://example.com/doc",
		Title:        "Example Document",
		Fingerprint:  gitoid.PadSHA256("abc123"),
		LastSynced:   time.Date(2026, 3, 19, 12, 0, 0, 0, time.UTC),
		ProviderType: "github",
	}

	var m1 manifest
	m1.upsert(entry)

	data, err := m1.marshal()
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	var m2 manifest
	if err := m2.unmarshal(data); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}

	got, ok := m2.get(entry.ID)
	if !ok {
		t.Fatalf("Get(%q): entry not found after round-trip", entry.ID)
	}
	if got.ID != entry.ID {
		t.Errorf("ID: got %q, want %q", got.ID, entry.ID)
	}
	if got.URL != entry.URL {
		t.Errorf("URL: got %q, want %q", got.URL, entry.URL)
	}
	if got.Title != entry.Title {
		t.Errorf("Title: got %q, want %q", got.Title, entry.Title)
	}
	if got.Fingerprint != entry.Fingerprint {
		t.Errorf("Fingerprint: got %q, want %q", got.Fingerprint, entry.Fingerprint)
	}
	if !got.LastSynced.Equal(entry.LastSynced) {
		t.Errorf("LastSynced: got %v, want %v", got.LastSynced, entry.LastSynced)
	}
	if got.ProviderType != entry.ProviderType {
		t.Errorf("ProviderType: got %q, want %q", got.ProviderType, entry.ProviderType)
	}
}
