package sources

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/scullxbones/armature/internal/portfake"
)

func (l *Lifecycle) syncOneFromDisk(ctx context.Context, id string) syncResult {
	manifest, err := ReadManifest(portfake.IO(), l.manifestPath)
	if err != nil {
		return syncResult{ID: id, Error: fmt.Errorf("read manifest: %w", err)}
	}
	result := l.syncEntry(ctx, &manifest, id)
	if writeErr := l.writeManifest(manifest); writeErr != nil && result.Error == nil {
		result.Error = fmt.Errorf("write manifest: %w", writeErr)
	}
	return result
}

func (l *Lifecycle) verifyOneFromDisk(id string) verifyResult {
	manifest, err := ReadManifest(portfake.IO(), l.manifestPath)
	if err != nil {
		return verifyResult{ID: id, Status: VerifyError, Error: err}
	}
	return l.verifyEntry(&manifest, id)
}

func (l *Lifecycle) isFreshFromDisk(id string) (bool, error) {
	result := l.verifyOneFromDisk(id)
	if result.Error != nil {
		return false, result.Error
	}
	return result.Status == VerifyOK, nil
}

type MockProvider struct {
	data []byte
	err  error
}

func (m *MockProvider) Fetch(ctx context.Context, entry SourceEntry) ([]byte, error) {
	if m.err != nil {
		return nil, m.err
	}
	return m.data, nil
}

func (m *MockProvider) Type() string {
	return "mock"
}

type MockRegistry struct {
	providers map[string]provider
}

func (r *MockRegistry) ProviderForType(providerType string) (provider, error) {
	p, ok := r.providers[providerType]
	if !ok {
		return nil, errors.New("unknown provider type")
	}
	return p, nil
}

func TestDefaultProviderRegistry_ProviderForType(t *testing.T) {
	t.Parallel()
	r := &defaultProviderRegistry{}

	fs, err := r.ProviderForType("filesystem")
	if err != nil {
		t.Fatalf("filesystem: %v", err)
	}
	if _, ok := fs.(*filesystemProvider); !ok {
		t.Fatalf("filesystem: got %T, want *filesystemProvider", fs)
	}

	for _, typ := range []string{"confluence", "sharepoint"} {
		_, err := r.ProviderForType(typ)
		if err == nil {
			t.Fatalf("%s: expected not-configured error", typ)
		}
		if !strings.Contains(err.Error(), "not configured") {
			t.Fatalf("%s: got %v, want not configured", typ, err)
		}
	}

	_, err = r.ProviderForType("unknown")
	if err == nil {
		t.Fatal("unknown: expected error")
	}
	if !strings.Contains(err.Error(), "unknown provider type") {
		t.Fatalf("unknown: got %v", err)
	}
}

func TestLifecycleRegister_REQ_ARCHIMP_S18_T2(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	lc := NewLifecycle(portfake.IO(), dir)

	entry := SourceEntry{
		ID:           "test-1",
		URL:          "https://example.com/doc",
		Title:        "Test Document",
		ProviderType: "filesystem",
	}

	registered, err := lc.Register(entry)
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	if registered.ID != entry.ID {
		t.Errorf("ID mismatch: got %q, want %q", registered.ID, entry.ID)
	}

	retrieved, err := lc.Get(entry.ID)
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if retrieved.ID != entry.ID {
		t.Errorf("retrieved ID mismatch: got %q, want %q", retrieved.ID, entry.ID)
	}
}

func TestLifecycleSync_REQ_ARCHIMP_S18_T2(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	registry := &MockRegistry{
		providers: map[string]provider{
			"mock": &MockProvider{data: []byte("test content")},
		},
	}
	lc := newLifecycle(portfake.Disk{}, dir, registry, "", nil)

	entry := SourceEntry{
		ID:           "test-1",
		URL:          "https://example.com/doc",
		Title:        "Test Document",
		ProviderType: "mock",
	}
	_, err := lc.Register(entry)
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	ctx := context.Background()
	result := lc.syncOneFromDisk(ctx, "test-1")

	if result.Error != nil {
		t.Fatalf("Sync failed: %v", result.Error)
	}
	if result.ID != "test-1" {
		t.Errorf("result ID mismatch: got %q, want %q", result.ID, "test-1")
	}
	if result.Fingerprint == "" {
		t.Error("result Fingerprint is empty")
	}

	retrieved, err := lc.Get("test-1")
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if retrieved.Fingerprint != result.Fingerprint {
		t.Errorf("fingerprint mismatch: got %q, want %q", retrieved.Fingerprint, result.Fingerprint)
	}
	if retrieved.LastSynced.IsZero() {
		t.Error("LastSynced is zero")
	}
	if retrieved.SyncFailed {
		t.Error("SyncFailed should be false after successful sync")
	}
}

