package materialize

import (
	"slices"
	"sort"

	"github.com/scullxbones/armature/internal/ops"
)

// listQuery is the arm list filter. hostURL is the canonical GitHub issue
// URL the command already parsed. Zero values select every issue.
type listQuery struct {
	parent   string
	typ      string
	status   string
	hostURL  string
	terminal bool
}

// PlanList selects index entries matching the filters. Ids are sorted.
// filtered reports whether any filter was set. A nil index selects nothing.
// hostURL is the canonical GitHub issue URL, already parsed by the command.
func PlanList(index Index, parent, issueType, status, hostURL string, terminal bool) (ids []string, filtered bool) {
	q := listQuery{parent: parent, typ: issueType, status: status, hostURL: hostURL, terminal: terminal}
	ids = make([]string, 0, len(index))
	for id, entry := range index {
		if keepListEntry(entry, q) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids, listFiltered(q)
}

func keepListEntry(entry IndexEntry, q listQuery) bool {
	if !parentMatches(entry, q) {
		return false
	}
	if !typeMatches(entry, q) {
		return false
	}
	if !statusMatches(entry, q) {
		return false
	}
	if !terminalMatches(entry, q) {
		return false
	}
	if !hostMatches(entry, q) {
		return false
	}
	return true
}

func parentMatches(entry IndexEntry, q listQuery) bool {
	if q.parent == "" {
		return true
	}
	return entry.Parent == q.parent
}

func typeMatches(entry IndexEntry, q listQuery) bool {
	if q.typ == "" {
		return true
	}
	return entry.Type == q.typ
}

func statusMatches(entry IndexEntry, q listQuery) bool {
	if q.status == "" {
		return true
	}
	return entry.Status == q.status
}

func terminalMatches(entry IndexEntry, q listQuery) bool {
	if !q.terminal {
		return true
	}
	return ops.IsTerminalStatus(entry.Status)
}

func hostMatches(entry IndexEntry, q listQuery) bool {
	if q.hostURL == "" {
		return true
	}
	return slices.Contains(entry.LiveHostURLs, q.hostURL)
}

func listFiltered(q listQuery) bool {
	if q.parent != "" {
		return true
	}
	if q.typ != "" {
		return true
	}
	if q.status != "" {
		return true
	}
	if q.terminal {
		return true
	}
	if q.hostURL != "" {
		return true
	}
	return false
}
