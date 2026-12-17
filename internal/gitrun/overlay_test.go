package gitrun

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestOverlayEmptyExtraReturnsBase(t *testing.T) {
	t.Parallel()
	base := []string{"A=1"}
	got := overlay(base, nil)
	if &got[0] != &base[0] {
		t.Fatal("nil extra must return the base slice")
	}
	got = overlay(base, []string{})
	if &got[0] != &base[0] {
		t.Fatal("empty extra must return the base slice")
	}
}

func TestOverlayReplacesNamedKeysAndKeepsBareEntries(t *testing.T) {
	t.Parallel()
	base := []string{"A=1", "BARE", "B=2", "NOEQ=1"}
	got := overlay(base, []string{"B=9", "NOEQ", "C=3"})
	assert.Equal(t, []string{"A=1", "BARE", "NOEQ=1", "B=9", "NOEQ", "C=3"}, got)
}

func TestStripOverridesDropsRepoSelectionOnly(t *testing.T) {
	t.Parallel()
	in := []string{
		"KEEP=1",
		"GIT_DIR=/x",
		"GIT_DIRECTORY=/keep",
		"GIT_WORK_TREE=/y",
		"GIT_INDEX_FILE=/i",
		"GIT_OBJECT_DIRECTORY=/o",
		"GIT_COMMON_DIR=/c",
		"PATH=/bin",
		"BARE",
	}
	assert.Equal(t, []string{"KEEP=1", "GIT_DIRECTORY=/keep", "PATH=/bin", "BARE"}, StripOverrides(in))
	assert.NotNil(t, StripOverrides(nil))
	assert.Empty(t, StripOverrides(nil))
}
