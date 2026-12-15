package decompose

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/scullxbones/armature/internal/issuetype"
	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/validate"
)

// Apply decides schema, example, a missing plan, dry-run, and a real apply,
// and returns the stdout text, including its trailing newline.
//
// schema wins over example. A missing planPath is the required-flag error.
// state nil is an empty issue map. dryRun validates through DryRunApplyPlan
// and does not call commit. Otherwise commit performs the write and its
// entries are what the text reports. structured selects the issues envelope;
// human is the would-create or Applied lines.
//
// Apply does not read the clock, git, or the filesystem. The shell's commit
// calls ApplyPlan with the clock.
func Apply(
	schema, example bool,
	planPath string,
	plan *Plan,
	state *materialize.State,
	sources validate.SourceSet,
	generateIDs bool,
	root string,
	dryRun, structured bool,
	commit func(plan *Plan, state *materialize.State, opts ApplyOptions) ([]DryRunEntry, error),
) (string, error) {
	if schema {
		return schemaText()
	}
	if example {
		return exampleText()
	}
	if planPath == "" {
		return "", fmt.Errorf("required flag \"plan\" not set")
	}
	entries, err := applyEntries(plan, state, sources, generateIDs, root, dryRun, commit)
	if err != nil {
		return "", err
	}
	if structured {
		return envelopeText(entries, dryRun)
	}
	return humanText(entries, dryRun), nil
}

func applyEntries(
	plan *Plan,
	state *materialize.State,
	sources validate.SourceSet,
	generateIDs bool,
	root string,
	dryRun bool,
	commit func(plan *Plan, state *materialize.State, opts ApplyOptions) ([]DryRunEntry, error),
) ([]DryRunEntry, error) {
	if state == nil {
		state = materialize.NewState()
	}
	opts := ApplyOptions{GenerateIDs: generateIDs, Root: root, Sources: sources}
	if dryRun {
		return DryRunApplyPlan(plan, state, opts)
	}
	return commit(plan, state, opts)
}

func humanText(entries []DryRunEntry, dryRun bool) string {
	var b strings.Builder
	if !dryRun {
		fmt.Fprintf(&b, "Applied %d issues from plan\n", len(entries))
		return b.String()
	}
	for _, entry := range entries {
		fmt.Fprintf(&b, "would create: %s (%s)\n", entry.ID, entry.Title)
	}
	fmt.Fprintf(&b, "dry-run: %d issues would be created\n", len(entries))
	return b.String()
}

func envelopeText(entries []DryRunEntry, dryRun bool) (string, error) {
	rows := applyRows(entries, rowAction(dryRun))
	body, err := marshalEnvelope(rows, applyHelp(dryRun, len(rows)))
	if err != nil {
		return "", err
	}
	return body + "\n", nil
}

func rowAction(dryRun bool) string {
	if dryRun {
		return "would_create"
	}
	return "created"
}

type applyRow struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Status string `json:"status"`
	Title  string `json:"title"`
	Action string `json:"action"`
}

func applyRows(entries []DryRunEntry, action string) []applyRow {
	rows := make([]applyRow, 0, len(entries))
	for _, entry := range entries {
		rows = append(rows, applyRow{
			ID:     entry.ID,
			Type:   entry.Type,
			Status: entry.Status,
			Title:  entry.Title,
			Action: action,
		})
	}
	return rows
}

func applyHelp(dryRun bool, count int) []string {
	if dryRun {
		second := "arm dag apply --plan <file> writes the creates"
		if count == 0 {
			return []string{"dry-run: no issues would be created", second}
		}
		return []string{"dry-run: no ops were written", second}
	}
	if count == 0 {
		return []string{"no issues were created", "arm list shows created issues"}
	}
	return []string{"arm list shows created issues", "arm dag transition --issue <id> promotes draft nodes"}
}

// marshalEnvelope writes {count, issues, help} in that order, without HTML
// escaping, matching output.WriteEnvelope. decompose cannot import output.
func marshalEnvelope(rows []applyRow, help []string) (string, error) {
	payload, err := marshalRaw(rows)
	if err != nil {
		return "", fmt.Errorf("marshal envelope payload: %w", err)
	}
	helpJSON, err := marshalRaw(help)
	if err != nil {
		return "", fmt.Errorf("marshal envelope help: %w", err)
	}
	var buf bytes.Buffer
	buf.WriteString(`{"count":`)
	buf.WriteString(strconv.Itoa(len(rows)))
	buf.WriteString(`,"issues":`)
	buf.Write(payload)
	buf.WriteString(`,"help":`)
	buf.Write(helpJSON)
	buf.WriteByte('}')
	return buf.String(), nil
}

