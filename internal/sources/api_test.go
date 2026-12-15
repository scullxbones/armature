package sources

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/scullxbones/armature/internal/portfake"
	"github.com/stretchr/testify/require"
)

type commitSpy struct{ n int }

func (c *commitSpy) CommitWorktreeOp(string, string) error {
	c.n++
	return nil
}

func TestAddLookupCountAndKnownIDs(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	pio := portfake.IO()
	require.NoError(t, Add(pio, dir, "", nil, "id-1", "https://example.com/a", "Alpha", "filesystem"))

	url, err := Lookup(pio, dir, "id-1")
	require.NoError(t, err)
	require.Equal(t, "https://example.com/a", url)
	_, err = Lookup(pio, dir, "missing")
	require.Error(t, err)

	id, gotURL, err := LookupByURL(pio, dir, "https://example.com/a")
	require.NoError(t, err)
	require.Equal(t, "id-1", id)
	require.Equal(t, "https://example.com/a", gotURL)
	_, _, err = LookupByURL(pio, dir, "https://example.com/missing")
	require.Error(t, err)

	require.NoError(t, Put(pio, dir, "id-2", "https://example.com/b", "Beta", "fp", "filesystem", false, nil))
	n, err := Count(pio, dir)
	require.NoError(t, err)
	require.Equal(t, 2, n)
	ids, err := KnownIDs(pio, dir)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"id-1", "id-2"}, ids)

	blocked := filepath.Join(t.TempDir(), "not-a-directory")
	require.NoError(t, os.WriteFile(blocked, []byte("x"), 0o600))
	require.Error(t, Add(pio, blocked, "", nil, "id", "u", "t", "filesystem"))
	require.Error(t, Put(pio, blocked, "id", "", "", "", "", false, nil))
	readonly := t.TempDir()
	require.NoError(t, os.Chmod(readonly, 0o555))
	t.Cleanup(func() {
		if chmodErr := os.Chmod(readonly, 0o755); chmodErr != nil {
			t.Errorf("restore %s permissions: %v", readonly, chmodErr)
		}
	})
	require.Error(t, Put(pio, readonly, "id", "", "", "", "", false, []byte("x")))
	_, err = Count(pio, blocked)
	require.Error(t, err)
	_, err = KnownIDs(pio, blocked)
	require.Error(t, err)
}

func TestAddCommitsManifestWhenWorktreeIsSet(t *testing.T) {
	t.Parallel()
	worktree := t.TempDir()
	dir := filepath.Join(worktree, "sources")
	spy := &commitSpy{}
	require.NoError(t, Add(portfake.IO(), dir, worktree, spy, "id-1", "https://example.com/a", "Alpha", "filesystem"))
	require.Equal(t, 1, spy.n)
}

func TestPutCacheAndMembership(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	pio := portfake.IO()
	body := []byte("cached-body")
	require.NoError(t, Put(pio, dir, "doc", "https://example.com/doc", "Doc", "fp", "filesystem", false, body))
	got, err := Cache(pio, dir, "doc")
	require.NoError(t, err)
	require.Equal(t, body, got)

	require.NoError(t, Put(pio, dir, "bare", "", "", "", "", false, nil))
	got, err = Cache(pio, dir, "bare")
	require.NoError(t, err)
	require.Nil(t, got)
	_, err = Cache(pio, dir, "missing")
	require.Error(t, err)

	data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	require.NoError(t, err)
	ids, err := Membership(data)
	require.NoError(t, err)
	require.Equal(t, map[string]struct{}{"doc": {}, "bare": {}}, ids)

	ids, err = Membership([]byte(`{"entries":{}}`))
	require.NoError(t, err)
	require.Empty(t, ids)
	_, err = Membership([]byte(`{"entries":{"src":42}}`))
	require.Error(t, err)
}

