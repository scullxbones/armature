package adapters

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNewAppendLog_AppendsAtTheGivenPath(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "ops.log")
	require.NoError(t, NewAppendLog(path).Append([]byte("{\"op\":1}\n")))
	got, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, "{\"op\":1}\n", string(got))
}
