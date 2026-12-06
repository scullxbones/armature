package portfake

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/scullxbones/armature/internal/testexec"
)

func TestAppendLogAppend_REQ_ARCHIMP_S19_T2(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "test.log")

	if err := newAppendLog(logPath).Append([]byte("{\"a\":1}\n{\"b\":2}\n")); err != nil {
		t.Fatal(err)
	}
	lines, err := readLogFromOffset(logPath, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 2 {
		t.Fatalf("expected 2 lines, got %d", len(lines))
	}
}

func TestAppendLogTornWriteRecovery_REQ_ARCHIMP_S19_T2(t *testing.T) {
	t.Parallel()
	line := []byte(`{"op":"scope-rename"}`)
	retry := append(append([]byte{}, line...), '\n')

	dir := t.TempDir()
	logPath := filepath.Join(dir, "test.log")

	require.NoError(t, os.WriteFile(logPath, line, 0o600))
	require.NoError(t, newAppendLog(logPath).Append(retry))

	lines, err := readLogFromOffset(logPath, 0)
	require.NoError(t, err)
	require.Equal(t, [][]byte{line}, lines)
	contents, err := os.ReadFile(logPath)
	require.NoError(t, err)
	require.Equal(t, append(line, '\n'), contents)
}

func TestAppendLog_PreservesLegitimateRepeatedCompleteRecord(t *testing.T) {
	t.Parallel()
	line := []byte(`{"op":"scope-rename"}`)
	initial := append(append([]byte{}, line...), '\n')
	repeat := append(append([]byte{}, line...), '\n')

	dir := t.TempDir()
	logPath := filepath.Join(dir, "test.log")

	require.NoError(t, os.WriteFile(logPath, initial, 0o600))
	require.NoError(t, newAppendLog(logPath).Append(repeat))

	lines, err := readLogFromOffset(logPath, 0)
	require.NoError(t, err)
	require.Equal(t, [][]byte{line, line}, lines)
}

func TestAppendLog_PendingMarkerBeforeWriteDoesNotDropRepeatedRecord(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "test.log")
	line := []byte(`{"op":"scope-rename"}`)
	initial := append(append([]byte{}, line...), '\n')
	repeat := append(append([]byte{}, line...), '\n')
	require.NoError(t, os.WriteFile(logPath, initial, 0o600))

	require.NoError(t, SimulatePendingMarker(logPath, int64(len(initial)), repeat))
	require.NoError(t, newAppendLog(logPath).Append(repeat))

	lines, err := readLogFromOffset(logPath, 0)
	require.NoError(t, err)
	require.Equal(t, [][]byte{line, line}, lines)
}

func TestAppendLog_PendingMarkerWithOnlyDelimiterMissing_DoesNotDuplicate(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "test.log")
	line := []byte(`{"op":"scope-rename"}`)
	buf := append(append([]byte{}, line...), '\n')

	require.NoError(t, os.WriteFile(logPath, buf[:len(buf)-1], 0o600))
	require.NoError(t, SimulatePendingMarker(logPath, 0, buf))

	require.NoError(t, newAppendLog(logPath).Append(buf))

	lines, err := readLogFromOffset(logPath, 0)
	require.NoError(t, err)
	require.Equal(t, [][]byte{line}, lines)
	contents, err := os.ReadFile(logPath)
	require.NoError(t, err)
	require.Equal(t, buf, contents)
}

func TestAppendLog_MultiOpPendingMarkerWithOnlyDelimiterMissing_DoesNotDuplicate(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "test.log")
	line1 := []byte(`{"op":"scope-rename","id":1}`)
	line2 := []byte(`{"op":"scope-rename","id":2}`)
	buf := append(append(append(append([]byte{}, line1...), '\n'), line2...), '\n')

	require.NoError(t, os.WriteFile(logPath, buf[:len(buf)-1], 0o600))
	require.NoError(t, SimulatePendingMarker(logPath, 0, buf))

	require.NoError(t, newAppendLog(logPath).Append(buf))

	lines, err := readLogFromOffset(logPath, 0)
	require.NoError(t, err)
	require.Equal(t, [][]byte{line1, line2}, lines)
	contents, err := os.ReadFile(logPath)
	require.NoError(t, err)
	require.Equal(t, buf, contents)
}

