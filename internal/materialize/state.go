package materialize

import (
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/scullxbones/armature/internal/attestation"
	claimpkg "github.com/scullxbones/armature/internal/claim"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/ports"
)

// ClaimStale reports whether this issue's claim has expired as of now (Unix seconds).
func (i *Issue) ClaimStale(now int64) bool {
	if i == nil || i.ClaimedBy == "" {
		return false
	}
	return !claimpkg.LeaseLive(i.lease(), now)
}

func (i *Issue) lease() claimpkg.Lease {
	return claimpkg.LeaseFromClocks(
		i.Status, i.ClaimedBy, i.ClaimToken,
		i.ClaimedAt, i.LastHeartbeat, i.LastClaimingWorkerActivity,
		i.ClaimTTL, i.WorktreePath,
	)
}

// HeldByExactWorkerAndClaimToken reports whether this issue is, right now, held by exactly the
// claim identified by workerID and claimToken.
func (i *Issue) HeldByExactWorkerAndClaimToken(workerID, claimToken string) bool {
	if i == nil || claimToken == "" {
		return false
	}
	return i.Status == ops.StatusClaimed &&
		i.ClaimedBy == workerID &&
		i.ClaimToken == claimToken
}

// Issue represents the full materialized state of a single work item.
type Issue struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Status string `json:"status"`
	// RollupStatusBefore records the status RunRollup replaced when it promoted
	// this issue to merged, marking that promotion as derived rather than
	// asserted by an op. RunRollup restores it before recomputing, so a promoted
	// parent whose child later leaves a terminal state is retracted instead of
	// latching merged. Empty for every issue whose status came from the log —
	// including one an op actually transitioned to merged, which rollup must
	// never walk back. See TOPTIER-B1.
	RollupStatusBefore     string                              `json:"rollup_status_before,omitempty"`
	Title                  string                              `json:"title"`
	Parent                 string                              `json:"parent,omitempty"`
	Children               []string                            `json:"children"`
	BlockedBy              []string                            `json:"blocked_by"`
	Blocks                 []string                            `json:"blocks"`
	Assignee               string                              `json:"assignee,omitempty"`
	Priority               string                              `json:"priority,omitempty"`
	EstComplexity          string                              `json:"estimated_complexity,omitempty"`
	DefinitionOfDone       string                              `json:"definition_of_done,omitempty"`
	Scope                  []string                            `json:"scope"`
	ContextFiles           []string                            `json:"context_files,omitempty"`
	Acceptance             json.RawMessage                     `json:"acceptance,omitempty"`
	Context                json.RawMessage                     `json:"context,omitempty"`
	SourceCitation         json.RawMessage                     `json:"source_citation,omitempty"`
	Provenance             Provenance                          `json:"provenance"`
	DecisionRefs           []string                            `json:"decision_refs"`
	Outcome                string                              `json:"outcome,omitempty"`
	PriorOutcomes          []string                            `json:"prior_outcomes,omitempty"`
	Notes                  []Note                              `json:"notes,omitempty"`
	Decisions              []Decision                          `json:"decisions,omitempty"`
	SourceLinks            []SourceLink                        `json:"source_links,omitempty"`
	HostRefs               []HostRef                           `json:"host_refs,omitempty"`
	CitationAcceptances    []CitationAcceptance                `json:"citation_acceptances,omitempty"`
	AssessmentAttestations []attestation.AssessmentAttestation `json:"assessment_attestations,omitempty"`
	ClaimedBy              string                              `json:"claimed_by,omitempty"`
	ClaimedAt              int64                               `json:"claimed_at,omitempty"`
	// ClaimToken is the unique per-claim nonce (see ops.Payload.ClaimToken) of
	// the claim currently held. Cleared whenever ClaimedBy/ClaimedAt are
	// cleared (transition to open). Used by applyTransition to validate a
	// compensating rollback op is still targeting the exact claim it was
	// written to compensate for, rather than a later one. Omitted (empty) for
	// issues materialized from op logs written before this field existed.
	ClaimToken    string `json:"claim_token,omitempty"`
	ClaimTTL      int    `json:"claim_ttl,omitempty"`
	LastHeartbeat int64  `json:"last_heartbeat,omitempty"`
	// LastClaimingWorkerActivity is bumped only by applyClaim, applyHeartbeat,
	// and applyTransition, and only when the op's WorkerID matches ClaimedBy.
	// Unlike Updated (which every op handler bumps, regardless of which worker
	// authored the op), this field isolates liveness signal attributable to the
	// worker that actually holds the claim, so a third party's note/link/etc.
	// on the issue can never be mistaken for the claiming worker still being
	// alive. See docs/design/recovery-state-machine.md.
	LastClaimingWorkerActivity int64  `json:"last_claiming_worker_activity,omitempty"`
	WorktreePath               string `json:"worktree_path,omitempty"`
	Branch                     string `json:"branch,omitempty"`
	PR                         string `json:"pr,omitempty"`
	Base                       string `json:"base,omitempty"`
	Tip                        string `json:"tip,omitempty"`
	IntegrationBranch          string `json:"integration_branch,omitempty"`
	TargetSHA                  string `json:"target_sha,omitempty"`
	CombinedPatchID            string `json:"combined_patch_id,omitempty"`
	MatchedCommit              string `json:"matched_commit,omitempty"`
	AssignedWorker             string `json:"assigned_worker,omitempty"`
	PreferredModel             string `json:"preferred_model,omitempty"`
	Updated                    int64  `json:"updated"`
}

