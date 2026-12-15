package main

import (
	"github.com/scullxbones/armature/internal/amend"
	"github.com/spf13/cobra"
)

func newAmendCmd() *cobra.Command {
	var issueID, nodeType, dod, acceptanceJSON string
	var scope []string
	var contextFiles []string
	var clearContextFiles bool

	cmd := &cobra.Command{
		Use:   "amend [issue-id]",
		Short: "Amend fields on an existing issue (type, scope, acceptance, definition_of_done)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAmend(cmd, args, issueID, nodeType, dod, acceptanceJSON, scope, contextFiles, clearContextFiles)
		},
	}

	cmd.Flags().StringVar(&issueID, "issue", "", "issue ID to amend")
	cmd.Flags().StringVar(&nodeType, "type", "", "new type (epic, story, task)")
	cmd.Flags().StringSliceVar(&scope, "scope", nil, "file scope globs")
	cmd.Flags().StringSliceVar(&contextFiles, "context-file", nil, "stable reference file to render before work; replaces the full list")
	cmd.Flags().BoolVar(&clearContextFiles, "clear-context-files", false, "remove all context_files entries from the issue")
	cmd.Flags().StringVar(&dod, "dod", "", "definition of done")
	cmd.Flags().StringVar(&acceptanceJSON, "acceptance", "", "acceptance criteria as JSON array")
	return cmd
}

func runAmend(cmd *cobra.Command, args []string, issueID, nodeType, dod, acceptanceJSON string, scope, contextFiles []string, clearContextFiles bool) error {
	issueID, err := resolveIssueID(issueID, args)
	if err != nil {
		return err
	}
	var state *executionState
	var logPath string
	op, err := amend.Plan(
		issueID, nodeType, dod, acceptanceJSON,
		scope, cmd.Flags().Changed("scope"),
		contextFiles, cmd.Flags().Changed("context-file"), clearContextFiles,
		func() (int64, string, error) {
			state = mustState(cmd)
			workerID, path, workerErr := resolveWorkerAndLogCmd(cmd)
			if workerErr != nil {
				return 0, "", workerErr
			}
			logPath = path
			return nowEpoch(), workerID, nil
		},
	)
	if err != nil {
		return err
	}
	if err := appendLowStakesOp(state, logPath, op); err != nil {
		return err
	}
	writeCommandResult(cmd, map[string]string{"issue": issueID, "status": "amended"},
		"Amended %s\n", issueID)
	return nil
}
