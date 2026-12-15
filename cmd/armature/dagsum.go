package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/traceability"
	"github.com/scullxbones/armature/internal/tui/dagsummary"
	"github.com/spf13/cobra"
)

func newDAGSummaryCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "summary",
		Short: "Interactive TUI for reviewing and signing off DAG items",
		Long: `Review and approve draft nodes in the issue DAG (Directed Acyclic Graph).

This command presents an interactive TUI for signing off on draft nodes that have been
inferred or awaiting confirmation. You can review traceability coverage, accept/reject
individual items, and generate a sign-off artifact. Use --approve-all in non-interactive
mode (agents) to auto-approve all pending draft items.`,
		Example: `  # Open interactive TUI to review and approve draft nodes
  $ arm dag summary

  # Review only draft nodes in a subtree
  $ arm dag summary --issue parent-task-id

  # Auto-approve all draft items in agent mode
  $ arm dag summary --approve-all --format json`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDAGSummary(cmd)
		},
	}

	cmd.Flags().String("issue", "", "root issue ID of the subtree to review (default: all draft nodes)")
	cmd.Flags().Bool("approve-all", false, "approve all pending draft items (non-interactive only)")
	return cmd
}

func runDAGSummary(cmd *cobra.Command) error {
	execState := mustState(cmd)
	nonInteractive, _ := cmd.Flags().GetBool("non-interactive")
	format, _ := cmd.Flags().GetString("format")
	root, _ := cmd.Flags().GetString("issue")
	approveAll, _ := cmd.Flags().GetBool("approve-all")

	workerID, logPath, err := resolveWorkerAndLogCmd(cmd)
	if err != nil {
		return fmt.Errorf("worker not initialized: %w", err)
	}

	store := newSnapshotStore(execState.ctx)
	snap, err := store.Load(context.Background())
	if err != nil {
		return fmt.Errorf("load snapshot: %w", err)
	}
	tracePath := store.StatePath("traceability.json")
	cov, _ := traceability.Read(armIO(), tracePath) //nolint:errcheck

	return materialize.Summarize(
		cmd.OutOrStdout(),
		snap.State,
		cov,
		root,
		approveAll,
		isStructuredFormat(format),
		nonInteractive,
		dagSummaryReview(root),
		dagSummarySignOff(cmd, execState, logPath, workerID),
	)
}

func dagSummaryReview(root string) func([]*materialize.Issue, []bool) ([]string, bool, error) {
	return func(drafts []*materialize.Issue, cited []bool) ([]string, bool, error) {
		return reviewDAGSummary(root, drafts, cited)
	}
}

func reviewDAGSummary(root string, drafts []*materialize.Issue, cited []bool) ([]string, bool, error) {
	items := make([]dagsummary.Item, len(drafts))
	for i, issue := range drafts {
		items[i] = dagsummary.Item{
			ID:      issue.ID,
			Title:   issue.Title,
			IsCited: cited[i],
		}
	}
	final, err := runDAGSummaryTUI(items, root)
	if err != nil {
		return nil, false, err
	}
	if !final.Done() {
		return nil, false, nil
	}
	return final.ApprovedIDs(), true, nil
}

func dagSummarySignOff(cmd *cobra.Command, execState *executionState, logPath, workerID string) func([]string, func(time.Time) string) {
	return func(approved []string, artifact func(time.Time) string) {
		signOffDAGSummary(cmd, execState, logPath, workerID, approved, artifact)
	}
}

func signOffDAGSummary(
	cmd *cobra.Command,
	execState *executionState,
	logPath, workerID string,
	approved []string,
	artifact func(time.Time) string,
) {
	for _, id := range approved {
		o := ops.Op{
			Type:      ops.OpDAGTransition,
			TargetID:  id,
			Timestamp: nowEpoch(),
			WorkerID:  workerID,
			Payload: ops.Payload{
				IssueID: id,
				To:      "verified",
			},
		}
		if err := appendLowStakesOp(execState, logPath, o); err != nil {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "warning: emit dag-transition for %s: %v\n", id, err)
		}
	}
	if err := writeDAGSummaryFile(execState.ctx.StateDir, artifact(time.Now())); err != nil {
		_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "warning: write dag-summary.md: %v\n", err)
	}
}

func writeDAGSummaryFile(stateDir, body string) error {
	path := filepath.Join(stateDir, "dag-summary.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(body), 0o600)
}

func runDAGSummaryTUI(items []dagsummary.Item, rootID string) (dagsummary.Model, error) {
	m := dagsummary.New(items, rootID)
	p := tea.NewProgram(m)
	finalModel, err := p.Run()
	if err != nil {
		return dagsummary.Model{}, fmt.Errorf("dag-summary TUI: %w", err)
	}
	final, ok := finalModel.(dagsummary.Model)
	if !ok {
		return dagsummary.Model{}, fmt.Errorf("unexpected model type from TUI")
	}
	return final, nil
}
