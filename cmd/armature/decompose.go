package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/scullxbones/armature/internal/adapters"
	"github.com/scullxbones/armature/internal/clock"
	"github.com/scullxbones/armature/internal/decompose"
	"github.com/scullxbones/armature/internal/issuetype"
	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/output"
	"github.com/scullxbones/armature/internal/sources"
	"github.com/spf13/cobra"
)

func newDecomposeApplyCmd() *cobra.Command {
	var planPath string
	var exampleFlag bool
	var schemaFlag bool
	var dryRunFlag bool
	var generateIDsFlag bool
	var rootFlag string

	cmd := &cobra.Command{
		Use:   "apply",
		Short: "Apply a decomposition plan to the issue graph",
		Annotations: output.MarkArtifactOutput(nil, output.ArtifactMode{
			Citation:       output.CitationPlanSchema,
			WhenAnyFlagSet: []string{"schema", "example"},
		}),
		Long: `Create multiple related issues from a structured decomposition plan (JSON file).

This command reads a JSON plan describing a hierarchy of issues (epics, stories, tasks)
and creates them in the issue graph with proper parent-child relationships, dependencies,
and metadata. Use --dry-run to preview what would be created, --example to see a sample
plan, or --schema to view the JSON schema.`,
		Example: `  # Apply a decomposition plan from a file
  $ arm dag apply --plan path/to/plan.json

  # Preview what would be created (dry-run)
  $ arm dag apply --plan plan.json --dry-run

  # Display an example plan and schema
  $ arm dag apply --example
  $ arm dag apply --schema`,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			if exampleFlag || schemaFlag {
				return nil
			}
			return cmd.Root().PersistentPreRunE(cmd, args)
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			if schemaFlag {
				schema := map[string]any{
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
				out, err := json.MarshalIndent(schema, "", "  ")
				if err != nil {
					return err
				}
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), string(out))
				return nil
			}

			if exampleFlag {
				example := decompose.Plan{
					Version: 1,
					Title:   "Example Decomposition Plan",
					Issues: []decompose.PlanIssue{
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
				out, err := json.MarshalIndent(example, "", "  ")
				if err != nil {
					return err
				}
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), string(out))
				return nil
			}

			if planPath == "" {
				return fmt.Errorf("required flag \"plan\" not set")
			}

			appCtx := currentCtx(cmd)
			issuesDir := appCtx.IssuesDir

			plan, err := loadDecompositionPlan(planPath)
			if err != nil {
				return err
			}

			store := newSnapshotStore(appCtx)
			snap, err := store.Load(context.Background())
			if err != nil {
				return fmt.Errorf("load snapshot: %w", err)
			}
			state := snap.State
			if state == nil {
				state = &materialize.State{Issues: make(map[string]*materialize.Issue)}
			}

			manifestData, err := adapters.ReadManifestFile(filepath.Join(issuesDir, "sources"))
			if err != nil {
				return fmt.Errorf("read manifest: %w", err)
			}
			applyOpts := decompose.ApplyOptions{
				GenerateIDs: generateIDsFlag,
				Root:        rootFlag,
				Sources:     sourceSetFromManifestBytes(manifestData),
			}

			if dryRunFlag {
				wouldCreate, err := decompose.DryRunApplyPlan(plan, state, applyOpts)
				if err != nil {
					return err
				}
				if structuredFormat(cmd) {
					return writeDagApplyEnvelope(cmd, applyIssueRows(wouldCreate, "would_create"), true)
				}
				for _, entry := range wouldCreate {
					_, _ = fmt.Fprintf(cmd.OutOrStdout(), "would create: %s (%s)\n", entry.ID, entry.Title)
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "dry-run: %d issues would be created\n", len(wouldCreate))
				return nil
			}

			workerID, logPath, err := resolveWorkerAndLogCmd(cmd)
			if err != nil {
				return err
			}

			created, err := decompose.ApplyPlan(armIO(), plan, filepath.Dir(logPath), workerID, state, applyOpts, clock.System)
			if err != nil {
				return err
			}

			if structuredFormat(cmd) {
				return writeDagApplyEnvelope(cmd, applyIssueRows(created, "created"), false)
			}

			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Applied %d issues from plan\n", len(created))
			return nil
		},
	}

	cmd.Flags().StringVar(&planPath, "plan", "", "path to plan JSON file")
	cmd.Flags().BoolVar(&exampleFlag, "example", false, "print a minimal valid example plan JSON and exit")
	cmd.Flags().BoolVar(&schemaFlag, "schema", false, "print a JSON Schema document describing the plan format and exit")
	cmd.Flags().BoolVar(&dryRunFlag, "dry-run", false, "validate and preview what would be created without writing ops")
	cmd.Flags().BoolVar(&generateIDsFlag, "generate-ids", false, "replace plan IDs with system-generated UUIDs")
	cmd.Flags().StringVar(&rootFlag, "root", "", "override inferred root: attach top-level plan issues to this existing issue ID")
	return cmd
}

