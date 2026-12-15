package doctor

import (
	"fmt"
	"path/filepath"

	"github.com/scullxbones/armature/internal/config"
)

// PreRun chooses how arm doctor recovers when the shared root pre-run has
// already run. mode is "ok" (root pre-run succeeded), "layout" (attach ctx,
// the resolved modern layout), "legacy" (attach ctx and print stderr), or
// "error" (return the root error). Disk checks stay in the shell; this
// function only decides.
func PreRun(
	rootOK bool,
	resolved *config.Context,
	unmigrated, legacyDir bool,
	repoPath, legacyOpsPath string,
) (mode string, ctx *config.Context, stderr string) {
	if rootOK {
		return "ok", nil, ""
	}
	if resolved != nil && resolved.WorktreePath != "" && !unmigrated {
		return "layout", resolved, ""
	}
	if legacyDir {
		issues := filepath.Join(repoPath, ".armature")
		return "legacy", &config.Context{
			RepoPath:  repoPath,
			IssuesDir: issues,
			StateDir:  filepath.Join(issues, "state"),
		}, fmt.Sprintf("legacy single-branch layout detected at %s; run `arm bootstrap` to migrate to dual-branch.\n", legacyOpsPath)
	}
	return "error", nil, ""
}
