package sources

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/scullxbones/armature/internal/ports"
)

// Add registers one source. worktree and fc are both empty when the manifest
// write should not be committed.
func Add(pio ports.IO, dir, worktree string, fc worktreeCommitter, id, url, title, provider string) error {
	_, err := openLifecycleWithCommitter(pio, dir, worktree, fc).register(record{
		ID:           id,
		URL:          url,
		Title:        title,
		ProviderType: provider,
	})
	return err
}

// Count is the number of sources in the manifest.
func Count(pio ports.IO, dir string) (int, error) {
	entries, err := openLifecycle(pio, dir).listAll()
	if err != nil {
		return 0, err
	}
	return len(entries), nil
}

// Sync fetches every source. lines and toStderr are paired. ids, fingerprints,
// and providers are the successes, in the same order as the stdout lines.
func Sync(
	ctx context.Context,
	pio ports.IO,
	dir, worktree string,
	fc worktreeCommitter,
) (lines []string, toStderr []bool, ids, fingerprints, providers []string, err error) {
	results, err := openLifecycleWithCommitter(pio, dir, worktree, fc).syncAll(ctx)
	for _, result := range results {
		if result.Error != nil {
			lines = append(lines, fmt.Sprintf("sync %s: %v", result.ID, result.Error))
			toStderr = append(toStderr, true)
			continue
		}
		lines = append(lines, fmt.Sprintf("synced %s  fp=%s", result.ID, prefix(result.Fingerprint)))
		toStderr = append(toStderr, false)
		ids = append(ids, result.ID)
		fingerprints = append(fingerprints, result.Fingerprint)
		providers = append(providers, result.ProviderType)
	}
	return lines, toStderr, ids, fingerprints, providers, err
}

// Verify reports one stdout line per source. A non-nil error means at least
// one source is not OK; the lines are still the report.
func Verify(pio ports.IO, dir string) ([]string, error) {
	results, err := openLifecycle(pio, dir).verifyAll()
	if results == nil {
		return nil, err
	}
	lines := make([]string, 0, len(results))
	for _, result := range results {
		if result.Error != nil {
			lines = append(lines, fmt.Sprintf("%-40s  ERROR  %v", result.ID, result.Error))
			continue
		}
		if result.Status == verifyOK {
			lines = append(lines, fmt.Sprintf("%-40s  OK", result.ID))
			continue
		}
		if result.Status == verifyStale {
			lines = append(lines, fmt.Sprintf("%-40s  STALE  (cached content exists but last sync failed)", result.ID))
			continue
		}
		if result.Status == verifyMissing {
			lines = append(lines, fmt.Sprintf("%-40s  MISSING", result.ID))
			continue
		}
		if result.Status == verifyChanged {
			lines = append(lines, fmt.Sprintf("%-40s  CHANGED  (stored=%s actual=%s)",
				result.ID, prefix(result.Stored), prefix(result.Current)))
		}
	}
	return lines, err
}

// Lookup returns the URL of a source ID.
func Lookup(pio ports.IO, dir, id string) (string, error) {
	entry, err := openLifecycle(pio, dir).get(id)
	if err != nil {
		return "", err
	}
	return entry.URL, nil
}

// LookupByURL returns the ID and URL of the source registered at ref.
func LookupByURL(pio ports.IO, dir, ref string) (string, string, error) {
	entry, err := openLifecycle(pio, dir).getByURL(ref)
	if err != nil {
		return "", "", err
	}
	return entry.ID, entry.URL, nil
}

// Cache returns the cached bytes for a registered source. The bytes are nil
// when the source is registered and no cache file exists.
func Cache(pio ports.IO, dir, id string) ([]byte, error) {
	return openLifecycle(pio, dir).content(id)
}

// KnownIDs lists the source IDs in the manifest.
func KnownIDs(pio ports.IO, dir string) ([]string, error) {
	entries, err := openLifecycle(pio, dir).listAll()
	if err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		ids = append(ids, entry.ID)
	}
	return ids, nil
}

// Membership is the set of source IDs in manifest JSON. Malformed bytes
// return the decode error.
func Membership(data []byte) (map[string]struct{}, error) {
	var m manifest
	if err := m.unmarshal(data); err != nil {
		return nil, err
	}
	ids := make(map[string]struct{}, len(m.Entries))
	for id := range m.Entries {
		ids[id] = struct{}{}
	}
	return ids, nil
}

