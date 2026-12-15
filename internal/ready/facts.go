package ready

import "github.com/scullxbones/armature/internal/dag"

// Facts is one issue's ready-queue input. Callers build it with NewFacts.
// The package reads the fields; callers do not.
type Facts struct {
	typ                        string
	status                     string
	parent                     string
	title                      string
	priority                   string
	assignedWorker             string
	estComplexity              string
	confidence                 string
	claimedBy                  string
	claimedAt                  int64
	lastHeartbeat              int64
	lastClaimingWorkerActivity int64
	claimTTL                   int
	claimStale                 bool
	scope                      []string
	children                   []string
	blockedBy                  []string
	blocks                     []string
}

// NewFacts builds the input for PlanQueue and StaleClaims.
// kind is the issue type. Empty slices mean none.
func NewFacts(
	kind, status, parent, title, priority, assignedWorker, estComplexity, confidence, claimedBy string,
	claimedAt, lastHeartbeat, lastActivity int64,
	claimTTL int,
	claimStale bool,
	scope, children, blockedBy, blocks []string,
) Facts {
	return Facts{
		typ:                        kind,
		status:                     status,
		parent:                     parent,
		title:                      title,
		priority:                   priority,
		assignedWorker:             assignedWorker,
		estComplexity:              estComplexity,
		confidence:                 confidence,
		claimedBy:                  claimedBy,
		claimedAt:                  claimedAt,
		lastHeartbeat:              lastHeartbeat,
		lastClaimingWorkerActivity: lastActivity,
		claimTTL:                   claimTTL,
		claimStale:                 claimStale,
		scope:                      scope,
		children:                   children,
		blockedBy:                  blockedBy,
		blocks:                     blocks,
	}
}

func graphFromFacts(facts map[string]Facts) *dag.Graph {
	nodeIndex := make(map[string]*dag.Node, len(facts))
	for id, f := range facts {
		nodeIndex[id] = &dag.Node{
			ID:        id,
			Title:     f.title,
			Type:      f.typ,
			Parent:    f.parent,
			Children:  f.children,
			BlockedBy: f.blockedBy,
			Blocks:    f.blocks,
		}
	}
	return dag.FromIndex(nodeIndex)
}
