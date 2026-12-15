// Package amend decides the amend op for an existing issue.
package amend

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/scullxbones/armature/internal/issuetype"
	"github.com/scullxbones/armature/internal/ops"
)

// Plan builds the amend op the shell appends.
//
// issueID is the resolved target. nodeType, dod, and acceptanceJSON are the
// flag values; an empty string leaves that field unchanged. scope and
// contextFiles are written only when the matching Changed bit is set.
// clearContextFiles removes every context file. load runs after the type
// check and before the remaining checks, and supplies the clock sample and
// worker id. Plan does not read the clock, git, or the filesystem.
func Plan(
	issueID, nodeType, dod, acceptanceJSON string,
	scope []string,
	scopeChanged bool,
	contextFiles []string,
	contextFilesChanged, clearContextFiles bool,
	load func() (now int64, workerID string, err error),
) (ops.Op, error) {
	if err := rejectAmendType(nodeType); err != nil {
		return ops.Op{}, err
	}
	now, workerID, err := load()
	if err != nil {
		return ops.Op{}, err
	}
	payload, err := amendPayload(nodeType, dod, acceptanceJSON, scope, scopeChanged, contextFiles, contextFilesChanged, clearContextFiles)
	if err != nil {
		return ops.Op{}, err
	}
	return ops.Op{
		Type:      ops.OpAmend,
		TargetID:  issueID,
		Timestamp: now,
		WorkerID:  workerID,
		Payload:   payload,
	}, nil
}

func rejectAmendType(nodeType string) error {
	if nodeType != "" && !issuetype.IsValid(nodeType) {
		return fmt.Errorf("invalid type %q: valid types are %s",
			nodeType, strings.Join(issuetype.All(), ", "))
	}
	return nil
}

func amendPayload(
	nodeType, dod, acceptanceJSON string,
	scope []string,
	scopeChanged bool,
	contextFiles []string,
	contextFilesChanged, clearContextFiles bool,
) (ops.Payload, error) {
	if clearContextFiles && contextFilesChanged {
		return ops.Payload{}, fmt.Errorf("cannot use --clear-context-files and --context-file together")
	}
	raw, err := parseAmendAcceptance(acceptanceJSON)
	if err != nil {
		return ops.Payload{}, err
	}
	payload := ops.Payload{
		NodeType:         nodeType,
		DefinitionOfDone: dod,
		Acceptance:       raw,
	}
	if scopeChanged {
		payload.Scope = scope
	}
	if clearContextFiles {
		payload.ClearContextFiles = true
	} else if contextFilesChanged {
		payload.ContextFiles = contextFiles
	}
	if !amendHasChange(payload, scopeChanged, contextFilesChanged, clearContextFiles) {
		return ops.Payload{}, fmt.Errorf("at least one of --type, --scope, --context-file, --clear-context-files, --acceptance, --dod must be provided")
	}
	return payload, nil
}

func amendHasChange(payload ops.Payload, scopeChanged, contextFilesChanged, clearContextFiles bool) bool {
	return payload.NodeType != "" ||
		scopeChanged ||
		contextFilesChanged ||
		clearContextFiles ||
		len(payload.Acceptance) != 0 ||
		payload.DefinitionOfDone != ""
}

func parseAmendAcceptance(acceptanceJSON string) (json.RawMessage, error) {
	if acceptanceJSON == "" {
		return nil, nil
	}
	var raw json.RawMessage
	if err := json.Unmarshal([]byte(acceptanceJSON), &raw); err != nil {
		return nil, fmt.Errorf("invalid --acceptance JSON: %w", err)
	}
	return raw, nil
}