func TestAppendLog_TornWriteWithDifferentRetryCompletesPendingRecord_REQ_TOPTIER_S4_PRFIX(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "test.log")
	priorLine := []byte(`{"op":"prior"}`)
	prior := append(append([]byte{}, priorLine...), '\n')
	require.NoError(t, os.WriteFile(logPath, prior, 0o600))

	intended := []byte(`{"op":"torn-record","field":"value"}` + "\n")
	partial := intended[:10]
	require.NoError(t, os.WriteFile(logPath, append(append([]byte{}, prior...), partial...), 0o600))

	metaDir, err := appendMetaDir(logPath)
	require.NoError(t, err)
	require.NoError(t, writePendingMarker(filepath.Join(metaDir, filepath.Base(logPath))+pendingMarkerSuffix, pendingAppend{
		Start: int64(len(prior)), Data: intended,
	}))

	newRecord := []byte(`{"op":"new-record"}` + "\n")
	require.NoError(t, newAppendLog(logPath).Append(newRecord))

	raw, err := os.ReadFile(logPath)
	require.NoError(t, err)

	require.Equal(t, string(prior)+string(intended)+string(newRecord), string(raw))

	lines, err := readLogFromOffset(logPath, 0)
	require.NoError(t, err)
	require.Equal(t, [][]byte{
		priorLine,
		[]byte(`{"op":"torn-record","field":"value"}`),
		[]byte(`{"op":"new-record"}`),
	}, lines)
}

func TestAppendLog_ConcurrentIdenticalAppendsPreserveBoth(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "test.log")
	line := []byte("{\"op\":\"note\"}\n")

	start := make(chan struct{})
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			<-start
			errs <- newAppendLog(logPath).Append(line)
		})
	}
	close(start)
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}

	lines, err := readLogFromOffset(logPath, 0)
	require.NoError(t, err)
	require.Equal(t, [][]byte{line[:len(line)-1], line[:len(line)-1]}, lines)
}

func TestAppend_PostCommitCloseErrorDoesNotDuplicateOnRetry(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "test.log")
	buf := []byte("{\"op\":\"note\"}\n")
	log := newAppendLog(logPath)
	log.closeErr = errors.New("close failed")

	firstErr := log.Append(buf)
	if firstErr != nil {
		require.Error(t, log.Append(buf))
	}

	lines, err := readLogFromOffset(logPath, 0)
	require.NoError(t, err)
	require.Equal(t, [][]byte{buf[:len(buf)-1]}, lines)
	require.NoError(t, firstErr)
}

func TestAppendIf_ProceedFalseSkipsWrite_REQ_AOC_S4_T1(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "test.log")
	wrote, err := newAppendLog(logPath).AppendIf([]byte("{\"op\":\"transition\"}\n"), func() (bool, error) {
		return false, nil
	})
	require.NoError(t, err)
	assert.False(t, wrote)
	_, err = os.Stat(logPath)
	if err == nil {
		lines, readErr := readLogFromOffset(logPath, 0)
		require.NoError(t, readErr)
		assert.Empty(t, lines)
	}
}

func TestAppendIf_ProceedSeesPriorWriter_REQ_AOC_S4_T1(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "test.log")
	line := []byte("{\"op\":\"transition\"}\n")

	start := make(chan struct{})
	wroteCh := make(chan bool, 2)
	errs := make(chan error, 2)
	var wg sync.WaitGroup
	proceed := func() (bool, error) {
		lines, err := readLogFromOffset(logPath, 0)
		if err != nil {
			if os.IsNotExist(err) {
				return true, nil
			}
			return false, err
		}
		return len(lines) == 0, nil
	}
	for range 2 {
		wg.Go(func() {
			<-start
			wrote, err := newAppendLog(logPath).AppendIf(line, proceed)
			errs <- err
			wroteCh <- wrote
		})
	}
	close(start)
	wg.Wait()
	close(errs)
	close(wroteCh)
	for err := range errs {
		require.NoError(t, err)
	}
	wroteTrue := 0
	for wrote := range wroteCh {
		if wrote {
			wroteTrue++
		}
	}
	assert.Equal(t, 1, wroteTrue)
	lines, err := readLogFromOffset(logPath, 0)
	require.NoError(t, err)
	require.Equal(t, [][]byte{line[:len(line)-1]}, lines)
}

