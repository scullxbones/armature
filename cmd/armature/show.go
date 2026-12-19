package main

import (
	"fmt"

	"github.com/scullxbones/armature/internal/config"
	"github.com/scullxbones/armature/internal/output"
	"github.com/scullxbones/armature/internal/snapshot"
	"github.com/scullxbones/armature/internal/stats"
	"github.com/spf13/cobra"
)

func newShowCmd() *cobra.Command {
	var issueID string
	var fieldFlag string
	var full bool

	cmd := &cobra.Command{
		Use:   "show [issue-id ...]",
		Short: "Show a human-readable summary of one or more issues",
		Args:  cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runShow(cmd, args, issueID, fieldFlag, full)
		},
	}

	cmd.Flags().StringVar(&issueID, "issue", "", "issue ID to show")
	cmd.Flags().StringVar(&fieldFlag, "field", "", "comma-separated list of fields to extract (e.g., status or status,outcome,title)")
	cmd.Flags().BoolVar(&full, "full", false, "return complete large text fields in structured output (default truncates with total size)")

	return cmd
}

func runShow(cmd *cobra.Command, args []string, issueID, field string, full bool) error {
	format, _ := cmd.Root().PersistentFlags().GetString("format")
	var ctx *config.Context
	var snap *snapshot.Snapshot
	err := output.Show(
		cmd.OutOrStdout(),
		cmd.ErrOrStderr(),
		issueID,
		args,
		field,
		full,
		isStructuredFormat(format),
		func() (map[string]output.IssueFacts, error) {
			var facts map[string]output.IssueFacts
			var err error
			ctx, snap, facts, err = loadShowFacts(cmd)
			return facts, err
		},
		func(ids []string) ([]string, error) {
			return showSpendLines(ctx, snap, ids)
		},
	)
	if err != nil {
		return err
	}
	if field == "" && !isStructuredFormat(format) && snap != nil {
		warnUnmergedDoneIssues(cmd, ctx, snap.Issues)
	}
	return nil
}

func loadShowFacts(cmd *cobra.Command) (*config.Context, *snapshot.Snapshot, map[string]output.IssueFacts, error) {
	ctx := currentCtx(cmd)
	store := newSnapshotStore(ctx)
	snap, err := store.Load(cmd.Context())
	if err != nil {
		return nil, nil, nil, fmt.Errorf("load snapshot: %w", err)
	}
	emitSnapWarnings(cmd.ErrOrStderr(), snap.Warnings)
	return ctx, snap, showIssueFacts(snap), nil
}

func showIssueFacts(snap *snapshot.Snapshot) map[string]output.IssueFacts {
	facts := make(map[string]output.IssueFacts, len(snap.Issues))
	for id, issue := range snap.Issues {
		if issue == nil {
			continue
		}
		facts[id] = outputIssueFacts(issue)
	}
	return facts
}

func showSpendLines(ctx *config.Context, snap *snapshot.Snapshot, ids []string) ([]string, error) {
	report, info, err := loadSpendReport(ctx, snap)
	if err != nil {
		return nil, err
	}
	lines := make([]string, len(ids))
	for i, id := range ids {
		lines[i] = stats.FormatSpend(stats.Rollup(*report, id, info))
	}
	return lines, nil
}

func loadSpendReport(ctx *config.Context, snap *snapshot.Snapshot) (*stats.Report, map[string]stats.IssueInfo, error) {
	rates, err := stats.ResolveRates("", ctx.IssuesDir)
	if err != nil {
		return nil, nil, err
	}
	issues := snapshotIssueInfo(snap)
	report := stats.Estimate(snap.MaterializedOps, issues, rates)
	return &report, issues, nil
}
