package main

import (
	"fmt"
	"strings"

	"github.com/scullxbones/armature/internal/delivery"
	armerrors "github.com/scullxbones/armature/internal/errors"
	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/spf13/cobra"
)

func newDeliveryCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "delivery",
		Short: "Record a delivery snapshot for an issue",
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmd.Help()
		},
	}
	cmd.AddCommand(newDeliveryRecordCmd())
	return cmd
}

func newDeliveryRecordCmd() *cobra.Command {
	var issueID, base, tip string

	cmd := &cobra.Command{
		Use:   "record",
		Short: "Record branch/base/tip for an issue and mark it done",
		Long: `Write refs/armature/deliveries/<issue-id> at --tip and record the same
snapshot as arm transition --to done --base --tip. Both objects must exist,
base must ancestor tip, and the range must be non-empty.`,
		Args: func(cmd *cobra.Command, args []string) error {
			return mapDeliveryError(cobra.NoArgs(cmd, args))
		},
		RunE: func(cmd *cobra.Command, args []string) (err error) {
			defer func() { err = mapDeliveryError(err) }()
			return runDeliveryRecord(cmd, issueID, base, tip)
		},
	}

	cmd.Flags().StringVar(&issueID, "issue", "", "issue ID")
	cmd.Flags().StringVar(&base, "base", "", "delivery base SHA")
	cmd.Flags().StringVar(&tip, "tip", "", "delivery tip SHA")
	return cmd
}

func runDeliveryRecord(cmd *cobra.Command, issueID, base, tip string) error {
	if issueID == "" {
		return fmt.Errorf(`required flag(s) "issue" not set`)
	}
	if base == "" || tip == "" {
		return fmt.Errorf(`required flag(s) "base" and "tip" not set`)
	}

	state := mustState(cmd)
	appCtx := state.ctx
	workerID, logPath, err := resolveWorkerAndLogCmd(cmd)
	if err != nil {
		return err
	}
	live, all, err := replayIssueOps(appCtx.IssuesDir, issueID)
	if err != nil {
		return err
	}

	body, human, err := delivery.RecordDone(
		live,
		all,
		issueID,
		base,
		tip,
		workerID,
		appCtx.Config.IntegrationBranchOrDefault(),
		func() int64 { return nowEpoch() },
		func() error { return requirePublishedOwner(appCtx, issueID, workerID) },
		func(payload *ops.Payload) error {
			return writeDeliverySnapshot(appCtx.RepoPath, issueID, liveIssueType(live), payload)
		},
		func(op ops.Op, proceed func() (bool, error), after func() error) (bool, error) {
			return appendHighStakesOpIfAfter(state, logPath, op, proceed, runAfterIntegrate(after))
		},
		func() (*materialize.Issue, []ops.Op, error) {
			return replayIssueOps(appCtx.IssuesDir, issueID)
		},
	)
	if err != nil {
		return err
	}
	writeCommandResult(cmd, body, "%s", human)
	return nil
}

const codeDelivery1 = "DELIVERY-1"

func mapDeliveryError(err error) error {
	if mapped, done := mappedCommandFailure(err); done {
		return mapped
	}
	if delivery.IsRecordError(err) {
		return armerrors.Wrap(codeDelivery1, err.Error(), []string{"arm doctor", "arm show"}, err)
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "required flag"),
		strings.Contains(msg, "accepts"):
		return armerrors.Wrap(armerrors.CodeUSAGE, msg, []string{"arm delivery record --help"}, err)
	case strings.Contains(msg, "NOT-CLAIM-OWNER"):
		return wrapNotClaimOwner(codeDelivery1, err)
	case isLocalArmatureTipPublishError(err):
		return wrapOpsPublishFailure(codeDelivery1, err)
	default:
		return armerrors.Wrap(codeDelivery1, msg, []string{"arm doctor", "arm show"}, err)
	}
}
