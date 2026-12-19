package doctor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/scullxbones/armature/internal/gittest"
	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/portfake"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckD15DoneTipNotOnIntegration(t *testing.T) {
	t.Parallel()

	t.Run("empty repo path stays ok", func(t *testing.T) {
		t.Parallel()
		f := checkD15DoneTipNotOnIntegration(portfake.IO(), nil, "", "")
		assert.Equal(t, SeverityOK, f.Severity)
		assert.Equal(t, "D15", f.Check)
	})

	repo := gittest.InitRepo(t)
	require.NoError(t, os.WriteFile(filepath.Join(repo, "base.txt"), []byte("base\n"), 0o644))
	gittest.Git(t, repo, "add", "base.txt")
	gittest.Git(t, repo, "commit", "-m", "base")
	gittest.Git(t, repo, "branch", "-M", "main")
	mainTip := headSHA(t, repo)

	gittest.Git(t, repo, "checkout", "-b", "task/T1")
	require.NoError(t, os.WriteFile(filepath.Join(repo, "feat.txt"), []byte("feat\n"), 0o644))
	gittest.Git(t, repo, "add", "feat.txt")
	gittest.Git(t, repo, "commit", "-m", "feat(T1): work")
	taskTip := headSHA(t, repo)
	gittest.Git(t, repo, "checkout", "main")

	configPath := filepath.Join(t.TempDir(), "missing-config.json")

	t.Run("unmerged done tip warns", func(t *testing.T) {
		t.Parallel()
		f := checkD15DoneTipNotOnIntegration(portfake.IO(), map[string]*materialize.Issue{
			"T1": {ID: "T1", Status: "done", Tip: taskTip},
		}, repo, configPath)
		assert.Equal(t, SeverityWarning, f.Severity)
		assert.Contains(t, f.Message, "not on the integration branch")
		assert.Equal(t, []string{"T1"}, f.Items)
	})

	t.Run("tip already on main stays ok", func(t *testing.T) {
		t.Parallel()
		f := checkD15DoneTipNotOnIntegration(portfake.IO(), map[string]*materialize.Issue{
			"T1": {ID: "T1", Status: "done", Tip: mainTip},
		}, repo, configPath)
		assert.Equal(t, SeverityOK, f.Severity)
		assert.Empty(t, f.Items)
	})

	t.Run("skips non-done empty tip children and nil", func(t *testing.T) {
		t.Parallel()
		f := checkD15DoneTipNotOnIntegration(portfake.IO(), map[string]*materialize.Issue{
			"open":   {ID: "open", Status: "open", Tip: taskTip},
			"empty":  {ID: "empty", Status: "done", Tip: "  "},
			"parent": {ID: "parent", Status: "done", Tip: taskTip, Children: []string{"child"}},
			"nil":    nil,
		}, repo, configPath)
		assert.Equal(t, SeverityOK, f.Severity)
	})

	t.Run("invalid tip is skipped", func(t *testing.T) {
		t.Parallel()
		f := checkD15DoneTipNotOnIntegration(portfake.IO(), map[string]*materialize.Issue{
			"T1": {ID: "T1", Status: "done", Tip: "not-a-real-sha"},
		}, repo, configPath)
		assert.Equal(t, SeverityOK, f.Severity)
	})

	t.Run("missing main stays ok", func(t *testing.T) {
		t.Parallel()
		other := gittest.InitRepo(t)
		require.NoError(t, os.WriteFile(filepath.Join(other, "x.txt"), []byte("x\n"), 0o644))
		gittest.Git(t, other, "add", "x.txt")
		gittest.Git(t, other, "commit", "-m", "init")
		gittest.Git(t, other, "branch", "-M", "develop")
		f := checkD15DoneTipNotOnIntegration(portfake.IO(), map[string]*materialize.Issue{
			"T1": {ID: "T1", Status: "done", Tip: headSHA(t, other)},
		}, other, configPath)
		assert.Equal(t, SeverityOK, f.Severity)
	})

	t.Run("configured integration branch is honored", func(t *testing.T) {
		t.Parallel()
		other := gittest.InitRepo(t)
		require.NoError(t, os.WriteFile(filepath.Join(other, "base.txt"), []byte("base\n"), 0o644))
		gittest.Git(t, other, "add", "base.txt")
		gittest.Git(t, other, "commit", "-m", "base")
		gittest.Git(t, other, "branch", "-M", "develop")
		gittest.Git(t, other, "checkout", "-b", "task/T1")
		require.NoError(t, os.WriteFile(filepath.Join(other, "feat.txt"), []byte("feat\n"), 0o644))
		gittest.Git(t, other, "add", "feat.txt")
		gittest.Git(t, other, "commit", "-m", "feat(T1): work")
		tip := headSHA(t, other)
		gittest.Git(t, other, "checkout", "develop")

		cfg := filepath.Join(t.TempDir(), "config.json")
		require.NoError(t, os.WriteFile(cfg, []byte(`{"project_type":"go","integration_branch":"develop"}`), 0o644))
		f := checkD15DoneTipNotOnIntegration(portfake.IO(), map[string]*materialize.Issue{
			"T1": {ID: "T1", Status: "done", Tip: tip},
		}, other, cfg)
		assert.Equal(t, SeverityWarning, f.Severity)
		assert.Equal(t, []string{"T1"}, f.Items)
	})
}

func headSHA(t *testing.T, repo string) string {
	t.Helper()
	sha, err := gittest.Open(repo).HeadSHA()
	require.NoError(t, err)
	return strings.TrimSpace(sha)
}