type applyIssueRow struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Status string `json:"status"`
	Title  string `json:"title"`
	Action string `json:"action"`
}

func applyIssueRows(entries []decompose.DryRunEntry, action string) []applyIssueRow {
	rows := make([]applyIssueRow, 0, len(entries))
	for _, entry := range entries {
		rows = append(rows, applyIssueRow{
			ID:     entry.ID,
			Type:   entry.Type,
			Status: entry.Status,
			Title:  entry.Title,
			Action: action,
		})
	}
	return rows
}

func writeDagApplyEnvelope(cmd *cobra.Command, rows []applyIssueRow, dryRun bool) error {
	if rows == nil {
		rows = []applyIssueRow{}
	}
	help := []string{"arm list shows created issues", "arm dag transition --issue <id> promotes draft nodes"}
	if dryRun {
		help = []string{"dry-run: no ops were written", "arm dag apply --plan <file> writes the creates"}
		if len(rows) == 0 {
			help = []string{"dry-run: no issues would be created", help[1]}
		}
	} else if len(rows) == 0 {
		help = []string{"no issues were created", help[0]}
	}
	return writeCommandEnvelope(cmd.OutOrStdout(), "issues", rows, help, nil)
}

func newDecomposeRevertCmd() *cobra.Command {
	var planPath string
	var dryRunFlag bool

	cmd := &cobra.Command{
		Use:   "revert",
		Short: "Revert a decomposition plan from the issue graph",
		Long: `Undo the creation of issues from a decomposition plan.

This command cancels issues that were created by a plan application.
It validates that no new children exist under the planned issues before removal:
if any issue not in the plan currently has a planned issue as its parent, revert
is refused and nothing is written. The same foreign-child check runs again after
integrating remote ops on a publish retry. Cancellation ops are locked, committed
as one batch in the ops worktree, and published like other high-stakes writes.
A rerun that finds nothing left to cancel still publishes the retained local tip.`,
		Example: `  # Revert a plan application
  $ arm dag revert --plan plan.json

  # Preview what would be reverted (dry-run)
  $ arm dag revert --plan plan.json --dry-run`,
		RunE: func(cmd *cobra.Command, args []string) error {
			appCtx := currentCtx(cmd)

			plan, err := loadDecompositionPlan(planPath)
			if err != nil {
				return err
			}

			store := newSnapshotStore(appCtx)
			snap, err := store.Load(context.Background())
			if err != nil {
				return fmt.Errorf("load snapshot: %w", err)
			}
			state := snap.State
			if state == nil {
				state = &materialize.State{Issues: make(map[string]*materialize.Issue)}
			}

			if dryRunFlag {
				wouldCancel, err := decompose.DryRunRevertPlan(plan, state)
				if err != nil {
					return err
				}
				for _, entry := range wouldCancel {
					_, _ = fmt.Fprintf(cmd.OutOrStdout(), "would cancel: %s (%s)\n", entry.ID, entry.Title)
				}
				_, _ = fmt.Fprintf(cmd.OutOrStdout(), "dry-run: %d issue(s) would be cancelled\n", len(wouldCancel))
				return nil
			}

			workerID, logPath, err := resolveWorkerAndLogCmd(cmd)
			if err != nil {
				return err
			}

			proposed, err := decompose.CancelOps(plan, workerID, state, clock.System)
			if err != nil {
				return err
			}
			if err := appendHighStakesOpsExemptIntroduction(mustState(cmd), logPath, proposed, recheckForeignChildrenAfterIntegrate(appCtx, plan)); err != nil {
				return err
			}

			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Reverted %d issues from plan\n", len(proposed))
			return nil
		},
	}

	cmd.Flags().StringVar(&planPath, "plan", "", "path to plan JSON file")
	cmd.Flags().BoolVar(&dryRunFlag, "dry-run", false, "print which nodes would be removed without writing ops")
	_ = cmd.MarkFlagRequired("plan")
	return cmd
}

