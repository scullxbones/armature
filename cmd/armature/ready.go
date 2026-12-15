package main

import (
	"fmt"
	"io"
	"sort"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	claimPkg "github.com/scullxbones/armature/internal/claim"
	armerrors "github.com/scullxbones/armature/internal/errors"
	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/output"
	"github.com/scullxbones/armature/internal/ready"
	readytui "github.com/scullxbones/armature/internal/tui/ready"
	"github.com/spf13/cobra"
)

const (
	readyExplainHelp      = "these issues are open but not ready to claim"
	readyExplainEmptyHelp = "no open issues are excluded from the ready queue"
)

type readyIssueRow = output.ReadyIssue

type readyExplainRow struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Status string `json:"status"`
	Title  string `json:"title"`
	Reason string `json:"reason"`
}

func readyExplainRows(index materialize.Index, notReady map[string]string) []readyExplainRow {
	ids := make([]string, 0, len(notReady))
	for id := range notReady {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	rows := make([]readyExplainRow, 0, len(ids))
	for _, id := range ids {
		entry := index[id]
		rows = append(rows, readyExplainRow{
			ID:     id,
			Type:   entry.Type,
			Status: entry.Status,
			Title:  entry.Title,
			Reason: notReady[id],
		})
	}
	return rows
}

func explainHelp(n int) []string {
	help := make([]string, 0, 2)
	if n == 0 {
		help = append(help, readyExplainEmptyHelp)
	} else {
		help = append(help, readyExplainHelp)
	}
	help = append(help, output.ListShowHelp)
	return help
}

func writeReadyExplainEnvelope(w io.Writer, index materialize.Index, notReady map[string]string) error {
	rows := readyExplainRows(index, notReady)
	return writeCommandEnvelope(w, "issues", rows, explainHelp(len(rows)), nil)
}

func writeReadyHome(cmd *cobra.Command, emptyReason string) error {
	if emptyReason != "" {
		help := []string{
			"not an Armature repository: " + emptyReason,
			"run arm bootstrap in a git repository",
		}
		return writeCommandEnvelope(cmd.OutOrStdout(), "issues", []readyIssueRow{}, help, nil)
	}
	ctx := currentCtx(cmd)
	store := newSnapshotStore(ctx)
	snap, err := store.Load(cmd.Context())
	if err != nil {
		return mapReadyError(fmt.Errorf("load snapshot: %w", err))
	}
	emitSnapWarnings(cmd.ErrOrStderr(), snap.Warnings)
	now := nowEpoch()
	format, _ := cmd.Root().PersistentFlags().GetString("format")
	structured := isStructuredFormat(format) || uiFrom(cmd).IsNonInteractive()
	screen, entries, expired, waves, notReady := ready.PlanQueue(
		readyQueueFacts(snap.Index, snap.Issues, now),
		readyClaimFacts(snap.Issues, time.Now().Unix()),
		"", "", "",
		false, false, structured, false,
	)
	return applyReadyPlan(cmd, snap.Index, screen, entries, expired, waves, notReady, "", "")
}

func newReadyCmd() *cobra.Command {
	var workerID string
	var filterParent string
	var assignedTo string
	var explain bool
	var waves bool

	cmd := &cobra.Command{
		Use:   "ready",
		Short: "Show tasks ready to be claimed",
		Long: `Display all issues that are ready to be claimed by a worker.

An issue is ready when it has no unmet blocking dependencies and its status is "open".
This command shows a prioritized list of tasks available for work, optionally filtered
to a specific worker or a subtree of issues. Use --format json for automation.`,
		Example: `  # Show all ready tasks in interactive mode
  $ arm ready

  # Show ready tasks filtered for a specific worker
  $ arm ready --worker alice-worker

  # Show ready tasks scoped to a specific story subtree
  $ arm ready --parent STORY-ID

  # Show ready tasks in JSON format (suitable for agents)
  $ arm ready --format json

  # Diagnose why open tasks are not in the ready queue
  $ arm ready --explain`,
		RunE: func(cmd *cobra.Command, args []string) (err error) {
			defer func() { err = mapReadyError(err) }()
			index, issues, err := loadReadySnapshot(cmd)
			if err != nil {
				return err
			}
			screen, entries, expired, waveRows, notReady := ready.PlanQueue(
				readyQueueFacts(index, issues, nowEpoch()),
				readyClaimFacts(issues, time.Now().Unix()),
				workerID, filterParent, assignedTo,
				explain, waves, readyStructured(cmd), uiFrom(cmd).IsInteractive(),
			)
			return applyReadyPlan(cmd, index, screen, entries, expired, waveRows, notReady, filterParent, assignedTo)
		},
	}

	cmd.Flags().StringVar(&workerID, "worker", "", "worker ID for assignment-aware sorting")
	cmd.Flags().StringVar(&filterParent, "parent", "", "filter to descendants of this issue ID")
	cmd.Flags().StringVar(&assignedTo, "assigned-to", "", "filter to tasks assigned to this worker ID")
	cmd.Flags().BoolVar(&explain, "explain", false, "diagnose why open tasks are not in the ready queue")
	cmd.Flags().BoolVar(&waves, "waves", false, "partition ready entries into scope-disjoint waves (JSON/agent output only)")
	return cmd
}

func loadReadySnapshot(cmd *cobra.Command) (materialize.Index, map[string]*materialize.Issue, error) {
	snap, err := newSnapshotStore(currentCtx(cmd)).Load(cmd.Context())
	if err != nil {
		return nil, nil, fmt.Errorf("load snapshot: %w", err)
	}
	emitSnapWarnings(cmd.ErrOrStderr(), snap.Warnings)
	return snap.Index, snap.Issues, nil
}

func readyStructured(cmd *cobra.Command) bool {
	format, _ := cmd.Root().PersistentFlags().GetString("format")
	return isStructuredFormat(format) || uiFrom(cmd).IsNonInteractive()
}

func applyReadyPlan(
	cmd *cobra.Command,
	index materialize.Index,
	screen ready.QueueScreen,
	entries []ready.ReadyEntry,
	expired []ready.ExpiredClaimEntry,
	waves [][]ready.ReadyEntry,
	notReady map[string]string,
	parent, assignedTo string,
) error {
	switch screen {
	case ready.QueueExplainStructured:
		return writeReadyExplainEnvelope(cmd.OutOrStdout(), index, notReady)
	case ready.QueueExplainText:
		return writeReadyExplainText(cmd.OutOrStdout(), notReady)
	case ready.QueueStructured:
		return output.WriteReadyEnvelope(
			cmd.OutOrStdout(),
			readyOutputIssues(entries),
			readyOutputWaves(waves),
			waves != nil,
			readyOutputExpired(expired),
			parent,
			assignedTo,
		)
	case ready.QueueInteractive:
		return claimReadySelection(cmd, entries)
	default:
		return writeReadyPlain(cmd.OutOrStdout(), entries, expired)
	}
}

func writeReadyExplainText(w io.Writer, notReady map[string]string) error {
	ids := make([]string, 0, len(notReady))
	for id := range notReady {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		_, _ = fmt.Fprintf(w, "%s: %s\n", id, notReady[id])
	}
	return nil
}

func writeReadyPlain(w io.Writer, entries []ready.ReadyEntry, expired []ready.ExpiredClaimEntry) error {
	if len(entries) == 0 {
		_, _ = fmt.Fprintln(w, "No tasks ready.")
	} else if err := output.RenderReady(w, readyOutputIssues(entries)); err != nil {
		return err
	}
	return output.RenderExpiredClaims(w, readyOutputExpired(expired))
}

func readyOutputWaves(waves [][]ready.ReadyEntry) [][]output.ReadyIssue {
	if waves == nil {
		return nil
	}
	out := make([][]output.ReadyIssue, 0, len(waves))
	for _, wave := range waves {
		out = append(out, readyOutputIssues(wave))
	}
	return out
}

func claimReadySelection(cmd *cobra.Command, entries []ready.ReadyEntry) error {
	selected, err := runReadyTUI(entries)
	if err != nil {
		return err
	}
	if selected == "" {
		return nil
	}
	state := mustState(cmd)
	workerID, logPath, err := resolveWorkerAndLogCmd(cmd)
	if err != nil {
		return err
	}
	ttl := 60
	if state.ctx.Config.DefaultTTL > 0 {
		ttl = int(state.ctx.Config.DefaultTTL)
	}
	token, err := newClaimToken()
	if err != nil {
		return err
	}
	op, err := claimPkg.NewClaimOp(selected, workerID, nowEpoch(), ttl, "", token)
	if err != nil {
		return err
	}
	if err := appendHighStakesOp(state, logPath, op, skipAfterIntegrate()); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(cmd.OutOrStdout(), "Claimed: %s\n", selected)
	return nil
}

func readyQueueFacts(index materialize.Index, issues map[string]*materialize.Issue, now int64) map[string]ready.Facts {
	out := make(map[string]ready.Facts, len(index))
	for id, e := range index {
		var priority, confidence, claimedBy string
		var scope []string
		var est string
		var claimedAt, lastHeartbeat, lastActivity int64
		var claimTTL int
		var claimStale bool
		if issue := issues[id]; issue != nil {
			priority = issue.Priority
			scope = issue.Scope
			est = issue.EstComplexity
			confidence = issue.Provenance.Confidence
			claimedBy = issue.ClaimedBy
			claimedAt = issue.ClaimedAt
			lastHeartbeat = issue.LastHeartbeat
			claimTTL = issue.ClaimTTL
			lastActivity = issue.LastClaimingWorkerActivity
			claimStale = issue.ClaimStale(now)
		}
		out[id] = ready.NewFacts(
			e.Type, e.Status, e.Parent, e.Title, priority, e.AssignedWorker, est, confidence, claimedBy,
			claimedAt, lastHeartbeat, lastActivity, claimTTL, claimStale,
			scope, e.Children, e.BlockedBy, e.Blocks,
		)
	}
	return out
}

func readyClaimFacts(issues map[string]*materialize.Issue, now int64) map[string]ready.Facts {
	out := make(map[string]ready.Facts, len(issues))
	for id, issue := range issues {
		if issue == nil {
			continue
		}
		out[id] = ready.NewFacts(
			"", issue.Status, "", issue.Title, "", issue.AssignedWorker, "", "", issue.ClaimedBy,
			issue.ClaimedAt, issue.LastHeartbeat, issue.LastClaimingWorkerActivity,
			issue.ClaimTTL, issue.ClaimStale(now),
			nil, nil, nil, nil,
		)
	}
	return out
}

func readyOutputIssues(entries []ready.ReadyEntry) []output.ReadyIssue {
	rows := make([]output.ReadyIssue, 0, len(entries))
	for _, e := range entries {
		rows = append(rows, output.ReadyIssue{
			ID:                   e.Issue,
			Type:                 e.Type,
			Status:               "open",
			Title:                e.Title,
			Parent:               e.Parent,
			Priority:             e.Priority,
			Scope:                e.Scope,
			EstComplexity:        e.EstComplexity,
			RequiresConfirmation: e.RequiresConfirmation,
			AssignedWorker:       e.AssignedWorker,
		})
	}
	return rows
}

func readyOutputExpired(claims []ready.ExpiredClaimEntry) []output.ExpiredClaim {
	rows := make([]output.ExpiredClaim, 0, len(claims))
	for _, c := range claims {
		rows = append(rows, output.ExpiredClaim{
			ID:                         c.Issue,
			Title:                      c.Title,
			Status:                     c.Status,
			ClaimedBy:                  c.ClaimedBy,
			ClaimedAt:                  c.ClaimedAt,
			LastHeartbeat:              c.LastHeartbeat,
			ClaimTTL:                   c.ClaimTTL,
			LastClaimingWorkerActivity: c.LastClaimingWorkerActivity,
		})
	}
	return rows
}

const codeReady1 = "READY-1"

func init() {
	armerrors.Register(codeReady1)
}

func runReadyTUI(entries []ready.ReadyEntry) (string, error) {
	m := readytui.New(entries)
	p := tea.NewProgram(m)
	finalModel, err := p.Run()
	if err != nil {
		return "", err
	}
	final, ok := finalModel.(readytui.Model)
	if !ok {
		return "", fmt.Errorf("unexpected model type from TUI")
	}
	return final.Selected(), nil
}

func mapReadyError(err error) error {
	if mapped, done := mappedCommandFailure(err); done {
		return mapped
	}
	if isLocalArmatureTipPublishError(err) {
		return wrapOpsPublishFailure(codeReady1, err)
	}
	return armerrors.Wrap(codeReady1, err.Error(), []string{"arm doctor"}, err)
}
