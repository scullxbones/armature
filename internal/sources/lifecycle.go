package sources

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/scullxbones/armature/internal/clock"
	"github.com/scullxbones/armature/internal/ports"
)

type lifecycle struct {
	manifestPath  string
	provider      providerRegistry
	fileCommitter worktreeCommitter
	worktreePath  string
	now           clock.Clock
	fs            ports.FS
}

func (l *lifecycle) io() ports.IO { return ports.IO{FS: l.fs} }

type providerRegistry interface {
	ProviderForType(providerType string) (provider, error)
}

type defaultProviderRegistry struct{ fs ports.FS }

func (r *defaultProviderRegistry) ProviderForType(providerType string) (provider, error) {
	switch providerType {
	case "filesystem":
		return &filesystemProvider{fs: r.fs}, nil
	case "confluence":
		return nil, fmt.Errorf("provider %q not configured: base URL and credentials are required", providerType)
	case "sharepoint":
		return nil, fmt.Errorf("provider %q not configured: base URL and credentials are required", providerType)
	default:
		return nil, fmt.Errorf("unknown provider type %q", providerType)
	}
}

// openLifecycle creates a new source lifecycle manager.
// manifestPath is the directory where manifest.json and cache files are stored.
func openLifecycle(pio ports.IO, manifestPath string) *lifecycle {
	return newLifecycle(pio.FS, manifestPath, &defaultProviderRegistry{fs: pio.FS}, "", nil)
}

// Pass worktreePath="" to disable auto-commit.
func openLifecycleWithCommitter(pio ports.IO, manifestPath, worktreePath string, fc worktreeCommitter) *lifecycle {
	return newLifecycle(pio.FS, manifestPath, &defaultProviderRegistry{fs: pio.FS}, worktreePath, fc)
}

func newLifecycle(fs ports.FS, manifestPath string, registry providerRegistry, worktreePath string, fc worktreeCommitter) *lifecycle {
	return &lifecycle{
		manifestPath:  manifestPath,
		provider:      registry,
		fileCommitter: fc,
		worktreePath:  worktreePath,
		now:           clock.System,
		fs:            fs,
	}
}

func (l *lifecycle) register(entry record) (record, error) {
	manifest, err := readManifest(l.io(), l.manifestPath)
	if err != nil {
		return record{}, fmt.Errorf("read manifest: %w", err)
	}

	manifest.upsert(entry)

	if err := l.writeManifest(manifest); err != nil {
		return record{}, fmt.Errorf("write manifest: %w", err)
	}

	return entry, nil
}

type syncResult struct {
	ID           string
	Fingerprint  string
	ProviderType string
	LastSynced   time.Time
	Error        error
}

func (l *lifecycle) syncEntry(ctx context.Context, manifest *manifest, id string) syncResult {
	entry, ok := manifest.get(id)
	if !ok {
		return syncResult{
			ID:    id,
			Error: fmt.Errorf("source %q not found in manifest", id),
		}
	}
	providerType := entry.ProviderType

	provider, err := l.provider.ProviderForType(entry.ProviderType)
	if err != nil {
		entry.SyncFailed = true
		manifest.upsert(*entry)
		return syncResult{
			ID:           id,
			ProviderType: providerType,
			Error:        err,
		}
	}

	data, err := provider.Fetch(ctx, *entry)
	if err != nil {
		entry.SyncFailed = true
		manifest.upsert(*entry)
		return syncResult{
			ID:           id,
			ProviderType: providerType,
			Error:        fmt.Errorf("fetch: %w", err),
		}
	}

	fp := fingerprint(data)

	if err := l.writeCache(id, data); err != nil {
		entry.SyncFailed = true
		manifest.upsert(*entry)
		return syncResult{
			ID:           id,
			ProviderType: providerType,
			Error:        fmt.Errorf("write cache: %w", err),
		}
	}

	entry.Fingerprint = fp
	entry.LastSynced = l.syncedAt()
	entry.SyncFailed = false
	manifest.upsert(*entry)

	return syncResult{
		ID:           id,
		Fingerprint:  fp,
		ProviderType: providerType,
		LastSynced:   entry.LastSynced,
	}
}

func (l *lifecycle) syncedAt() time.Time {
	now := l.now
	if now == nil {
		now = clock.System
	}
	return time.Unix(now(), 0).UTC()
}

// SyncAll synchronizes all sources in the manifest.
// Returns a slice of results (one per source) and a combined error if all sources failed.
func (l *lifecycle) syncAll(ctx context.Context) ([]syncResult, error) {
	manifest, err := readManifest(l.io(), l.manifestPath)
	if err != nil {
		return nil, fmt.Errorf("read manifest: %w", err)
	}

	var results []syncResult
	successCount := 0

	for id := range manifest.Entries {
		result := l.syncEntry(ctx, &manifest, id)
		results = append(results, result)
		if result.Error == nil {
			successCount++
		}
	}

	if writeErr := l.writeManifest(manifest); writeErr != nil {
		return results, fmt.Errorf("write manifest: %w", writeErr)
	}

	if successCount == 0 && len(manifest.Entries) > 0 {
		details := make([]string, 0, len(results))
		for _, r := range results {
			details = append(details, fmt.Sprintf("%s: %v", r.ID, r.Error))
		}
		return results, fmt.Errorf("all sources failed to sync: %s", strings.Join(details, "; "))
	}

	return results, nil
}