func TestMergeMissingKeepsLocalAndRejectsBadJSON(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	pio := portfake.IO()
	require.NoError(t, Put(pio, dir, "local-id", "", "local-title", "", "", false, nil))
	remote := []byte(`{"entries":{"local-id":{"id":"local-id","title":"REMOTE"},"remote-id":{"id":"remote-id","title":"remote-title"}}}`)
	require.NoError(t, MergeMissing(pio, dir, remote))

	data, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	require.NoError(t, err)
	require.Contains(t, string(data), "local-title")
	require.NotContains(t, string(data), "REMOTE")
	ids, err := Membership(data)
	require.NoError(t, err)
	require.Equal(t, map[string]struct{}{"local-id": {}, "remote-id": {}}, ids)

	empty := t.TempDir()
	require.NoError(t, MergeMissing(pio, empty, []byte(`{"entries":{"only":{"id":"only","title":"solo"}}}`)))
	ids, err = Membership(mustRead(t, filepath.Join(empty, "manifest.json")))
	require.NoError(t, err)
	require.Equal(t, map[string]struct{}{"only": {}}, ids)

	err = MergeMissing(pio, dir, []byte(`{"entries":{"src":42}}`))
	require.Error(t, err)
	require.Contains(t, err.Error(), "parse remote sources/manifest.json")

	blocked := filepath.Join(t.TempDir(), "not-a-directory")
	require.NoError(t, os.WriteFile(blocked, []byte("x"), 0o600))
	require.Error(t, MergeMissing(pio, blocked, []byte(`{"entries":{}}`)))
}

func TestSyncAndVerifyLines(t *testing.T) {
	t.Parallel()
	pio := portfake.IO()
	body := []byte("hello-source")
	fp := fingerprint(body)

	dir := t.TempDir()
	src := filepath.Join(dir, "doc.md")
	require.NoError(t, os.WriteFile(src, body, 0o600))
	manifestDir := filepath.Join(dir, "sources")
	require.NoError(t, Add(pio, manifestDir, "", nil, "id-1", src, "Doc", "filesystem"))

	lines, toStderr, ids, fps, providers, err := Sync(context.Background(), pio, manifestDir, "", nil)
	require.NoError(t, err)
	require.Equal(t, []bool{false}, toStderr)
	require.Equal(t, []string{"id-1"}, ids)
	require.Equal(t, []string{fp}, fps)
	require.Equal(t, []string{"filesystem"}, providers)
	require.Equal(t, []string{"synced id-1  fp=" + prefix(fp)}, lines)

	verifyLines, err := Verify(pio, manifestDir)
	require.NoError(t, err)
	require.Equal(t, []string{fmt.Sprintf("%-40s  OK", "id-1")}, verifyLines)

	worktree := t.TempDir()
	src2 := filepath.Join(worktree, "doc.md")
	require.NoError(t, os.WriteFile(src2, body, 0o600))
	spy := &commitSpy{}
	syncDir := filepath.Join(worktree, "sources")
	require.NoError(t, Add(pio, syncDir, "", nil, "id-1", src2, "Doc", "filesystem"))
	_, _, _, _, _, err = Sync(context.Background(), pio, syncDir, worktree, spy)
	require.NoError(t, err)
	require.GreaterOrEqual(t, spy.n, 1)

	failDir := filepath.Join(t.TempDir(), "sources")
	require.NoError(t, Add(pio, failDir, "", nil, "id-1", filepath.Join(t.TempDir(), "missing.md"), "Doc", "filesystem"))
	failLines, failStderr, failIDs, _, _, err := Sync(context.Background(), pio, failDir, "", nil)
	require.Error(t, err)
	require.Empty(t, failIDs)
	require.Equal(t, []bool{true}, failStderr)
	require.Contains(t, failLines[0], "sync id-1:")
	require.Contains(t, failLines[0], "fetch")

	emptyLines, err := Verify(pio, t.TempDir())
	require.NoError(t, err)
	require.Empty(t, emptyLines)
}

func TestVerifyStatusLines(t *testing.T) {
	t.Parallel()
	pio := portfake.IO()

	changed := t.TempDir()
	body := []byte("x")
	require.NoError(t, Put(pio, changed, "src", "", "", "123456789abcdef", "", false, body))
	lines, err := Verify(pio, changed)
	require.Error(t, err)
	require.Equal(t, []string{fmt.Sprintf("%-40s  CHANGED  (stored=%s actual=%s)", "src", "12345678", prefix(fingerprint(body)))}, lines)

	missing := t.TempDir()
	require.NoError(t, Put(pio, missing, "src", "", "", "fp", "", false, nil))
	lines, err = Verify(pio, missing)
	require.Error(t, err)
	require.Equal(t, []string{fmt.Sprintf("%-40s  MISSING", "src")}, lines)

	stale := t.TempDir()
	require.NoError(t, Put(pio, stale, "src", "", "", "fp", "", true, nil))
	lines, err = Verify(pio, stale)
	require.Error(t, err)
	require.Equal(t, []string{fmt.Sprintf("%-40s  STALE  (cached content exists but last sync failed)", "src")}, lines)

	broken := t.TempDir()
	require.NoError(t, Put(pio, broken, "src", "", "", "fp", "", false, nil))
	require.NoError(t, os.Mkdir(filepath.Join(broken, "src.cache"), 0o755))
	lines, err = Verify(pio, broken)
	require.Error(t, err)
	require.Contains(t, lines[0], "ERROR")
	require.Contains(t, lines[0], "src")
}

