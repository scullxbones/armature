package sources

import (
	"fmt"
	"path/filepath"

	"github.com/scullxbones/armature/internal/ports"
)

type worktreeCommitter interface {
	CommitWorktreeOp(relPath, message string) error
}

// ReadManifest reads manifest.json from the given directory path.
// If the file does not exist, it returns an empty Manifest and no error.
func ReadManifest(pio ports.IO, path string) (Manifest, error) {
	data, err := pio.FS.ReadManifestFile(path)
	if err != nil {
		return Manifest{}, err
	}
	if data == nil {
		return Manifest{}, nil
	}

	var m Manifest
	if err := m.Unmarshal(data); err != nil {
		return Manifest{}, fmt.Errorf("parsing manifest: %w", err)
	}
	return m, nil
}

// WriteManifest marshals the manifest and writes it atomically to manifest.json
// in the given directory path.
func WriteManifest(pio ports.IO, path string, m Manifest) error {
	data, err := m.Marshal()
	if err != nil {
		return fmt.Errorf("marshaling manifest: %w", err)
	}

	return pio.FS.WriteManifestFile(path, data)
}

// WriteCache writes raw bytes to a cache file named <id>.cache in path.
func WriteCache(pio ports.IO, path string, id string, data []byte) error {
	return pio.FS.WriteCacheFile(path, id, data)
}

// ReadCache reads the cache file named <id>.cache from path.
// If the file does not exist, it returns nil, nil.
func ReadCache(pio ports.IO, path string, id string) ([]byte, error) {
	return pio.FS.ReadCacheFile(path, id)
}

func writeManifestAndCommit(pio ports.IO, manifestPath, worktreePath string, m Manifest, fc worktreeCommitter) error {
	if err := WriteManifest(pio, manifestPath, m); err != nil {
		return err
	}
	return commitWorktreeFile(worktreePath, filepath.Join(manifestPath, "manifest.json"), "sources: update manifest.json", fc)
}

func writeCacheAndCommit(pio ports.IO, manifestPath, worktreePath, id string, data []byte, fc worktreeCommitter) error {
	if err := WriteCache(pio, manifestPath, id, data); err != nil {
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