type verifyResult struct {
	ID      string
	Status  verifyStatus
	Stored  string
	Current string
	Error   error
}

// verify* values are the freshness outcomes verifyAll reports.
type verifyStatus string

const (
	verifyOK      verifyStatus = "OK"
	verifyChanged verifyStatus = "CHANGED"
	verifyMissing verifyStatus = "MISSING"
	verifyStale   verifyStatus = "STALE"
	verifyError   verifyStatus = "ERROR"
)

func (l *lifecycle) verifyEntry(manifest *manifest, id string) verifyResult {
	entry, ok := manifest.get(id)
	if !ok {
		return verifyResult{
			ID:     id,
			Status: verifyError,
			Error:  fmt.Errorf("source %q not found in manifest", id),
		}
	}

	if entry.SyncFailed {
		return verifyResult{
			ID:     id,
			Status: verifyStale,
			Stored: entry.Fingerprint,
		}
	}

	data, err := readCache(l.io(), l.manifestPath, id)
	if err != nil {
		return verifyResult{
			ID:     id,
			Status: verifyError,
			Stored: entry.Fingerprint,
			Error:  err,
		}
	}

	if data == nil {
		return verifyResult{
			ID:     id,
			Status: verifyMissing,
			Stored: entry.Fingerprint,
		}
	}

	currentFP := fingerprint(data)
	if currentFP == entry.Fingerprint {
		return verifyResult{
			ID:      id,
			Status:  verifyOK,
			Stored:  entry.Fingerprint,
			Current: currentFP,
		}
	}

	return verifyResult{
		ID:      id,
		Status:  verifyChanged,
		Stored:  entry.Fingerprint,
		Current: currentFP,
	}
}

// VerifyAll checks freshness of all sources in the manifest.
// Returns a slice of results and an error if any source is not OK.
func (l *lifecycle) verifyAll() ([]verifyResult, error) {
	manifest, err := readManifest(l.io(), l.manifestPath)
	if err != nil {
		return nil, fmt.Errorf("read manifest: %w", err)
	}

	var results []verifyResult
	allOK := true

	for id := range manifest.Entries {
		result := l.verifyEntry(&manifest, id)
		results = append(results, result)
		if result.Status != verifyOK {
			allOK = false
		}
	}

	if !allOK {
		return results, fmt.Errorf("one or more sources have changed or are missing")
	}

	return results, nil
}

func (l *lifecycle) listAll() ([]record, error) {
	manifest, err := readManifest(l.io(), l.manifestPath)
	if err != nil {
		return nil, fmt.Errorf("read manifest: %w", err)
	}

	entries := make([]record, 0, len(manifest.Entries))
	for _, e := range manifest.Entries {
		entries = append(entries, e)
	}

	return entries, nil
}

// Content returns the cached content for a source, verifying the source is
// registered before reading its cache file. Returns nil if no cache exists.
func (l *lifecycle) content(id string) ([]byte, error) {
	if _, err := l.get(id); err != nil {
		return nil, err
	}
	return readCache(l.io(), l.manifestPath, id)
}

func (l *lifecycle) get(id string) (*record, error) {
	return l.entryFromManifest(func(m manifest) (*record, bool) {
		return m.get(id)
	}, fmt.Sprintf("source %q not found", id))
}

func (l *lifecycle) getByURL(url string) (*record, error) {
	return l.entryFromManifest(func(m manifest) (*record, bool) {
		return m.getByURL(url)
	}, fmt.Sprintf("source with URL %q not found", url))
}

func (l *lifecycle) entryFromManifest(find func(manifest) (*record, bool), notFound string) (*record, error) {
	manifest, err := readManifest(l.io(), l.manifestPath)
	if err != nil {
		return nil, fmt.Errorf("read manifest: %w", err)
	}
	entry, ok := find(manifest)
	if !ok {
		return nil, errors.New(notFound)
	}
	return entry, nil
}

func (l *lifecycle) writeManifest(manifest manifest) error {
	if l.fileCommitter != nil && l.worktreePath != "" {
		return writeManifestAndCommit(l.io(), l.manifestPath, l.worktreePath, manifest, l.fileCommitter)
	}
	return writeManifest(l.io(), l.manifestPath, manifest)
}

func (l *lifecycle) writeCache(id string, data []byte) error {
	if l.fileCommitter != nil && l.worktreePath != "" {
		return writeCacheAndCommit(l.io(), l.manifestPath, l.worktreePath, id, data, l.fileCommitter)
	}
	return writeCache(l.io(), l.manifestPath, id, data)
}
