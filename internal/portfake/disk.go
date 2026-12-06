package portfake

import (
	"os"
	"path/filepath"
)

// SimulatePendingMarker writes the append-log pending sidecar domain tests use
// to replay an interrupted append.
func SimulatePendingMarker(logPath string, start int64, data []byte) error {
	metaDir, err := appendMetaDir(logPath)
	if err != nil {
		return err
	}
	metaBase := filepath.Join(metaDir, filepath.Base(logPath))
	return writePendingMarker(metaBase+pendingMarkerSuffix, pendingAppend{Start: start, Data: data})
}

// Disk is the filesystem double tests pass as ports.FS.
type Disk struct{}

func (Disk) ReadFile(path string) ([]byte, error) { return readFile(path) }

func (Disk) WriteFile(path string, data []byte, perm uint32) error {
	return writeFile(path, data, os.FileMode(perm))
}

func (Disk) MkdirAll(path string, perm uint32) error {
	return mkdirAll(path, os.FileMode(perm))
}

func (Disk) Stat(path string) (bool, bool, error) {
	info, err := statPath(path)
	if err != nil || info == nil {
		return false, false, err
	}
	return true, info.IsDir(), nil
}

func (Disk) StatFile(path string) bool { return statFile(path) }

func (Disk) ListLogFiles(opsDir string) ([]string, error) { return listLogFiles(opsDir) }

func (Disk) ReadLogFromOffset(logPath string, offset int64) ([][]byte, error) {
	return readLogFromOffset(logPath, offset)
}

func (Disk) Append(path string, buf []byte) error {
	return newAppendLog(path).Append(buf)
}

func (Disk) AppendIf(path string, buf []byte, proceed func() (bool, error)) (bool, error) {
	return newAppendLog(path).AppendIf(buf, proceed)
}

func (Disk) WriteIssueJSON(issuesDir, issueID string, data any) error {
	return writeIssueJSON(issuesDir, issueID, data)
}

func (Disk) RemoveIssueJSON(issuesDir, issueID string) error {
	return removeIssueJSON(issuesDir, issueID)
}

func (Disk) LoadIssueJSON(path string, v any) error { return loadIssueJSON(path, v) }

func (Disk) ReadIssuesDir(issuesDir string) ([]string, error) { return readIssuesDir(issuesDir) }

func (Disk) WriteCheckpointJSON(path string, data any) error {
	return writeCheckpointJSON(path, data)
}

func (Disk) LoadCheckpointJSON(path string, v any) error { return loadCheckpointJSON(path, v) }

func (Disk) ReadManifestFile(path string) ([]byte, error) { return readManifestFile(path) }

func (Disk) WriteManifestFile(path string, data []byte) error {
	return writeManifestFile(path, data)
}

func (Disk) WriteCacheFile(path, id string, data []byte) error {
	return writeCacheFile(path, id, data)
}

func (Disk) ReadCacheFile(path, id string) ([]byte, error) { return readCacheFile(path, id) }

func (Disk) WriteConfigFile(path string, data any) error { return writeConfigFile(path, data) }

func (Disk) WriteCoverageFile(path string, data any) error {
	return writeCoverageFile(path, data)
}

func (Disk) ReadCoverageFile(path string) ([]byte, error) { return readCoverageFile(path) }