type Provenance struct {
	Method       string `json:"method"`
	Confidence   string `json:"confidence"`
	SourceWorker string `json:"source_worker"`
	DAGConfirmed bool   `json:"dag_confirmed,omitempty"`
}

// SourceLink records a reference from an issue to an external source entry.
type SourceLink struct {
	SourceEntryID string `json:"source_entry_id"`
	SourceURL     string `json:"source_url,omitempty"`
	Title         string `json:"title,omitempty"`
}

type HostRef struct {
	URL       string `json:"url"`
	Role      string `json:"role,omitempty"`
	At        int64  `json:"at"`
	WorkerID  string `json:"worker_id"`
	Withdrawn bool   `json:"withdrawn,omitempty"`
}

type Note struct {
	ID        string `json:"id,omitempty"`
	WorkerID  string `json:"worker_id"`
	Timestamp int64  `json:"timestamp"`
	Msg       string `json:"msg"`
	Deleted   bool   `json:"deleted,omitempty"`
}

type Decision struct {
	Topic     string   `json:"topic"`
	Choice    string   `json:"choice"`
	Rationale string   `json:"rationale"`
	Affects   []string `json:"affects"`
	WorkerID  string   `json:"worker_id"`
	Timestamp int64    `json:"timestamp"`
}

// CitationAcceptance records that a worker accepted a source citation for an issue.
type CitationAcceptance struct {
	WorkerID                  string `json:"worker_id"`
	Timestamp                 int64  `json:"timestamp"`
	ConfirmedNoninteractively bool   `json:"confirmed_noninteractively,omitempty"`
	SourceEntryID             string `json:"source_entry_id,omitempty"`
}

// IndexEntry is the denormalized summary stored in index.json.
type IndexEntry struct {
	Status         string   `json:"status"`
	Type           string   `json:"type"`
	Parent         string   `json:"parent,omitempty"`
	Children       []string `json:"children,omitempty"`
	BlockedBy      []string `json:"blocked_by,omitempty"`
	Blocks         []string `json:"blocks,omitempty"`
	Assignee       string   `json:"assignee,omitempty"`
	AssignedWorker string   `json:"assigned_worker,omitempty"`
	Updated        int64    `json:"updated"`
	Title          string   `json:"title"`
	Outcome        string   `json:"outcome,omitempty"`
	Scope          []string `json:"scope,omitempty"`
	Branch         string   `json:"branch,omitempty"`
	PR             string   `json:"pr,omitempty"`
	CurrentHostURL string   `json:"current_host_url,omitempty"`
	LiveHostURLs   []string `json:"live_host_urls,omitempty"`
}

type Index map[string]IndexEntry

func WriteIssue(pio ports.IO, issuesDir string, issue Issue) error {
	return pio.FS.WriteIssueJSON(issuesDir, issue.ID, issue)
}

func LoadIssue(pio ports.IO, path string) (Issue, error) {
	var issue Issue
	err := pio.FS.LoadIssueJSON(path, &issue)
	if err != nil {
		return Issue{}, err
	}
	issue.Scope = ops.DecodeScope(issue.Scope)
	issue.ContextFiles = ops.DecodeContextFiles(issue.ContextFiles)
	return issue, nil
}

// LoadAllIssues loads all previously materialized issues from the given directory.
// Returns a map of issueID -> *Issue and an error if reading fails.
func LoadAllIssues(pio ports.IO, issuesDir string) (map[string]*Issue, error) {
	issues := make(map[string]*Issue)

	issueIDs, err := pio.FS.ReadIssuesDir(issuesDir)
	if err != nil {
		return nil, err
	}

	for _, issueID := range issueIDs {
		issuePath := filepath.Join(issuesDir, issueID+".json")
		issue, err := LoadIssue(pio, issuePath)
		if err != nil {
			return nil, fmt.Errorf("load issue %s: %w", issueID, err)
		}
		issues[issueID] = &issue
	}

	return issues, nil
}

func WriteIndex(pio ports.IO, path string, index Index) error {
	return pio.FS.WriteCheckpointJSON(path, index)
}

func LoadIndex(pio ports.IO, path string) (Index, error) {
	var index Index
	if err := pio.FS.LoadCheckpointJSON(path, &index); err != nil {
		return nil, err
	}
	if index == nil {
		index = make(Index)
	}
	return index, nil
}
