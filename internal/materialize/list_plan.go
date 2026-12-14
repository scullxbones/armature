package materialize

import (
	"slices"
	"sort"

	"github.com/scullxbones/armature/internal/ops"
)

// ListQuery is the arm list filter. HostURL is the canonical GitHub issue
// URL the command already parsed. Zero values select every issue.
type ListQuery struct {
	Parent   string
	Type     string
	Status   string
	HostURL  string
	Terminal bool
}

// ListPlan is the sorted issue ids arm list prints, plus whether a filter was set.
type ListPlan struct {
	IDs      []string
	Filtered bool
}

// PlanList selects index entries that match q. Ids are sorted. A nil index selects nothing.
func PlanList(index Index, q ListQuery) ListPlan {
	ids := make([]string, 0, len(index))
	for id, entry := range index {
		if keepListEntry(entry, q) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ListPlan{IDs: ids, Filtered: listFiltered(q)}
}

func keepListEntry(entry IndexEntry, q ListQuery) bool {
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

func parentMatches(entry IndexEntry, q ListQuery) bool {
	if q.Parent == "" {
		return true
	}
	return entry.Parent == q.Parent
}

func typeMatches(entry IndexEntry, q ListQuery) bool {
	if q.Type == "" {
		return true
	}
	return entry.Type == q.Type
}

func statusMatches(entry IndexEntry, q ListQuery) bool {
	if q.Status == "" {
		return true
	}
	return entry.Status == q.Status
}

func terminalMatches(entry IndexEntry, q ListQuery) bool {
	if !q.Terminal {
		return true
	}
	return ops.IsTerminalStatus(entry.Status)
}

func hostMatches(entry IndexEntry, q ListQuery) bool {
	if q.HostURL == "" {
		return true
	}
	return slices.Contains(entry.LiveHostURLs, q.HostURL)
}

func listFiltered(q ListQuery) bool {
	if q.Parent != "" {
		return true
	}
	if q.Type != "" {
		return true
	}
	if q.Status != "" {
		return true
	}
	if q.Terminal {
		return true
	}
	if q.HostURL != "" {
		return true
	}
	return false
}