func TestLifecycleSync_UsesInjectedClock_REQ_NOCOMMENTS(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	registry := &MockRegistry{
		providers: map[string]provider{
			"mock": &MockProvider{data: []byte("clocked content")},
		},
	}
	lc := newLifecycle(portfake.Disk{}, dir, registry, "", nil)
	fixed := time.Date(2026, 9, 28, 17, 0, 0, 0, time.UTC)
	lc.now = fixed.Unix

	if _, err := lc.Register(SourceEntry{
		ID: "test-clock", URL: "https://example.com/doc", Title: "Clock Doc", ProviderType: "mock",
	}); err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	result := lc.syncOneFromDisk(context.Background(), "test-clock")
	if result.Error != nil {
		t.Fatalf("Sync failed: %v", result.Error)
	}
	if !result.LastSynced.Equal(fixed) {
		t.Errorf("result LastSynced: got %v, want %v", result.LastSynced, fixed)
	}
	retrieved, err := lc.Get("test-clock")
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if !retrieved.LastSynced.Equal(fixed) {
		t.Errorf("entry LastSynced: got %v, want %v", retrieved.LastSynced, fixed)
	}
}

func TestLifecycleSyncError_REQ_ARCHIMP_S18_T2(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	testErr := errors.New("fetch failed")
	registry := &MockRegistry{
		providers: map[string]provider{
			"mock": &MockProvider{err: testErr},
		},
	}
	lc := newLifecycle(portfake.Disk{}, dir, registry, "", nil)

	entry := SourceEntry{
		ID:           "test-1",
		URL:          "https://example.com/doc",
		Title:        "Test Document",
		ProviderType: "mock",
	}
	_, err := lc.Register(entry)
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	ctx := context.Background()
	result := lc.syncOneFromDisk(ctx, "test-1")

	if result.Error == nil {
		t.Fatal("expected Sync to fail but it didn't")
	}

	retrieved, err := lc.Get("test-1")
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if !retrieved.SyncFailed {
		t.Error("SyncFailed should be true after failed sync")
	}
}

func TestLifecycleSyncAll_REQ_ARCHIMP_S18_T2(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	registry := &MockRegistry{
		providers: map[string]provider{
			"mock": &MockProvider{data: []byte("test content")},
		},
	}
	lc := newLifecycle(portfake.Disk{}, dir, registry, "", nil)

	for i := 1; i <= 3; i++ {
		id := "test-" + string(rune(48+i))
		entry := SourceEntry{
			ID:           id,
			URL:          "https://example.com/doc" + string(rune(48+i)),
			Title:        "Test Document " + string(rune(48+i)),
			ProviderType: "mock",
		}
		_, err := lc.Register(entry)
		if err != nil {
			t.Fatalf("Register failed: %v", err)
		}
	}

	ctx := context.Background()
	results, err := lc.SyncAll(ctx)

	if err != nil {
		t.Fatalf("SyncAll failed: %v", err)
	}
	if len(results) != 3 {
		t.Errorf("expected 3 results, got %d", len(results))
	}

	for _, result := range results {
		if result.Error != nil {
			t.Errorf("sync result error for %q: %v", result.ID, result.Error)
		}
	}
}

