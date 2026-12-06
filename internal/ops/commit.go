package ops

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/scullxbones/armature/internal/ports"
)

// GitCommitter is the interface for committing a file change in a worktree.
type GitCommitter interface {
	CommitWorktreeOp(relPath, message string) error
}

// AppendAndCommit appends op to logPath and, if worktreePath is non-empty,
// commits the log file to the worktree's branch via gc.
// Pass worktreePath="" (and gc=nil) for single-branch mode — commit is skipped.
func AppendAndCommit(pio ports.IO, logPath, worktreePath string, op Op, gc GitCommitter) error {
	_, err := AppendAndCommitIf(pio, logPath, worktreePath, op, gc, nil)
	return err
}

// AppendAndCommitIf appends op unless proceed returns false while the
// per-log lock is held. A skipped append does not commit. A nil proceed
// always writes.
func AppendAndCommitIf(pio ports.IO, logPath, worktreePath string, op Op, gc GitCommitter, proceed func() (bool, error)) (bool, error) {
	wrote, err := appendOpIf(pio, logPath, op, proceed)
	if err != nil || !wrote {
		return wrote, err
	}
	if worktreePath == "" {
		return true, nil
	}

	relPath, err := filepath.Rel(worktreePath, logPath)
	if err != nil {
		return false, fmt.Errorf("resolve relative log path: %w", err)
	}

	message := fmt.Sprintf("ops: %s %s by %s", strings.ToLower(op.Type), op.TargetID, TruncateWorkerID(op.WorkerID, 8))
	if err := gc.CommitWorktreeOp(relPath, message); err != nil {
		return false, err
	}
	return true, nil
}

// AppendOpsAndCommit appends proposed ops in one file write and, if
// worktreePath is non-empty, commits the log file once. An empty slice is a
// no-op. Pass worktreePath="" (and gc=nil) for single-branch mode.
func AppendOpsAndCommit(pio ports.IO, logPath, worktreePath string, proposed []Op, gc GitCommitter) error {
	if len(proposed) == 0 {
		return nil
	}
	if err := AppendOps(pio, logPath, proposed); err != nil {
		return err
	}
	if worktreePath == "" {
		return nil
	}
	relPath, err := filepath.Rel(worktreePath, logPath)
	if err != nil {
		return fmt.Errorf("resolve relative log path: %w", err)
	}
	message := fmt.Sprintf("ops: append %d ops by %s", len(proposed), TruncateWorkerID(proposed[0].WorkerID, 8))
	if len(proposed) == 1 {
		op := proposed[0]
		message = fmt.Sprintf("ops: %s %s by %s", strings.ToLower(op.Type), op.TargetID, TruncateWorkerID(op.WorkerID, 8))
	}
	return gc.CommitWorktreeOp(relPath, message)
}

// TruncateWorkerID returns the leading n bytes of id, or id if it is shorter.
func TruncateWorkerID(id string, n int) string {
	if len(id) > n {
		return id[:n]
	}
	return id
}
