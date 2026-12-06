package ops

import (
	"encoding/json"
	"fmt"
	"path/filepath"

	"github.com/scullxbones/armature/internal/ports"
)

// OpGateEvidence records a wrapper-observed gate run on the invoking worker's log.
const OpGateEvidence = "gate-evidence"

// GateEvidence is the payload of a gate-evidence op: the process that observed
// the exit status writes the record. Dirty-tree runs set Uncommitted and are
// not citable. CI is set only when the wrapper observes GitHub Actions
// (GITHUB_ACTIONS=true plus non-empty GITHUB_RUN_ID and GITHUB_REPOSITORY).
// A lone GITHUB_ACTIONS=true does not count. ActionsRunID and
// ActionsRepository are audit fields; PromotionReadyEvidence does not read
// them (ADR 0026: local runs never count as promotion-ready gate evidence).
type GateEvidence struct {
	Profile           string   `json:"profile"`
	Command           []string `json:"command"`
	HeadSHA           string   `json:"head_sha"`
	Start             int64    `json:"start"`
	End               int64    `json:"end"`
	Exit              int      `json:"exit"`
	Uncommitted       bool     `json:"uncommitted,omitempty"`
	CI                bool     `json:"ci,omitempty"`
	ActionsRunID      string   `json:"actions_run_id,omitempty"`
	ActionsRepository string   `json:"actions_repository,omitempty"`
	OutputHash        string   `json:"output_hash,omitempty"`
	OutputHead        string   `json:"output_head,omitempty"`
	OutputTail        string   `json:"output_tail,omitempty"`
	LogPath           string   `json:"log_path,omitempty"`
}

// Citable reports whether the run can satisfy a gate criterion (clean tree, exit 0).
func (e GateEvidence) Citable() bool {
	return !e.Uncommitted && e.Exit == 0
}

// PromotionReadyEvidence reports whether the run satisfies ADR 0026 R2 for
// promotion-ready: citable full profile recorded in CI at the given head.
// It does not consult ActionsRunID. Callers that must bind a specific
// Actions run add that check themselves.
func (e GateEvidence) PromotionReadyEvidence(headSHA string) bool {
	return e.Citable() && e.CI && e.Profile == "full" && e.HeadSHA == headSHA
}

// AppendGateEvidence writes a gate-evidence op to the invoking worker's log.
func AppendGateEvidence(pio ports.IO, logPath, workerID string, ev GateEvidence) error {
	payload, err := json.Marshal(ev)
	if err != nil {
		return fmt.Errorf("marshal gate evidence: %w", err)
	}
	line, err := marshalVersioned(OpGateEvidence, ev.Profile, ev.Start, workerID, payload, 0)
	if err != nil {
		return fmt.Errorf("marshal gate evidence op: %w", err)
	}
	return pio.FS.Append(logPath, append(line, '\n'))
}

// AppendGateEvidenceAndCommit appends evidence and, in dual-branch mode, commits the log.
func AppendGateEvidenceAndCommit(pio ports.IO, logPath, worktreePath, workerID string, ev GateEvidence, gc GitCommitter) error {
	if err := AppendGateEvidence(pio, logPath, workerID, ev); err != nil {
		return err
	}
	if worktreePath == "" {
		return nil
	}
	relPath, err := filepath.Rel(worktreePath, logPath)
	if err != nil {
		return fmt.Errorf("resolve relative log path: %w", err)
	}
	workerPrefix := workerID
	if len(workerPrefix) > 8 {
		workerPrefix = workerPrefix[:8]
	}
	message := fmt.Sprintf("ops: %s %s by %s", OpGateEvidence, ev.Profile, workerPrefix)
	return gc.CommitWorktreeOp(relPath, message)
}

func readGateEvidence(pio ports.IO, logPath string) ([]GateEvidence, error) {
	lines, err := pio.FS.ReadLogFromOffset(logPath, 0)
	if err != nil {
		return nil, err
	}
	var out []GateEvidence
	var nInvalid int
	for _, line := range lines {
		ev, ok, err := parseGateEvidenceLine(line)
		if err != nil {
			nInvalid++
			continue
		}
		if ok {
			out = append(out, ev)
		}
	}
	if nInvalid > 0 {
		return nil, fmt.Errorf("discarded %d invalid gate-evidence line(s)", nInvalid)
	}
	return out, nil
}

// ReadAllGateEvidence loads gate-evidence ops from every worker log under opsDir.
func ReadAllGateEvidence(pio ports.IO, opsDir string) ([]GateEvidence, error) {
	files, err := pio.FS.ListLogFiles(opsDir)
	if err != nil {
		return nil, err
	}
	var out []GateEvidence
	for _, file := range files {
		evs, err := readGateEvidence(pio, file)
		if err != nil {
			return nil, err
		}
		out = append(out, evs...)
	}
	return out, nil
}

func parseGateEvidenceLine(line []byte) (GateEvidence, bool, error) {
	var raw []json.RawMessage
	if err := json.Unmarshal(line, &raw); err != nil {
		return GateEvidence{}, false, nil
	}
	if len(raw) < 1 {
		return GateEvidence{}, false, nil
	}
	var opType string
	if err := json.Unmarshal(raw[0], &opType); err != nil {
		return GateEvidence{}, false, nil
	}
	if opType != OpGateEvidence {
		return GateEvidence{}, false, nil
	}
	if len(raw) < 5 {
		return GateEvidence{}, false, fmt.Errorf("invalid gate evidence payload: op array must have at least 5 elements")
	}
	var ev GateEvidence
	if err := json.Unmarshal(raw[4], &ev); err != nil {
		return GateEvidence{}, false, fmt.Errorf("invalid gate evidence payload: %w", err)
	}
	return ev, true, nil
}