func TestLifecycleVerify_REQ_ARCHIMP_S18_T2(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	registry := &MockRegistry{
		providers: map[string]provider{
			"mock": &MockProvider{data: []byte("test content")},
		},
	}
	lc := newLifecycle(portfake.Disk{}, dir, registry, "", nil)

	entry := SourceEntry{
		ID:           "test-1",
		URL:          "https://example.com/doc",
		Title:        "Test Document",
		ProviderType: "mock",
	}
	_, err := lc.Register(entry)
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	ctx := context.Background()
	syncResult := lc.syncOneFromDisk(ctx, "test-1")
	if syncResult.Error != nil {
		t.Fatalf("Sync failed: %v", syncResult.Error)
	}

	verifyResult := lc.verifyOneFromDisk("test-1")
	if verifyResult.Status != VerifyOK {
		t.Errorf("expected VerifyOK, got %v", verifyResult.Status)
	}
	if verifyResult.Error != nil {
		t.Errorf("Verify error: %v", verifyResult.Error)
	}
}

func TestLifecycleVerifyStale_REQ_ARCHIMP_S18_T2(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	registry := &MockRegistry{
		providers: map[string]provider{
			"mock": &MockProvider{data: []byte("test content")},
		},
	}
	lc := newLifecycle(portfake.Disk{}, dir, registry, "", nil)

	entry := SourceEntry{
		ID:           "test-1",
		URL:          "https://example.com/doc",
		Title:        "Test Document",
		ProviderType: "mock",
		SyncFailed:   true,
	}
	_, err := lc.Register(entry)
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	verifyResult := lc.verifyOneFromDisk("test-1")
	if verifyResult.Status != VerifyStale {
		t.Errorf("expected VerifyStale, got %v", verifyResult.Status)
	}
}

func TestLifecycleVerifyMissing_REQ_ARCHIMP_S18_T2(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	lc := NewLifecycle(portfake.IO(), dir)

	entry := SourceEntry{
		ID:           "test-1",
		URL:          "https://example.com/doc",
		Title:        "Test Document",
		ProviderType: "filesystem",
	}
	_, err := lc.Register(entry)
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	verifyResult := lc.verifyOneFromDisk("test-1")
	if verifyResult.Status != VerifyMissing {
		t.Errorf("expected VerifyMissing, got %v", verifyResult.Status)
	}
}

func TestLifecycleIsFresh_REQ_ARCHIMP_S18_T2(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	registry := &MockRegistry{
		providers: map[string]provider{
			"mock": &MockProvider{data: []byte("test content")},
		},
	}
	lc := newLifecycle(portfake.Disk{}, dir, registry, "", nil)

	entry := SourceEntry{
		ID:           "test-1",
		URL:          "https://example.com/doc",
		Title:        "Test Document",
		ProviderType: "mock",
	}
	_, err := lc.Register(entry)
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	ctx := context.Background()
	syncResult := lc.syncOneFromDisk(ctx, "test-1")
	if syncResult.Error != nil {
		t.Fatalf("Sync failed: %v", syncResult.Error)
	}

	fresh, err := lc.isFreshFromDisk("test-1")
	if err != nil {
		t.Fatalf("IsFresh failed: %v", err)
	}
	if !fresh {
		t.Error("expected IsFresh to return true")
	}
}

func TestLifecycleListAll_REQ_ARCHIMP_S18_T2(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	lc := NewLifecycle(portfake.IO(), dir)

	for i := 1; i <= 3; i++ {
		id := "test-" + string(rune(48+i))
		entry := SourceEntry{
			ID:           id,
			URL:          "https://example.com/doc" + string(rune(48+i)),
			Title:        "Test Document " + string(rune(48+i)),
			ProviderType: "filesystem",
		}
		_, err := lc.Register(entry)
		if err != nil {
			t.Fatalf("Register failed: %v", err)
		}
	}

	entries, err := lc.ListAll()
	if err != nil {
		t.Fatalf("ListAll failed: %v", err)
	}
	if len(entries) != 3 {
		t.Errorf("expected 3 entries, got %d", len(entries))
	}
}

func TestLifecycleGet_REQ_ARCHIMP_S18_T2(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	lc := NewLifecycle(portfake.IO(), dir)

	entry := SourceEntry{
		ID:           "test-1",
		URL:          "https://example.com/doc",
		Title:        "Test Document",
		ProviderType: "filesystem",
	}
	_, err := lc.Register(entry)
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	retrieved, err := lc.Get("test-1")
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if retrieved.ID != entry.ID {
		t.Errorf("ID mismatch: got %q, want %q", retrieved.ID, entry.ID)
	}
	if retrieved.URL != entry.URL {
		t.Errorf("URL mismatch: got %q, want %q", retrieved.URL, entry.URL)
	}
}

