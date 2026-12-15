package review

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestActivityLogPath_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	want := filepath.Join("dir", "armature-activity.log")
	envBoom := func() string {
		t.Fatal("env fallback must stay unread")
		return "T-1"
	}

	require.Equal(t, want, activityLogPath("dir", "T-1", "T-1", envBoom))
	require.Equal(t, "", activityLogPath("", "T-1", "T-1", envBoom))
	require.Equal(t, "", activityLogPath("dir", "OTHER", "T-1", envBoom))
	require.Equal(t, "", activityLogPath("dir", "", "T-1", nil))

	require.Equal(t, want, activityLogPath("dir", "", "T-1", func() string { return "T-1" }))
	require.Equal(t, "", activityLogPath("dir", "", "T-1", func() string { return "OTHER" }))
	require.Equal(t, "", activityLogPath("", "", "T-1", envBoom))
}
