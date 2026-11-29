package ops

// Dual wire flags (WorktreePath + ClearWorktreePath) are the JSONL encoding,
// not the writer contract: empty WorktreePath means leave, not clear.
type worktreeAction uint8

const (
	WorktreeUnchanged worktreeAction = iota
	WorktreeClear
	WorktreeSet
)

type WorktreeRestore struct {
	Action worktreeAction
	Path   string
}

// A Set with an empty path encodes as Clear because an empty worktree_path
// is indistinguishable from omitempty leave.
func encodeWorktree(w WorktreeRestore) (worktreePath string, clear bool) {
	switch w.Action {
	case WorktreeClear:
		return "", true
	case WorktreeSet:
		if w.Path == "" {
			return "", true
		}
		return w.Path, false
	default:
		return "", false
	}
}

// DecodeWorktreeRestore lets ClearWorktreePath win when both wire flags are set.
func DecodeWorktreeRestore(p Payload) WorktreeRestore {
	if p.ClearWorktreePath {
		return WorktreeRestore{Action: WorktreeClear}
	}
	if p.WorktreePath != "" {
		return WorktreeRestore{Action: WorktreeSet, Path: p.WorktreePath}
	}
	return WorktreeRestore{Action: WorktreeUnchanged}
}

func (w WorktreeRestore) Apply(current string) string {
	switch w.Action {
	case WorktreeClear:
		return ""
	case WorktreeSet:
		return w.Path
	default:
		return current
	}
}

type Compensation struct {
	To                                string
	RestoreClaim                      bool
	RestoreClaimedBy                  string
	RestoreClaimedAt                  int64
	RestoreClaimTTL                   int
	RestoreLastHeartbeat              int64
	RestoreLastClaimingWorkerActivity int64
	RestoreClaimToken                 string
	IfClaimToken                      string
	Worktree                          WorktreeRestore
}

func (c Compensation) Encode() Payload {
	path, clear := encodeWorktree(c.Worktree)
	return Payload{
		To:                                c.To,
		RestoreClaim:                      c.RestoreClaim,
		RestoreClaimedBy:                  c.RestoreClaimedBy,
		RestoreClaimedAt:                  c.RestoreClaimedAt,
		RestoreClaimTTL:                   c.RestoreClaimTTL,
		RestoreLastHeartbeat:              c.RestoreLastHeartbeat,
		RestoreLastClaimingWorkerActivity: c.RestoreLastClaimingWorkerActivity,
		RestoreClaimToken:                 c.RestoreClaimToken,
		IfClaimToken:                      c.IfClaimToken,
		WorktreePath:                      path,
		ClearWorktreePath:                 clear,
	}
}