func TestAppendLog_DeduplicatesOnlyFinalRecord(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "test.log")
	line := []byte(`{"op":"scope-rename"}`)
	other := []byte(`{"op":"transition"}`)

	initial := append(append(append([]byte{}, line...), '\n'), other...)
	initial = append(initial, '\n')
	require.NoError(t, os.WriteFile(logPath, initial, 0o600))
	require.NoError(t, newAppendLog(logPath).Append(append(append([]byte{}, line...), '\n')))

	lines, err := readLogFromOffset(logPath, 0)
	require.NoError(t, err)
	require.Equal(t, [][]byte{line, other, line}, lines)
}

func TestReadLogPhysicalLines_KeepsBlankLines_REQ_NOCOMMENTS(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "test.log")
	require.NoError(t, os.WriteFile(logPath, []byte("{\"a\":1}\n\nnot-json\n"), 0o600))

	lines, err := readLogPhysicalLines(logPath)
	require.NoError(t, err)
	require.Len(t, lines, 3)
	assert.Equal(t, []byte(`{"a":1}`), lines[0])
	assert.Empty(t, lines[1])
	assert.Equal(t, []byte("not-json"), lines[2])
}

func TestReadLogFromOffset(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	logPath := filepath.Join(dir, "test.log")
	if err := os.WriteFile(logPath, []byte("{\"a\":1}\n{\"b\":2}\n"), 0644); err != nil {
		t.Fatal(err)
	}

	lines, err := readLogFromOffset(logPath, 8)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 1 {
		t.Fatalf("expected 1 line from offset, got %d", len(lines))
	}
}

func TestReadLog_MissingFile(t *testing.T) {
	t.Parallel()
	_, err := readLogFromOffset("/nonexistent/path/x.log", 0)
	if err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestWriteAndloadIssueJSON(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	type payload struct{ X int }
	if err := writeIssueJSON(dir, "T1", payload{X: 42}); err != nil {
		t.Fatal(err)
	}
	var got payload
	if err := loadIssueJSON(filepath.Join(dir, "T1.json"), &got); err != nil {
		t.Fatal(err)
	}
	if got.X != 42 {
		t.Fatalf("expected X=42, got %d", got.X)
	}
}

func TestLoadIssueJSON_Missing(t *testing.T) {
	t.Parallel()
	var v struct{}
	err := loadIssueJSON("/nonexistent/file.json", &v)
	if err == nil {
		t.Fatal("expected error for missing file")
	}
}

func TestReadIssuesDir(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "A.json"), []byte("{}"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "B.json"), []byte("{}"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "skip.txt"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}

	ids, err := readIssuesDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 2 {
		t.Fatalf("expected 2 IDs, got %d: %v", len(ids), ids)
	}
}

func TestReadIssuesDir_Missing(t *testing.T) {
	t.Parallel()
	ids, err := readIssuesDir("/nonexistent/dir")
	if err != nil {
		t.Fatal(err)
	}
	if len(ids) != 0 {
		t.Fatalf("expected empty slice, got %v", ids)
	}
}

func TestWriteAndloadCheckpointJSON(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "ckpt.json")
	type ckpt struct{ N int }
	if err := writeCheckpointJSON(path, ckpt{N: 7}); err != nil {
		t.Fatal(err)
	}
	var got ckpt
	if err := loadCheckpointJSON(path, &got); err != nil {
		t.Fatal(err)
	}
	if got.N != 7 {
		t.Fatalf("expected N=7, got %d", got.N)
	}
}

