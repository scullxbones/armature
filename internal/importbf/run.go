package importbf

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/scullxbones/armature/internal/issueid"
	"github.com/scullxbones/armature/internal/issuetype"
	"github.com/scullxbones/armature/internal/ops"
)

// Run parses an import file and decides the ops and the line the shell prints.
// path is the file name; its extension selects CSV or JSON. data is the file
// body. source is the optional source id. dryRun reports the line and does not
// call open. format is the command format string; only "json" selects the JSON
// line. open loads the worker and the op append. Run calls it only when
// writing, after every item has validated. now from that call is the timestamp
// on every op. Run does not read the clock, git, or the filesystem.
func Run(
	path string,
	data []byte,
	source string,
	dryRun bool,
	format string,
	open func() (now int64, workerID string, appendOp func(op ops.Op) error, err error),
) (string, error) {
	items, err := parseFile(path, data)
	if err != nil {
		return "", err
	}
	if err := validateItems(items); err != nil {
		return "", err
	}
	if dryRun {
		return reportLine(idList(items), true, format), nil
	}
	now, workerID, appendOp, err := open()
	if err != nil {
		return "", err
	}
	ids, err := writeItems(items, source, now, workerID, appendOp)
	if err != nil {
		return "", err
	}
	return reportLine(ids, false, format), nil
}

func parseFile(path string, data []byte) ([]ImportedIssue, error) {
	ext := strings.ToLower(filepath.Ext(path))
	var items []ImportedIssue
	var err error
	switch ext {
	case ".csv":
		items, err = ParseCSV(data)
	case ".json":
		items, err = ParseJSON(data)
	default:
		return nil, fmt.Errorf("unsupported file extension %q: use .csv or .json", ext)
	}
	if err != nil {
		return nil, fmt.Errorf("parse file: %w", err)
	}
	return items, nil
}

func validateItems(items []ImportedIssue) error {
	for _, item := range items {
		if err := issueid.Validate(item.ID); err != nil {
			return fmt.Errorf("item %s: %w", item.ID, err)
		}
		if err := validateType(item); err != nil {
			return err
		}
	}
	return nil
}

func validateType(item ImportedIssue) error {
	if item.Type == "" || issuetype.IsValid(item.Type) {
		return nil
	}
	return fmt.Errorf("item %s: invalid type %q: valid types are %s",
		item.ID, item.Type, strings.Join(issuetype.All(), ", "))
}

func idList(items []ImportedIssue) []string {
	ids := make([]string, len(items))
	for i := range items {
		ids[i] = items[i].ID
	}
	return ids
}

func writeItems(items []ImportedIssue, source string, now int64, workerID string, appendOp func(ops.Op) error) ([]string, error) {
	var ids []string
	for _, item := range items {
		if err := appendOp(newCreateOp(item, now, workerID)); err != nil {
			return nil, fmt.Errorf("emit create op for %s: %w", item.ID, err)
		}
		ids = append(ids, item.ID)
		if source == "" {
			continue
		}
		if err := appendOp(newSourceLinkOp(item.ID, source, now, workerID)); err != nil {
			return nil, fmt.Errorf("emit source-link op for %s: %w", item.ID, err)
		}
	}
	return ids, nil
}

func newCreateOp(item ImportedIssue, now int64, workerID string) ops.Op {
	return ops.Op{
		Type:      ops.OpCreate,
		TargetID:  item.ID,
		Timestamp: now,
		WorkerID:  workerID,
		Payload: ops.Payload{
			Title:    item.Title,
			NodeType: item.Type,
			Parent:   item.Parent,
			Scope:    item.Scope,
		},
	}
}

func newSourceLinkOp(id, source string, now int64, workerID string) ops.Op {
	return ops.Op{
		Type:      ops.OpSourceLink,
		TargetID:  id,
		Timestamp: now,
		WorkerID:  workerID,
		Payload:   ops.Payload{SourceID: source},
	}
}

func reportLine(ids []string, dryRun bool, format string) string {
	if format == "json" {
		return jsonLine(ids, dryRun)
	}
	if dryRun {
		return fmt.Sprintf("dry-run: would import %d items", len(ids))
	}
	return fmt.Sprintf("imported %d items", len(ids))
}

func jsonLine(ids []string, dryRun bool) string {
	body := map[string]any{
		"created":   len(ids),
		"issue_ids": ids,
	}
	if dryRun {
		body["dry_run"] = true
	}
	return marshalLine(body)
}

func marshalLine(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}
