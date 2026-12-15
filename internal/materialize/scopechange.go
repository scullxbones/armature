package materialize

import (
	"slices"
	"strings"

	"github.com/scullxbones/armature/internal/ops"
)

// ScopeChanges returns the scope-rename and scope-delete ops implied by a
// post-commit name-status diff. diff is the git output. now is the timestamp
// for every op. A nil index selects nothing. A rename matches the first scope
// entry that contains the old path. A delete matches a scope entry equal to
// the deleted path. Issue order follows the index.
func ScopeChanges(diff string, index Index, now int64, workerID string) []ops.Op {
	var found []ops.Op
	for line := range strings.SplitSeq(strings.TrimSpace(diff), "\n") {
		found = append(found, scopeOpsForLine(line, index, now, workerID)...)
	}
	return found
}

func scopeOpsForLine(line string, index Index, now int64, workerID string) []ops.Op {
	fields := strings.Split(line, "\t")
	if len(fields) < 2 {
		return nil
	}
	status := fields[0]
	if strings.HasPrefix(status, "R") && len(fields) >= 3 {
		return scopeRenames(index, fields[1], fields[2], now, workerID)
	}
	if status == "D" {
		return scopeDeletes(index, fields[1], now, workerID)
	}
	return nil
}

func scopeRenames(index Index, oldPath, newPath string, now int64, workerID string) []ops.Op {
	var found []ops.Op
	for issueID, entry := range index {
		op, ok := scopeRename(issueID, entry.Scope, oldPath, newPath, now, workerID)
		if ok {
			found = append(found, op)
		}
	}
	return found
}

func scopeRename(issueID string, scope []string, oldPath, newPath string, now int64, workerID string) (ops.Op, bool) {
	for _, entry := range scope {
		if strings.Contains(entry, oldPath) {
			return scopeOp(ops.OpScopeRename, issueID, now, workerID, ops.Payload{OldPath: oldPath, NewPath: newPath}), true
		}
	}
	return ops.Op{}, false
}

func scopeDeletes(index Index, deletedPath string, now int64, workerID string) []ops.Op {
	var found []ops.Op
	for issueID, entry := range index {
		if slices.Contains(entry.Scope, deletedPath) {
			found = append(found, scopeOp(ops.OpScopeDelete, issueID, now, workerID, ops.Payload{DeletedPath: deletedPath}))
		}
	}
	return found
}

func scopeOp(opType, issueID string, now int64, workerID string, payload ops.Payload) ops.Op {
	return ops.Op{
		Type:      opType,
		TargetID:  issueID,
		Timestamp: now,
		WorkerID:  workerID,
		Payload:   payload,
	}
}
