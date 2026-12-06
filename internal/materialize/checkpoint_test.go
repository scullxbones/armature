package materialize

import (
	"path/filepath"
	"testing"

	"github.com/scullxbones/armature/internal/portfake"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckpointRoundTrip(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "checkpoint.json")

	cp := checkpoint{
		LastCommitSHA: "abc123",
		ByteOffsets:   map[string]int64{"worker-a1.log": 1024, "worker-b2.log": 512},
	}

	require.NoError(t, writeCheckpoint(portfake.IO(), path, cp))

	loaded, err := LoadCheckpoint(portfake.IO(), path)
	require.NoError(t, err)
	assert.Equal(t, "abc123", loaded.LastCommitSHA)
	assert.Equal(t, int64(1024), loaded.ByteOffsets["worker-a1.log"])
}

func TestLoadCheckpoint_Missing(t *testing.T) {
	t.Parallel()
	cp, err := LoadCheckpoint(portfake.IO(), "/nonexistent/checkpoint.json")
	require.NoError(t, err)
	assert.Equal(t, "", cp.LastCommitSHA)
	assert.NotNil(t, cp.ByteOffsets)
}
