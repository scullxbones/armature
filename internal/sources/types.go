// Package sources ingests external reference material (filesystem, Confluence, SharePoint)
// used to back citations, tracking manifest and freshness fingerprints.
package sources

import (
	"context"
	"encoding/json"
	"time"
)

type record struct {
	ID           string    `json:"id"`
	URL          string    `json:"url"`
	Title        string    `json:"title"`
	Fingerprint  string    `json:"fingerprint"`
	LastSynced   time.Time `json:"last_synced"`
	ProviderType string    `json:"provider_type"`
	SyncFailed   bool      `json:"sync_failed"`
}

type manifest struct {
	Entries map[string]record `json:"entries"`
}

func (m *manifest) get(id string) (*record, bool) {
	if m.Entries == nil {
		return nil, false
	}
	e, ok := m.Entries[id]
	if !ok {
		return nil, false
	}
	return &e, true
}

// GetByURL returns the first record whose URL matches the given value,
// along with a boolean indicating whether it was found.
func (m *manifest) getByURL(url string) (*record, bool) {
	if m.Entries == nil {
		return nil, false
	}
	for _, e := range m.Entries {
		if e.URL == url {
			entry := e
			return &entry, true
		}
	}
	return nil, false
}

func (m *manifest) upsert(entry record) {
	if m.Entries == nil {
		m.Entries = make(map[string]record)
	}
	m.Entries[entry.ID] = entry
}

func (m *manifest) marshal() ([]byte, error) {
	return json.Marshal(m)
}

func (m *manifest) unmarshal(data []byte) error {
	return json.Unmarshal(data, m)
}

type provider interface {
	Fetch(ctx context.Context, entry record) ([]byte, error)
	Type() string
}