func TestLifecycleRoundTripJSON_REQ_ARCHIMP_S18_T2(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	lc := NewLifecycle(portfake.IO(), dir)

	entry := SourceEntry{
		ID:           "test-1",
		URL:          "https://example.com/doc",
		Title:        "Test Document",
		Fingerprint:  "abc123def456",
		LastSynced:   time.Date(2026, 1, 15, 12, 30, 45, 0, time.UTC),
		ProviderType: "confluence",
		SyncFailed:   false,
	}

	_, err := lc.Register(entry)
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	retrieved, err := lc.Get(entry.ID)
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}

	if retrieved.ID != entry.ID {
		t.Errorf("ID: got %q, want %q", retrieved.ID, entry.ID)
	}
	if retrieved.URL != entry.URL {
		t.Errorf("URL: got %q, want %q", retrieved.URL, entry.URL)
	}
	if retrieved.Title != entry.Title {
		t.Errorf("Title: got %q, want %q", retrieved.Title, entry.Title)
	}
	if retrieved.Fingerprint != entry.Fingerprint {
		t.Errorf("Fingerprint: got %q, want %q", retrieved.Fingerprint, entry.Fingerprint)
	}
	if !retrieved.LastSynced.Equal(entry.LastSynced) {
		t.Errorf("LastSynced: got %v, want %v", retrieved.LastSynced, entry.LastSynced)
	}
	if retrieved.ProviderType != entry.ProviderType {
		t.Errorf("ProviderType: got %q, want %q", retrieved.ProviderType, entry.ProviderType)
	}
	if retrieved.SyncFailed != entry.SyncFailed {
		t.Errorf("SyncFailed: got %v, want %v", retrieved.SyncFailed, entry.SyncFailed)
	}
}

func TestLifecycleVerifyChanged_REQ_ARCHIMP_S18_T2(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	registry := &MockRegistry{
		providers: map[string]provider{
			"mock": &MockProvider{data: []byte("original content")},
		},
	}
	lc := newLifecycle(portfake.Disk{}, dir, registry, "", nil)

	entry := SourceEntry{
		ID:           "changed-1",
		URL:          "https://example.com/doc",
		Title:        "Changing Document",
		ProviderType: "mock",
	}
	if _, err := lc.Register(entry); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if result := lc.syncOneFromDisk(context.Background(), entry.ID); result.Error != nil {
		t.Fatalf("Sync failed: %v", result.Error)
	}

	if err := WriteCache(portfake.IO(), dir, entry.ID, []byte("tampered content")); err != nil {
		t.Fatalf("WriteCache failed: %v", err)
	}

	result := lc.verifyOneFromDisk(entry.ID)
	if result.Status != VerifyChanged {
		t.Fatalf("expected VerifyChanged, got %v", result.Status)
	}
	if result.Stored == "" || result.Current == "" {
		t.Errorf("expected Stored and Current fingerprints populated, got stored=%q current=%q", result.Stored, result.Current)
	}
	if result.Stored == result.Current {
		t.Errorf("expected differing fingerprints, both were %q", result.Stored)
	}
}

func TestLifecycleSyncAll_PartialFailure_REQ_ARCHIMP_S18_T2(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	registry := &MockRegistry{
		providers: map[string]provider{
			"mock":    &MockProvider{data: []byte("good content")},
			"failing": &MockProvider{err: errors.New("fetch exploded")},
		},
	}
	lc := newLifecycle(portfake.Disk{}, dir, registry, "", nil)

	for id, provider := range map[string]string{"good-1": "mock", "bad-1": "failing"} {
		if _, err := lc.Register(SourceEntry{ID: id, URL: "https://example.com/" + id, Title: id, ProviderType: provider}); err != nil {
			t.Fatalf("Register %s failed: %v", id, err)
		}
	}

	results, err := lc.SyncAll(context.Background())
	if err != nil {
		t.Fatalf("SyncAll with partial success must return nil error, got: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 results, got %d", len(results))
	}
	var failures, successes int
	for _, r := range results {
		if r.Error != nil {
			failures++
		} else {
			successes++
		}
	}
	if failures != 1 || successes != 1 {
		t.Errorf("expected 1 failure and 1 success, got %d failures / %d successes", failures, successes)
	}
}