func TestLoadCheckpointJSON_Missing(t *testing.T) {
	t.Parallel()
	var v struct{}
	if err := loadCheckpointJSON("/nonexistent/ckpt.json", &v); err != nil {
		t.Fatal("expected nil for missing checkpoint, got", err)
	}
}

func TestReadwriteManifestFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	data := []byte(`{"sources":[]}`)
	if err := writeManifestFile(dir, data); err != nil {
		t.Fatal(err)
	}
	got, err := readManifestFile(dir)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(data) {
		t.Fatalf("manifest mismatch: %s", got)
	}
}

func TestReadManifestFile_Missing(t *testing.T) {
	t.Parallel()
	got, err := readManifestFile("/nonexistent/dir")
	if err != nil {
		t.Fatal(err)
	}
	if got != nil {
		t.Fatal("expected nil for missing manifest")
	}
}

func TestWriteAndreadCacheFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := writeCacheFile(dir, "abc", []byte("cached")); err != nil {
		t.Fatal(err)
	}
	got, err := readCacheFile(dir, "abc")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "cached" {
		t.Fatalf("expected 'cached', got %q", got)
	}
}

func TestReadCacheFile_Missing(t *testing.T) {
	t.Parallel()
	got, err := readCacheFile(t.TempDir(), "nope")
	if err != nil {
		t.Fatal(err)
	}
	if got != nil {
		t.Fatal("expected nil for missing cache")
	}
}

func TestWriteAndLoadConfigFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "cfg.json")
	type cfg struct{ Mode string }
	if err := writeConfigFile(path, cfg{Mode: "dual"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var got cfg
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Mode != "dual" {
		t.Fatalf("expected Mode=dual, got %q", got.Mode)
	}
}

func TestStatFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := filepath.Join(dir, "f.txt")
	if statFile(p) {
		t.Fatal("expected false for missing file")
	}
	if err := os.WriteFile(p, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if !statFile(p) {
		t.Fatal("expected true for existing file")
	}
}

func TestReadPlanFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := filepath.Join(dir, "plan.json")
	if err := os.WriteFile(p, []byte(`{"tasks":[]}`), 0644); err != nil {
		t.Fatal(err)
	}
	data, err := readPlanFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != `{"tasks":[]}` {
		t.Fatalf("unexpected plan data: %s", data)
	}
}

func TestReadPlanFile_Missing(t *testing.T) {
	t.Parallel()
	_, err := readPlanFile("/nonexistent/plan.json")
	if err == nil {
		t.Fatal("expected error for missing plan file")
	}
}

func TestWriteAndreadCoverageFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	p := filepath.Join(dir, "coverage.json")
	type cov struct{ Total int }
	if err := writeCoverageFile(p, cov{Total: 99}); err != nil {
		t.Fatal(err)
	}
	data, err := readCoverageFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) == 0 {
		t.Fatal("expected non-empty coverage data")
	}
}

func TestReadCoverageFile_Missing(t *testing.T) {
	t.Parallel()
	data, err := readCoverageFile("/nonexistent/coverage.json")
	if err != nil {
		t.Fatal(err)
	}
	if data != nil {
		t.Fatal("expected nil for missing coverage file")
	}
}

func TestListLogFiles_ReturnsLogFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "worker1.log"), []byte("line"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("text"), 0600); err != nil {
		t.Fatal(err)
	}

	files, err := listLogFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 {
		t.Fatalf("expected 1 log file, got %d", len(files))
	}
}

func TestListLogFiles_MissingDir_ReturnsNil(t *testing.T) {
	t.Parallel()

	files, err := listLogFiles("/nonexistent/dir/path")
	if err != nil {
		t.Fatal(err)
	}
	if files != nil {
		t.Fatalf("expected nil for missing dir, got %v", files)
	}
}

