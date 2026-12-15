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

			store := newSnapshotStore(appCtx)
			snap, err := store.Load(context.Background())
			if err != nil {
				return fmt.Errorf("load snapshot: %w", err)
			}

			issueIDs, issueTitles, links := staleCiteLists(snap.State)
			message, report, sourceIDs, summaries, citedIDs, citedTitles, err := sources.StaleReview(
				armIO(), sourcesDir(appCtx), issueIDs, issueTitles, links)
			if err != nil {
				return err
			}
			if message != "" {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), message)
				return nil
			}
			if isStructuredFormat(format) || nonInteractive {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), string(report))
				return nil
			}
			return applyStaleReview(cmd, execState, logPath, workerID, sourceIDs, summaries, citedIDs, citedTitles)
		},
	}
}

func staleCiteLists(state *materialize.State) (ids, titles []string, links [][]string) {
	if state == nil {
		return nil, nil, nil
	}
	for _, issue := range state.Issues {
		if len(issue.SourceLinks) == 0 {
			continue
		}
		linked := make([]string, len(issue.SourceLinks))
		for i, link := range issue.SourceLinks {
			linked[i] = link.SourceEntryID
		}
		ids = append(ids, issue.ID)
		titles = append(titles, issue.Title)
		links = append(links, linked)
	}
	return ids, titles, links
}

func applyStaleReview(
	cmd *cobra.Command,
	execState *executionState,
	logPath, workerID string,
	sourceIDs, summaries []string,
	citedIDs, citedTitles [][]string,
) error {
	final, err := runStaleReviewTUI(staleTUIItems(sourceIDs, summaries, citedIDs, citedTitles), workerID)
	if err != nil {
		return err
	}
	raw := final.Decisions()
	codes := make([]int, len(raw))
	for i := range raw {
		codes[i] = int(raw[i])
	}
	// Sample after the TUI returns so a long interactive session is not backdated.
	now := nowEpoch()
	issueIDs, messages := sources.StaleNotes(sourceIDs, summaries, citedIDs, codes, workerID, now)
	for i := range issueIDs {
		op := ops.Op{
			Type:      ops.OpNote,
			TargetID:  issueIDs[i],
			Timestamp: now,
			WorkerID:  workerID,
			Payload:   ops.Payload{Msg: messages[i]},
		}
		if err := appendLowStakesOp(execState, logPath, op); err != nil {
			_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "warning: emit note for %s: %v\n", issueIDs[i], err)
		}
	}
	_, _ = fmt.Fprintln(cmd.OutOrStdout(), sources.ReviewCompleteLine(final.ConfirmedCount(), final.Total()))
	return nil
}

func staleTUIItems(sourceIDs, summaries []string, citedIDs, citedTitles [][]string) []stalereview.ReviewItem {
	out := make([]stalereview.ReviewItem, len(sourceIDs))
	for i := range sourceIDs {
		var cited []*materialize.Issue
		for j := range citedIDs[i] {
			cited = append(cited, &materialize.Issue{ID: citedIDs[i][j], Title: citedTitles[i][j]})
		}
		out[i] = stalereview.ReviewItem{
			SourceID:      sourceIDs[i],
			ChangeSummary: summaries[i],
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
