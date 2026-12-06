package adapters

import "github.com/scullxbones/armature/internal/ports"

// Plain values live in ports. These aliases keep existing adapter and cmd
// call sites compiling while domain code depends on ports directly.
type (
	DirtyEntry      = ports.DirtyEntry
	LogEntry        = ports.LogEntry
	DiffStatusEntry = ports.DiffStatusEntry
	CommitWalkEntry = ports.CommitWalkEntry
	BlobRef         = ports.BlobRef
	BlobResult      = ports.BlobResult
	HookInput       = ports.HookInput
	HookResult      = ports.HookResult
	Version         = ports.Version
)

// ErrRemoteRefMissing is the sentinel for an absent advertised remote ref.
var ErrRemoteRefMissing = ports.ErrRemoteRefMissing

// IsRemoteRefMissing reports whether err is an absent advertised remote ref.
func IsRemoteRefMissing(err error) bool { return ports.IsRemoteRefMissing(err) }

// ParseGitVersionOutput parses `git --version` stdout.
func ParseGitVersionOutput(out string) (Version, error) {
	return ports.ParseGitVersionOutput(out)
}

// OpsGitignore is the ignore body bootstrap writes into the ops worktree.
const OpsGitignore = ports.OpsGitignore
