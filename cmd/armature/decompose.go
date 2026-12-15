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
	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/output"
	"github.com/scullxbones/armature/internal/sources"
	"github.com/scullxbones/armature/internal/validate"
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
			return runDecomposeApply(cmd, planPath, exampleFlag, schemaFlag, dryRunFlag, generateIDsFlag, rootFlag)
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

// applyIssueRow is the issues-envelope row. Tests decode command stdout into it.
type applyIssueRow struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Status string `json:"status"`
	Title  string `json:"title"`
	Action string `json:"action"`
}

func runDecomposeApply(cmd *cobra.Command, planPath string, example, schema, dryRun, generateIDs bool, root string) error {
	var plan *decompose.Plan
	var state *materialize.State
	var sources validate.SourceSet
	if planPath != "" && !schema && !example {
		var err error
		plan, state, sources, err = loadDecomposeApply(cmd, planPath)
		if err != nil {
			return err
		}
	}
	text, err := decompose.Apply(
		schema, example, planPath, plan, state, sources,
		generateIDs, root, dryRun, structuredFormat(cmd),
		func(plan *decompose.Plan, state *materialize.State, opts decompose.ApplyOptions) ([]decompose.DryRunEntry, error) {
			return commitDecomposeApply(cmd, plan, state, opts)
		},
	)
	if err != nil {
		return err
	}
	_, err = fmt.Fprint(cmd.OutOrStdout(), text)
	return decomposeApplyWriteErr(schema, example, structuredFormat(cmd), err)
}

// decomposeApplyWriteErr returns a stdout write failure for a structured
// apply or dry-run. Schema, example, and human output discarded that error
// before this command called Apply.
func decomposeApplyWriteErr(schema, example, structured bool, writeErr error) error {
	if writeErr != nil && structured && !schema && !example {
		return writeErr
	}
	return nil
}

func loadDecomposeApply(cmd *cobra.Command, planPath string) (*decompose.Plan, *materialize.State, validate.SourceSet, error) {
	plan, err := loadDecompositionPlan(planPath)
	if err != nil {
		return nil, nil, validate.SourceSet{}, err
	}
	appCtx := currentCtx(cmd)
	snap, err := newSnapshotStore(appCtx).Load(context.Background())
	if err != nil {
		return nil, nil, validate.SourceSet{}, fmt.Errorf("load snapshot: %w", err)
	}
	manifestData, err := adapters.ReadManifestFile(filepath.Join(appCtx.IssuesDir, "sources"))
	if err != nil {
		return nil, nil, validate.SourceSet{}, fmt.Errorf("read manifest: %w", err)
	}
	return plan, snap.State, sourceSetFromManifestBytes(manifestData), nil
}

func commitDecomposeApply(cmd *cobra.Command, plan *decompose.Plan, state *materialize.State, opts decompose.ApplyOptions) ([]decompose.DryRunEntry, error) {
	workerID, logPath, err := resolveWorkerAndLogCmd(cmd)
	if err != nil {
		return nil, err
	}
	return decompose.ApplyPlan(armIO(), plan, filepath.Dir(logPath), workerID, state, opts, clock.System)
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
