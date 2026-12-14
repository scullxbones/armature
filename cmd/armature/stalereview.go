package main

import (
	"context"
	"fmt"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/sources"
	"github.com/scullxbones/armature/internal/tui/stalereview"
	"github.com/spf13/cobra"
)

func newStaleReviewCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "stale-review",
		Short: "Review sources whose cached content has changed since last sync",
		RunE: func(cmd *cobra.Command, args []string) error {
			execState := mustState(cmd)
			appCtx := execState.ctx

			nonInteractive, _ := cmd.Flags().GetBool("non-interactive")
			format, _ := cmd.Flags().GetString("format")

			workerID, logPath, err := resolveWorkerAndLogCmd(cmd)
			if err != nil {
				return fmt.Errorf("worker not initialized: %w", err)
			}

			lc := sources.NewLifecycle(armIO(), sourcesDir(appCtx))
			store := newSnapshotStore(appCtx)
			snap, err := store.Load(context.Background())
			if err != nil {
				return fmt.Errorf("load snapshot: %w", err)
			}

			verifyResults, err := lc.VerifyAll()
			if err != nil && verifyResults == nil {
				return fmt.Errorf("verify sources: %w", err)
			}

			plan, err := sources.PlanStaleReview(verifyResults, staleCites(snap.State))
			if err != nil {
				return err
			}
			if len(plan.Items) == 0 {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), plan.Message)
				return nil
			}
			if isStructuredFormat(format) || nonInteractive {
				printStaleReview(cmd, plan)
				return nil
			}
			return applyStaleReview(cmd, execState, logPath, workerID, plan)
		},
	}
}

func staleCites(state *materialize.State) []sources.Cite {
	if state == nil {
		return nil
	}
	cites := make([]sources.Cite, 0, len(state.Issues))
	for _, issue := range state.Issues {
		if len(issue.SourceLinks) == 0 {
			continue
		}
		linked := make([]string, len(issue.SourceLinks))
		for i, link := range issue.SourceLinks {
			linked[i] = link.SourceEntryID
		}
		cites = append(cites, sources.Cite{ID: issue.ID, Title: issue.Title, Sources: linked})
	}
	return cites
}

func printStaleReview(cmd *cobra.Command, plan sources.Review) {
	type staleSource struct {
		SourceID      string   `json:"source_id"`
		ChangeSummary string   `json:"change_summary"`
		CitedIssues   []string `json:"cited_issues"`
	}
	var staleSources []staleSource
	for _, item := range plan.Items {
		var ids []string
		for _, issue := range item.Issues {
			ids = append(ids, issue.ID)
		}
		staleSources = append(staleSources, staleSource{
			SourceID:      item.SourceID,
			ChangeSummary: item.Summary,
			CitedIssues:   ids,
		})
	}
	data := marshalIndentOrNil(map[string]any{
		"stale_sources": staleSources,
		"count":         len(staleSources),
	})
	_, _ = fmt.Fprintln(cmd.OutOrStdout(), string(data))
}

func applyStaleReview(cmd *cobra.Command, execState *executionState, logPath, workerID string, plan sources.Review) error {
	final, err := runStaleReviewTUI(staleTUIItems(plan.Items), workerID)
	if err != nil {
		return err
	}
	raw := final.Decisions()
	codes := make([]int, len(raw))
	for i := range raw {
		codes[i] = int(raw[i])
	}
	// Sample after the TUI returns so a long interactive session is not backdated.
	for _, note := range sources.PlanReviewNotes(plan.Items, codes, workerID, nowEpoch()) {
		op := ops.Op{
			Type:      ops.OpNote,
			TargetID:  note.IssueID,
			Timestamp: note.Timestamp,
			WorkerID:  note.WorkerID,
			Payload:   ops.Payload{Msg: note.Message},
		}
		if err := appendLowStakesOp(execState, logPath, op); err != nil {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "warning: emit note for %s: %v\n", note.IssueID, err)
		}
	}
	_, _ = fmt.Fprintln(cmd.OutOrStdout(), sources.ReviewCompleteLine(final.ConfirmedCount(), final.Total()))
	return nil
}

func staleTUIItems(items []sources.ReviewItem) []stalereview.ReviewItem {
	out := make([]stalereview.ReviewItem, len(items))
	for i, item := range items {
		var cited []*materialize.Issue
		for _, issue := range item.Issues {
			cited = append(cited, &materialize.Issue{ID: issue.ID, Title: issue.Title})
		}
		out[i] = stalereview.ReviewItem{
			SourceID:      item.SourceID,
			ChangeSummary: item.Summary,
			CitedIssues:   cited,
		}
	}
	return out
}

func runStaleReviewTUI(items []stalereview.ReviewItem, workerID string) (stalereview.Model, error) {
	m := stalereview.New(items, workerID)
	p := tea.NewProgram(m)
	finalModel, err := p.Run()
	if err != nil {
		return stalereview.Model{}, fmt.Errorf("stale-review TUI: %w", err)
	}
	final, ok := finalModel.(stalereview.Model)
	if !ok {
		return stalereview.Model{}, fmt.Errorf("unexpected model type from TUI")
	}
	return final, nil
}
