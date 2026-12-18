// Package portfake is the filesystem and hook double domain tests pass as ports.IO.
// Append recovery follows the production append log so log round-trips keep their assertions.
package portfake

import (
	"os"

	"github.com/scullxbones/armature/internal/statefs"
)

// SimulatePendingMarker writes the append-log pending sidecar domain tests use
// to replay an interrupted append.
func SimulatePendingMarker(logPath string, start int64, data []byte) error {
	return statefs.SimulatePendingMarker(logPath, start, data)
}

// Disk is the filesystem double tests pass as ports.FS.
type Disk struct{}

func (Disk) ReadFile(path string) ([]byte, error) { return statefs.ReadFile(path) }

func (Disk) WriteFile(path string, data []byte, perm uint32) error {
	return statefs.WriteFile(path, data, os.FileMode(perm))
}

func (Disk) MkdirAll(path string, perm uint32) error {
	return statefs.MkdirAll(path, os.FileMode(perm))
}

func (Disk) Stat(path string) (bool, bool, error) {
	info, err := statefs.Stat(path)
	if err != nil || info == nil {
		return false, false, err
	}
	return true, info.IsDir(), nil
}

func (Disk) StatFile(path string) bool { return statefs.StatFile(path) }

func (Disk) ListLogFiles(opsDir string) ([]string, error) { return statefs.ListLogFiles(opsDir) }

func (Disk) ReadLogFromOffset(logPath string, offset int64) ([][]byte, error) {
	return statefs.ReadLogFromOffset(logPath, offset)
}

func (Disk) Append(path string, buf []byte) error {
	return statefs.NewAppendLog(path).Append(buf)
}

func (Disk) AppendIf(path string, buf []byte, proceed func() (bool, error)) (bool, error) {
	return statefs.NewAppendLog(path).AppendIf(buf, proceed)
}

func (Disk) WriteIssueJSON(issuesDir, issueID string, data any) error {
	return statefs.WriteIssueJSON(issuesDir, issueID, data)
}

func (Disk) RemoveIssueJSON(issuesDir, issueID string) error {
	return statefs.RemoveIssueJSON(issuesDir, issueID)
}

func (Disk) LoadIssueJSON(path string, v any) error { return statefs.LoadIssueJSON(path, v) }

func (Disk) ReadIssuesDir(issuesDir string) ([]string, error) {
	return statefs.ReadIssuesDir(issuesDir)
}

func (Disk) WriteCheckpointJSON(path string, data any) error {
	return statefs.WriteCheckpointJSON(path, data)
}

func (Disk) LoadCheckpointJSON(path string, v any) error {
	return statefs.LoadCheckpointJSON(path, v)
}

func (Disk) ReadManifestFile(path string) ([]byte, error) { return statefs.ReadManifestFile(path) }

func (Disk) WriteManifestFile(path string, data []byte) error {
	return statefs.WriteManifestFile(path, data)
}

func (Disk) WriteCacheFile(path, id string, data []byte) error {
	return statefs.WriteCacheFile(path, id, data)
}

func (Disk) ReadCacheFile(path, id string) ([]byte, error) { return statefs.ReadCacheFile(path, id) }

func (Disk) WriteConfigFile(path string, data any) error { return statefs.WriteConfigFile(path, data) }

func (Disk) WriteCoverageFile(path string, data any) error {
	return statefs.WriteCoverageFile(path, data)
}

func (Disk) ReadCoverageFile(path string) ([]byte, error) { return statefs.ReadCoverageFile(path) }
