package main

import (
	"context"
	"fmt"

	"github.com/scullxbones/armature/internal/ops"
	"github.com/spf13/cobra"
)

func newReopenCmd() *cobra.Command {
	var issueID string

	cmd := &cobra.Command{
		Use:   "reopen [issue-id]",
		Short: "Reopen a done, blocked, claimed, cancelled, or merged issue",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var err error
			issueID, err = resolveIssueID(issueID, args)
			if err != nil {
				return err
			}
			if err = guardReopen(cmd, issueID); err != nil {
				return err
			}

			state := mustState(cmd)
			ctx := state.ctx
			workerID, logPath, err := resolveWorkerAndLogCmd(cmd)
			if err != nil {
				return err
			}
			op := ops.Op{
				Type: ops.OpTransition, TargetID: issueID, Timestamp: nowEpoch(),
				WorkerID: workerID, Payload: ops.Payload{To: ops.StatusOpen},
			}
			return appendOp(ctx, logPath, op)
		},
	}

	cmd.Flags().StringVar(&issueID, "issue", "", "issue ID to reopen")
	return cmd
}

func guardReopen(cmd *cobra.Command, issueID string) error {
	store := newSnapshotStore(mustState(cmd).ctx)
	if _, err := store.Load(context.Background()); err != nil {
		return fmt.Errorf("load store: %w", err)
	}
	issue := store.Issue(issueID)
	if issue == nil || ops.ReopenMove(issue.Status) {
		return nil
	}
	return fmt.Errorf("cannot reopen %s from %q", issueID, issue.Status)
}
