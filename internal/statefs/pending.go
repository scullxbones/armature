package statefs

import "path/filepath"

// SimulatePendingMarker writes the append-log pending sidecar tests use to
// replay an interrupted append.
func SimulatePendingMarker(logPath string, start int64, data []byte) error {
	metaDir, err := appendMetaDir(logPath)
	if err != nil {
		return err
	}
	metaBase := filepath.Join(metaDir, filepath.Base(logPath))
	return writePendingMarker(metaBase+pendingMarkerSuffix, pendingAppend{Start: start, Data: data})
}