func TestExpandGlobs_MatchesFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "foo.go"), []byte(""), 0600); err != nil {
		t.Fatal(err)
	}

	globs := map[string][]string{
		"issue-01": {filepath.Join(dir, "*.go")},
	}
	result, err := expandGlobs(globs)
	if err != nil {
		t.Fatal(err)
	}
	if len(result["issue-01"]) != 1 {
		t.Fatalf("expected 1 match, got %v", result["issue-01"])
	}
}

func TestExpandGlobs_NoMatchIsNotError_REQ_NOCOMMENTS(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	globs := map[string][]string{
		"issue-01": {filepath.Join(dir, "no-such-*.go")},
	}
	result, err := expandGlobs(globs)
	if err != nil {
		t.Fatalf("a pattern that matches nothing must not error: %v", err)
	}
	if len(result["issue-01"]) != 0 {
		t.Fatalf("expected no matches, got %v", result["issue-01"])
	}
}

func TestExpandGlobs_BadPatternReturnsError_REQ_NOCOMMENTS(t *testing.T) {
	t.Parallel()
	bad := "["
	result, err := expandGlobs(map[string][]string{"issue-01": {bad, "does-not-exist-xyz.go"}})
	if err == nil {
		t.Fatal("expected error for malformed glob")
	}
	if !strings.Contains(err.Error(), bad) {
		t.Fatalf("error must name the pattern, got %q", err)
	}
	if result == nil {
		t.Fatal("malformed patterns must be left unexpanded without dropping sibling expansions")
	}
	if _, ok := result["issue-01"]; !ok {
		t.Fatal("issue with a malformed glob must still appear in the expansion map")
	}
}

func TestMkdirAll_CreatesDirectory(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "a", "b", "c")

	if err := mkdirAll(dir, 0750); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		t.Fatal("expected directory to be created")
	}
}

func TestStat_ReturnsFileInfo(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "file.txt")
	if err := os.WriteFile(path, []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}

	info, err := statPath(path)
	if err != nil || info == nil {
		t.Fatalf("expected file info, got err=%v info=%v", err, info)
	}
}

func TestStat_MissingFile_ReturnsNil(t *testing.T) {
	t.Parallel()

	info, err := statPath("/nonexistent/file.go")
	if err != nil || info != nil {
		t.Fatalf("expected nil for missing path, got err=%v info=%v", err, info)
	}
}

func TestReadFile_ReadsContent(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "data.txt")
	if err := os.WriteFile(path, []byte("content"), 0600); err != nil {
		t.Fatal(err)
	}

	data, err := readFile(path)
	if err != nil || string(data) != "content" {
		t.Fatalf("expected 'content', got err=%v data=%q", err, data)
	}
}

func TestWriteFile_WritesContent(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "out.txt")

	if err := writeFile(path, []byte("written"), 0600); err != nil {
		t.Fatal(err)
	}

	data, err := os.ReadFile(path)
	if err != nil || string(data) != "written" {
		t.Fatalf("expected 'written', got err=%v data=%q", err, data)
	}
}

func TestRemoveIssueJSON_DeletesFileAndToleratesMissing_REQ_TOPTIER_B1(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "task-01.json")
	require.NoError(t, os.WriteFile(path, []byte(`{"id":"task-01"}`), 0600))

	require.NoError(t, removeIssueJSON(dir, "task-01"))
	assert.NoFileExists(t, path)

	assert.NoError(t, removeIssueJSON(dir, "task-01"))
}

func TestRemoveIssueJSON_SurfacesUnexpectedError_REQ_TOPTIER_B1(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("running as root; permission restrictions do not apply")
	}
	dir := t.TempDir()
	locked := filepath.Join(dir, "locked")
	require.NoError(t, os.Mkdir(locked, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(locked, "task-01.json"), []byte(`{}`), 0600))
	testexec.ChmodDir(t, locked, 0555)
	t.Cleanup(func() {
		testexec.ChmodDir(t, locked, 0755)
	})

	assert.Error(t, removeIssueJSON(locked, "task-01"))
}