// MergeMissing copies remote entries whose IDs are absent from the manifest
// already stored in dir.
func MergeMissing(pio ports.IO, dir string, remote []byte) error {
	local, err := readManifest(pio, dir)
	if err != nil {
		return err
	}
	var decoded manifest
	if err := decoded.unmarshal(remote); err != nil {
		return fmt.Errorf("parse remote sources/manifest.json: %w", err)
	}
	if local.Entries == nil {
		local.Entries = make(map[string]record)
	}
	for id, entry := range decoded.Entries {
		if _, exists := local.Entries[id]; exists {
			continue
		}
		local.Entries[id] = entry
	}
	return writeManifest(pio, dir, local)
}

// Put stores one manifest entry and, when cache is non-nil, its cache file.
func Put(pio ports.IO, dir, id, url, title, fingerprint, provider string, syncFailed bool, cache []byte) error {
	m, err := readManifest(pio, dir)
	if err != nil {
		return err
	}
	m.upsert(record{
		ID:           id,
		URL:          url,
		Title:        title,
		Fingerprint:  fingerprint,
		ProviderType: provider,
		SyncFailed:   syncFailed,
	})
	if err := writeManifest(pio, dir, m); err != nil {
		return err
	}
	if cache == nil {
		return nil
	}
	return writeCache(pio, dir, id, cache)
}

// StaleReview plans the operator review of sources that are not fresh.
// issueIDs, issueTitles, and links are aligned cite rows. message is the
// human sentence when nothing is stale. Otherwise report is the indented
// JSON object and the remaining slices are aligned with each stale source.
func StaleReview(
	pio ports.IO,
	dir string,
	issueIDs, issueTitles []string,
	links [][]string,
) (message string, report []byte, sourceIDs, summaries []string, citedIDs, citedTitles [][]string, err error) {
	cites := make([]cite, len(issueIDs))
	for i, id := range issueIDs {
		cites[i] = cite{ID: id, Title: issueTitles[i], Sources: links[i]}
	}
	results, err := openLifecycle(pio, dir).verifyAll()
	if err != nil && results == nil {
		return "", nil, nil, nil, nil, nil, fmt.Errorf("verify sources: %w", err)
	}
	plan, err := planStaleReview(results, cites)
	if err != nil {
		return "", nil, nil, nil, nil, nil, err
	}
	if len(plan.Items) == 0 {
		return plan.Message, nil, nil, nil, nil, nil, nil
	}
	for _, item := range plan.Items {
		sourceIDs = append(sourceIDs, item.SourceID)
		summaries = append(summaries, item.Summary)
		var ids, titles []string
		for _, issue := range item.Issues {
			ids = append(ids, issue.ID)
			titles = append(titles, issue.Title)
		}
		citedIDs = append(citedIDs, ids)
		citedTitles = append(citedTitles, titles)
	}
	return "", staleReport(plan.Items), sourceIDs, summaries, citedIDs, citedTitles, nil
}

// StaleNotes are the issue IDs and messages for decisions aligned with the
// stale sources. Code 1 is confirmed and code 2 is flagged.
func StaleNotes(sourceIDs, summaries []string, citedIDs [][]string, decisions []int, workerID string, now int64) (issueIDs, messages []string) {
	items := make([]reviewItem, len(sourceIDs))
	for i, sourceID := range sourceIDs {
		var issues []cited
		for _, id := range citedIDs[i] {
			issues = append(issues, cited{ID: id})
		}
		items[i] = reviewItem{SourceID: sourceID, Summary: summaries[i], Issues: issues} //nolint:gosec // G602: aligned with sourceIDs
	}
	for _, note := range planReviewNotes(items, decisions, workerID, now) {
		issueIDs = append(issueIDs, note.IssueID)
		messages = append(messages, note.Message)
	}
	return issueIDs, messages
}

func staleReport(items []reviewItem) []byte {
	type staleSource struct {
		SourceID      string   `json:"source_id"`
		ChangeSummary string   `json:"change_summary"`
		CitedIssues   []string `json:"cited_issues"`
	}
	rows := make([]staleSource, len(items))
	for i, item := range items {
		var ids []string
		for _, issue := range item.Issues {
			ids = append(ids, issue.ID)
		}
		rows[i] = staleSource{SourceID: item.SourceID, ChangeSummary: item.Summary, CitedIssues: ids}
	}
	data, err := json.MarshalIndent(map[string]any{
		"stale_sources": rows,
		"count":         len(rows),
	}, "", "  ")
	if err != nil {
		return nil
	}
	return data
}