func TestLifecycleSyncAll_AllFail_REQ_ARCHIMP_S18_T2(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	registry := &MockRegistry{
		providers: map[string]provider{
			"failing": &MockProvider{err: errors.New("fetch exploded")},
		},
	}
	lc := newLifecycle(portfake.Disk{}, dir, registry, "", nil)

	for _, id := range []string{"bad-1", "bad-2"} {
		if _, err := lc.Register(SourceEntry{ID: id, URL: "https://example.com/" + id, Title: id, ProviderType: "failing"}); err != nil {
			t.Fatalf("Register %s failed: %v", id, err)
		}
	}

	results, err := lc.SyncAll(context.Background())
	if err == nil {
		t.Fatal("SyncAll with all sources failing must return an error")
	}
	if !strings.Contains(err.Error(), "all sources failed") {
		t.Errorf("error must mention all sources failed, got: %v", err)
	}
	if !strings.Contains(err.Error(), "bad-1") || !strings.Contains(err.Error(), "bad-2") {
		t.Errorf("error must include per-source detail, got: %v", err)
	}
	if len(results) != 2 {
		t.Errorf("expected 2 results, got %d", len(results))
	}
}

func TestLifecycleFilesystemProviderEndToEnd_REQ_ARCHIMP_S18_T2(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	srcFile := filepath.Join(t.TempDir(), "doc.md")
	if err := os.WriteFile(srcFile, []byte("# local doc\n"), 0o644); err != nil {
		t.Fatalf("write source file: %v", err)
	}

	lc := NewLifecycle(portfake.IO(), dir)
	if _, err := lc.Register(SourceEntry{ID: "fs-1", URL: srcFile, Title: "Local Doc", ProviderType: "filesystem"}); err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	result := lc.syncOneFromDisk(context.Background(), "fs-1")
	if result.Error != nil {
		t.Fatalf("Sync via FilesystemProvider failed: %v", result.Error)
	}
	if result.Fingerprint == "" {
		t.Error("expected non-empty fingerprint")
	}
	if result.ProviderType != "filesystem" {
		t.Errorf("expected ProviderType filesystem, got %q", result.ProviderType)
	}

	verify := lc.verifyOneFromDisk("fs-1")
	if verify.Status != VerifyOK {
		t.Errorf("expected VerifyOK after sync, got %v", verify.Status)
	}
	content, err := lc.Content("fs-1")
	if err != nil || string(content) != "# local doc\n" {
		t.Errorf("Content mismatch: %q err=%v", content, err)
	}
}

type MockFileCommitter struct {
	commits []struct {
		relPath string
		message string
	}
	commitErr error
}

func (m *MockFileCommitter) CommitWorktreeOp(relPath, message string) error {
	if m.commitErr != nil {
		return m.commitErr
	}
	m.commits = append(m.commits, struct {
		relPath string
		message string
	}{relPath, message})
	return nil
}

func TestLifecycleRegisterWithAutoCommit_REQ_LNGHZN_B1(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	worktreeDir := t.TempDir()
	fc := &MockFileCommitter{}

	lc := NewLifecycleWithCommitter(portfake.IO(), dir, worktreeDir, fc)

	entry := SourceEntry{
		ID:           "test-1",
		URL:          "https://example.com/doc",
		Title:        "Test Document",
		ProviderType: "filesystem",
	}

	_, err := lc.Register(entry)
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	if len(fc.commits) != 1 {
		t.Fatalf("expected 1 commit, got %d", len(fc.commits))
	}
	if fc.commits[0].message != "sources: update manifest.json" {
		t.Errorf("commit message mismatch: got %q", fc.commits[0].message)
	}
	if !strings.Contains(fc.commits[0].relPath, "manifest.json") {
		t.Errorf("commit relPath should contain manifest.json, got %q", fc.commits[0].relPath)
	}
}

