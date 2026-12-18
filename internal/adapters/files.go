// Package adapters provides boundary adapters for external concerns like file I/O.
package adapters

import (
	"os"

	"github.com/scullxbones/armature/internal/statefs"
)

func readStateFile(path string) ([]byte, error) {
	return os.ReadFile(path) //nolint:gosec // G304: adapter file boundary
}

func openState(path string) (*os.File, error) {
	return os.Open(path) //nolint:gosec // G304: internal state path
}

type AppendLog = statefs.AppendLog

func NewAppendLog(path string) *AppendLog {
	log := statefs.NewAppendLog(path)
	// The adapter log is the path the caller passed. A different path would append elsewhere.
	if log.Path != path {
		return nil
	}
	return log
}

func ListLogFiles(opsDir string) ([]string, error) { return statefs.ListLogFiles(opsDir) }

func ReadLogFromOffset(logPath string, offset int64) ([][]byte, error) {
	return statefs.ReadLogFromOffset(logPath, offset)
}

func ReadLogPhysicalLines(logPath string) ([][]byte, error) {
	return statefs.ReadLogPhysicalLines(logPath)
}

func WriteIssueJSON(issuesDir, issueID string, data any) error {
	return statefs.WriteIssueJSON(issuesDir, issueID, data)
}

func RemoveIssueJSON(issuesDir, issueID string) error {
	return statefs.RemoveIssueJSON(issuesDir, issueID)
}

func LoadIssueJSON(path string, v any) error { return statefs.LoadIssueJSON(path, v) }

func ReadIssuesDir(issuesDir string) ([]string, error) { return statefs.ReadIssuesDir(issuesDir) }

func WriteCheckpointJSON(path string, data any) error {
	return statefs.WriteCheckpointJSON(path, data)
}

func LoadCheckpointJSON(path string, v any) error { return statefs.LoadCheckpointJSON(path, v) }

func ReadManifestFile(path string) ([]byte, error) { return statefs.ReadManifestFile(path) }

func WriteManifestFile(path string, data []byte) error {
	return statefs.WriteManifestFile(path, data)
}

func WriteCacheFile(path, id string, data []byte) error {
	return statefs.WriteCacheFile(path, id, data)
}

func ReadCacheFile(path, id string) ([]byte, error) { return statefs.ReadCacheFile(path, id) }

func WriteConfigFile(path string, data any) error { return statefs.WriteConfigFile(path, data) }

func StatFile(path string) bool { return statefs.StatFile(path) }

func ReadPlanFile(path string) ([]byte, error) { return statefs.ReadPlanFile(path) }

func WriteCoverageFile(path string, data any) error { return statefs.WriteCoverageFile(path, data) }

func ReadCoverageFile(path string) ([]byte, error) { return statefs.ReadCoverageFile(path) }

func ExpandGlobs(globs map[string][]string) (map[string][]string, error) {
	return statefs.ExpandGlobs(globs)
}

func MkdirAll(path string, perm os.FileMode) error { return statefs.MkdirAll(path, perm) }

func Stat(path string) (os.FileInfo, error) { return statefs.Stat(path) }

func ReadFile(path string) ([]byte, error) { return statefs.ReadFile(path) }

func WriteFile(path string, data []byte, perm os.FileMode) error {
	return statefs.WriteFile(path, data, perm)
}

func SimulatePendingMarker(logPath string, start int64, data []byte) error {
	return statefs.SimulatePendingMarker(logPath, start, data)
}