func marshalRaw(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

func schemaText() (string, error) {
	out, err := json.MarshalIndent(planSchema(), "", "  ")
	if err != nil {
		return "", err
	}
	return string(out) + "\n", nil
}

func exampleText() (string, error) {
	out, err := json.MarshalIndent(examplePlan(), "", "  ")
	if err != nil {
		return "", err
	}
	return string(out) + "\n", nil
}

func examplePlan() Plan {
	return Plan{
		Version: 1,
		Title:   "Example Decomposition Plan",
		Issues: []PlanIssue{
			{
				ID:     "STORY-001",
				Title:  "User authentication story",
				Type:   "story",
				Source: "00000000-0000-0000-0000-000000000001",
				Notes:  []string{},
			},
			{
				ID:           "TASK-001",
				Title:        "Implement login endpoint",
				Type:         "task",
				Parent:       "STORY-001",
				ContextFiles: []string{"docs/auth-architecture.md"},
				Priority:     "high",
				DoD:          "Login endpoint returns JWT on valid credentials",
				BlockedBy:    []string{},
				Notes:        []string{},
				Source:       "00000000-0000-0000-0000-000000000001",
			},
			{
				ID:        "TASK-002",
				Title:     "Write login integration tests",
				Type:      "task",
				Parent:    "STORY-001",
				Priority:  "medium",
				DoD:       "Integration tests cover happy path and error cases",
				BlockedBy: []string{"TASK-001"},
				Notes:     []string{},
				Source:    "00000000-0000-0000-0000-000000000001",
			},
		},
	}
}

func planSchema() map[string]any {
	return map[string]any{
		"$schema":  "https://json-schema.org/draft/2020-12/schema",
		"title":    "Armature Decomposition Plan",
		"type":     "object",
		"required": []string{"version", "title", "issues"},
		"properties": map[string]any{
			"version": map[string]any{
				"type":        "integer",
				"description": "Schema version — must be the integer 1, not the string \"1\"",
				"enum":        []int{1},
			},
			"title": map[string]any{
				"type":        "string",
				"description": "Human-readable title for the decomposition plan",
			},
			"issues": map[string]any{
				"type":        "array",
				"description": "Ordered list of issues to create",
				"items": map[string]any{
					"type":     "object",
					"required": []string{"id", "title", "type"},
					"properties": map[string]any{
						"id": map[string]any{
							"type":        "string",
							"description": "Unique identifier for this issue within the plan",
						},
						"title": map[string]any{
							"type":        "string",
							"description": "Human-readable title of the issue",
						},
						"type": map[string]any{
							"type":        "string",
							"enum":        issuetype.All(),
							"description": "Issue type",
						},
						"parent": map[string]any{
							"type":        "string",
							"description": "ID of the parent issue (empty for top-level issues)",
						},
						"scope": map[string]any{
							"type":        "string",
							"description": "Comma-separated file paths this issue is scoped to — stored as a single string, not an array",
						},
						"context_files": map[string]any{
							"type":        []string{"array", "null"},
							"description": "Stable reference files to render before work; does not expand write scope",
							"items":       map[string]any{"type": "string"},
						},
						"acceptance": map[string]any{
							"type":        []string{"array", "null"},
							"description": "Array of acceptance criteria for this issue (passed to issue state as-is)",
							"items": map[string]any{"oneOf": []map[string]any{
								{"type": "string"},
								{"type": "object"},
							}},
						},
						"priority": map[string]any{
							"type":        "string",
							"description": "Issue priority (any string is accepted; the CLI does not validate priority values)",
						},
						"dod": map[string]any{
							"type":        "string",
							"description": "Definition of done — field is named 'dod', not 'definition_of_done'",
						},
						"blocked_by": map[string]any{
							"type":        []string{"array", "null"},
							"items":       map[string]any{"type": "string"},
							"description": "List of issue IDs this issue is blocked by",
						},
						"notes": map[string]any{
							"type":        []string{"array", "null"},
							"items":       map[string]any{"type": "string"},
							"description": "Optional free-text notes",
						},
						"source": map[string]any{
							"type":        "string",
							"description": "Source entry ID (UUID) cited for this issue; required — apply is source-atomic",
						},
					},
				},
			},
		},
	}
}