func TestLifecycleSyncAllWithAutoCommit_REQ_LNGHZN_B1(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	worktreeDir := t.TempDir()
	fc := &MockFileCommitter{}

	registry := &MockRegistry{
		providers: map[string]provider{
			"mock": &MockProvider{data: []byte("test content")},
		},
	}
	lc := newLifecycle(portfake.Disk{}, dir, registry, worktreeDir, fc)

	entry := SourceEntry{
		ID:           "test-1",
		URL:          "https://example.com/doc",
		Title:        "Test Document",
		ProviderType: "mock",
	}
	_, err := lc.Register(entry)
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	fc.commits = nil

	ctx := context.Background()
	results, err := lc.SyncAll(ctx)
	if err != nil {
		t.Fatalf("SyncAll failed: %v", err)
	}
	if len(results) != 1 || results[0].Error != nil {
		t.Fatalf("SyncAll had unexpected result: %v", results[0].Error)
	}

	if len(fc.commits) != 2 {
		t.Fatalf("expected 2 commits (manifest + cache), got %d", len(fc.commits))
	}

	hasManifest := false
	hasCache := false
	for _, commit := range fc.commits {
		if strings.Contains(commit.relPath, "manifest.json") {
			hasManifest = true
			if commit.message != "sources: update manifest.json" {
				t.Errorf("manifest commit message mismatch: got %q", commit.message)
			}
		} else if strings.Contains(commit.relPath, ".cache") {
			hasCache = true
			if !strings.Contains(commit.message, "sources: update cache") {
				t.Errorf("cache commit message mismatch: got %q", commit.message)
			}
		}
	}

	if !hasManifest {
		t.Error("expected manifest.json commit")
	}
	if !hasCache {
		t.Error("expected cache file commit")
	}
}

func TestLifecycleSyncWithAutoCommit_REQ_LNGHZN_B1(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	worktreeDir := t.TempDir()
	fc := &MockFileCommitter{}

	registry := &MockRegistry{
		providers: map[string]provider{
			"mock": &MockProvider{data: []byte("test content")},
		},
	}
	lc := newLifecycle(portfake.Disk{}, dir, registry, worktreeDir, fc)

	entry := SourceEntry{
		ID:           "test-1",
		URL:          "https://example.com/doc",
		Title:        "Test Document",
		ProviderType: "mock",
	}
	_, err := lc.Register(entry)
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	fc.commits = nil

	ctx := context.Background()
	result := lc.syncOneFromDisk(ctx, "test-1")
	if result.Error != nil {
		t.Fatalf("Sync failed: %v", result.Error)
	}

	if len(fc.commits) != 2 {
		t.Fatalf("expected 2 commits (manifest + cache), got %d", len(fc.commits))
	}

	hasManifest := false
	hasCache := false
	for _, commit := range fc.commits {
		if strings.Contains(commit.relPath, "manifest.json") {
			hasManifest = true
			if commit.message != "sources: update manifest.json" {
				t.Errorf("manifest commit message mismatch: got %q", commit.message)
			}
		} else if strings.Contains(commit.relPath, ".cache") {
			hasCache = true
			if !strings.Contains(commit.message, "sources: update cache") {
				t.Errorf("cache commit message mismatch: got %q", commit.message)
			}
		}
	}

	if !hasManifest {
		t.Error("expected manifest.json commit")
	}
	if !hasCache {
		t.Error("expected cache file commit")
	}
}

func TestLifecycleNoAutoCommitWhenWorktreePathEmpty_REQ_LNGHZN_B1(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	fc := &MockFileCommitter{}

	lc := NewLifecycleWithCommitter(portfake.IO(), dir, "", fc)

	entry := SourceEntry{
		ID:           "test-1",
		URL:          "https://example.com/doc",
		Title:        "Test Document",
		ProviderType: "filesystem",
	}

	_, err := lc.Register(entry)
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	if len(fc.commits) != 0 {
		t.Fatalf("expected no commits in single-branch mode, got %d", len(fc.commits))
	}
}