func newDecomposeContextCmd() *cobra.Command {
	var planPath string
	var sourcesFlag string
	var templateFlag string
	var outputFlag string
	var formatFlag string
	var existingDAGFlag bool

	cmd := &cobra.Command{
		Use:   "context",
		Short: "Build decomposition context with template interpolation",
		Long: `Build decomposition context from existing DAG and sources.

This command renders context for LLM-based plan generation, including existing
issues, source content, and template interpolation.`,
		Example: `  # Build context from a template
  $ arm dag context --template "Plan for: {{ .Sources }}"

  # Include existing DAG in context
  $ arm dag context --existing-dag --sources <source-id>

  # Output to file
  $ arm dag context --output context.txt`,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error { return nil },
		RunE: func(cmd *cobra.Command, args []string) error {
			var plan *decompose.Plan
			if planPath != "" {
				var err error
				plan, err = loadDecompositionPlan(planPath)
				if err != nil {
					return err
				}
			}

			var sourceIDs []string
			if sourcesFlag != "" {
				for s := range strings.SplitSeq(sourcesFlag, ",") {
					s = strings.TrimSpace(s)
					if s != "" {
						sourceIDs = append(sourceIDs, s)
					}
				}
			}

			issuesDir := ""
			state, err := stateFromCmd(cmd)
			if err == nil && state != nil && state.ctx != nil {
				issuesDir = state.ctx.IssuesDir
			}
			ctx, err := decompose.BuildContext(decompose.ContextParams{
				Plan:        plan,
				Sources:     loadDecomposeSourceContent(issuesDir, sourceIDs),
				Template:    templateFlag,
				ExistingDAG: existingDAGFlag,
			})
			if err != nil {
				return err
			}

			var out []byte
			if formatFlag == "json" {
				out, err = json.MarshalIndent(ctx, "", "  ")
				if err != nil {
					return err
				}
			} else {
				out = []byte(ctx.PromptTemplate)
			}

			if outputFlag != "" {
				return os.WriteFile(outputFlag, out, 0o600)
			}
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), string(out))
			return nil
		},
	}

	cmd.Flags().StringVar(&planPath, "plan", "", "path to plan JSON file")
	cmd.Flags().StringVar(&sourcesFlag, "sources", "", "comma-separated source IDs to include")
	cmd.Flags().StringVar(&templateFlag, "template", "", "prompt template with {{SOURCES}}/{{EXISTING_DAG}}/{{PLAN_SCHEMA}}/{{CONSTRAINTS}} placeholders")
	cmd.Flags().StringVar(&outputFlag, "output", "", "write output to file instead of stdout")
	cmd.Flags().StringVar(&formatFlag, "format", "text", "output format: text or json")
	cmd.Flags().BoolVar(&existingDAGFlag, "existing-dag", false, "include existing DAG issues in context")
	return cmd
}

func loadDecompositionPlan(path string) (*decompose.Plan, error) {
	data, err := adapters.ReadPlanFile(path)
	if err != nil {
		return nil, err
	}
	return decompose.ParsePlan(path, data)
}

func loadDecomposeSourceContent(issuesDir string, sourceIDs []string) []decompose.SourceContent {
	if issuesDir == "" || len(sourceIDs) == 0 {
		return nil
	}
	lc := sources.NewLifecycle(armIO(), filepath.Join(issuesDir, "sources"))
	var out []decompose.SourceContent
	for _, id := range sourceIDs {
		data, err := lc.Content(id)
		if err != nil || data == nil {
			continue
		}
		out = append(out, decompose.SourceContent{ID: id, Content: string(data)})
	}
	return out
}