func TestStaleReviewReportAndNotes(t *testing.T) {
	t.Parallel()
	pio := portfake.IO()

	emptyMessage, emptyReport, _, _, _, _, err := StaleReview(pio, t.TempDir(), nil, nil, nil)
	require.NoError(t, err)
	require.Equal(t, "No stale sources detected.", emptyMessage)
	require.Nil(t, emptyReport)

	fresh := t.TempDir()
	body := []byte("fresh")
	require.NoError(t, Put(pio, fresh, "src", "", "", fingerprint(body), "", false, body))
	message, report, _, _, _, _, err := StaleReview(pio, fresh, nil, nil, nil)
	require.NoError(t, err)
	require.Equal(t, "No stale sources detected.", message)
	require.Nil(t, report)

	changed := t.TempDir()
	require.NoError(t, Put(pio, changed, "src", "", "", "123456789abcdef", "", false, []byte("x")))
	message, report, sourceIDs, summaries, citedIDs, citedTitles, err := StaleReview(
		pio, changed, []string{"ISS-1"}, []string{"First"}, [][]string{{"other"}})
	require.NoError(t, err)
	require.Empty(t, message)
	require.Equal(t, []string{"src"}, sourceIDs)
	require.Contains(t, summaries[0], "fingerprint changed (stored: 12345678, current: ")
	require.Nil(t, citedIDs[0])
	require.Nil(t, citedTitles[0])
	var parsed map[string]any
	require.NoError(t, json.Unmarshal(report, &parsed))
	require.Equal(t, float64(1), parsed["count"])
	require.Contains(t, string(report), `"cited_issues": null`)

	cited := t.TempDir()
	require.NoError(t, Put(pio, cited, "src-b", "", "", "fp-b", "", true, nil))
	require.NoError(t, Put(pio, cited, "src-a", "", "", "fp-a", "", false, nil))
	_, _, sourceIDs, _, citedIDs, citedTitles, err = StaleReview(
		pio, cited,
		[]string{"B", "A"},
		[]string{"Second", "First"},
		[][]string{{"src-b", "src-b"}, {"src-a", "src-b"}},
	)
	require.NoError(t, err)
	require.Equal(t, []string{"src-a", "src-b"}, sourceIDs)
	require.Equal(t, [][]string{{"A"}, {"A", "B"}}, citedIDs)
	require.Equal(t, [][]string{{"First"}, {"First", "Second"}}, citedTitles)

	blocked := filepath.Join(t.TempDir(), "not-a-directory")
	require.NoError(t, os.WriteFile(blocked, []byte("x"), 0o600))
	_, _, _, _, _, _, err = StaleReview(pio, blocked, nil, nil, nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "verify sources")

	unreadable := t.TempDir()
	require.NoError(t, Put(pio, unreadable, "bad", "", "", "fp", "", false, nil))
	require.NoError(t, os.Mkdir(filepath.Join(unreadable, "bad.cache"), 0o755))
	_, _, _, _, _, _, err = StaleReview(pio, unreadable, nil, nil, nil)
	require.EqualError(t, err, "read cache for bad: reading cache file: read "+filepath.Join(unreadable, "bad.cache")+": is a directory")

	issueIDs, messages := StaleNotes(
		[]string{"src-a", "src-b", "src-c"},
		[]string{"no cache found", "last sync failed; cached content may be stale", "fingerprint changed (stored: a, current: b)"},
		[][]string{{"Z", "M"}, {"A"}, nil},
		[]int{1, 2, 0},
		"worker-1",
		1_700_000_000,
	)
	require.Equal(t, []string{"Z", "M", "A"}, issueIDs)
	require.Equal(t, []string{
		"stale-review: source src-a confirmed — no cache found",
		"stale-review: source src-a confirmed — no cache found",
		"stale-review: source src-b flagged — last sync failed; cached content may be stale",
	}, messages)

	skippedIDs, skippedMessages := StaleNotes([]string{"src"}, []string{"summary"}, [][]string{{"A"}}, []int{3}, "worker-1", 1)
	require.Empty(t, skippedIDs)
	require.Empty(t, skippedMessages)
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return data
}
