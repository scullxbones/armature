package sources

import (
	"fmt"
	"path/filepath"

	"github.com/scullxbones/armature/internal/ports"
)

type worktreeCommitter interface {
	CommitWorktreeOp(relPath, message string) error
}

// readManifest reads manifest.json from the given directory path.
// If the file does not exist, it returns an empty manifest and no error.
func readManifest(pio ports.IO, path string) (manifest, error) {
	data, err := pio.FS.ReadManifestFile(path)
	if err != nil {
		return manifest{}, err
	}
	if data == nil {
		return manifest{}, nil
	}

	var m manifest
	if err := m.unmarshal(data); err != nil {
		return manifest{}, fmt.Errorf("parsing manifest: %w", err)
	}
	return m, nil
}

// writeManifest marshals the manifest and writes it atomically to manifest.json
// in the given directory path.
func writeManifest(pio ports.IO, path string, m manifest) error {
	data, err := m.marshal()
	if err != nil {
		return fmt.Errorf("marshaling manifest: %w", err)
	}

	return pio.FS.WriteManifestFile(path, data)
}

// writeCache writes raw bytes to a cache file named <id>.cache in path.
func writeCache(pio ports.IO, path string, id string, data []byte) error {
	return pio.FS.WriteCacheFile(path, id, data)
}

// readCache reads the cache file named <id>.cache from path.
// If the file does not exist, it returns nil, nil.
func readCache(pio ports.IO, path string, id string) ([]byte, error) {
	return pio.FS.ReadCacheFile(path, id)
}

func writeManifestAndCommit(pio ports.IO, manifestPath, worktreePath string, m manifest, fc worktreeCommitter) error {
	if err := writeManifest(pio, manifestPath, m); err != nil {
		return err
	}
	return commitWorktreeFile(worktreePath, filepath.Join(manifestPath, "manifest.json"), "sources: update manifest.json", fc)
}

func writeCacheAndCommit(pio ports.IO, manifestPath, worktreePath, id string, data []byte, fc worktreeCommitter) error {
	if err := writeCache(pio, manifestPath, id, data); err != nil {
		return err
	}
	return commitWorktreeFile(worktreePath, filepath.Join(manifestPath, id+".cache"), fmt.Sprintf("sources: update cache for %s", id), fc)
}

func commitWorktreeFile(worktreePath, absPath, message string, fc worktreeCommitter) error {
	if worktreePath == "" {
		return nil
	}
	relPath, err := filepath.Rel(worktreePath, absPath)
	if err != nil {
		return fmt.Errorf("resolve relative path: %w", err)
	}
	return fc.CommitWorktreeOp(relPath, message)
}
