package main

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"time"

	"github.com/scullxbones/armature/internal/config"
	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/output"
	"github.com/scullxbones/armature/internal/worktree"
	"github.com/spf13/cobra"
)

func newWorktreeCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "worktree",
		Short: "Manage managed worktrees and reconcile against claim state",
	}

	cmd.AddCommand(newWorktreeListCmd())
	cmd.AddCommand(newWorktreeGCCmd())

	return cmd
}

func newWorktreeListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List managed worktrees with status (bound/orphan/ghost)",
		RunE:  runWorktreeList,
	}
}

func runWorktreeList(cmd *cobra.Command, _ []string) error {
	result, _, err := loadWorktreeReconcile(cmd, "arm worktree list")
	if err != nil {
		return err
	}
	format, _ := cmd.Root().PersistentFlags().GetString("format")
	if isStructuredFormat(format) {
		return writeWorktreeListEnvelope(cmd, result)
	}
	printLines(cmd.OutOrStdout(), worktree.ListLines(result))
	return nil
}

func newWorktreeGCCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "gc",
		Short: "Remove worktrees for merged/cancelled issues",
		RunE:  runWorktreeGC,
	}
	cmd.Flags().Bool("dry-run", false, "preview what would be removed without actually removing")
	return cmd
}

func runWorktreeGC(cmd *cobra.Command, _ []string) error {
	dryRun, _ := cmd.Flags().GetBool("dry-run")
	result, issues, err := loadWorktreeReconcile(cmd, "arm worktree gc")
	if err != nil {
		return err
	}
	format, _ := cmd.Root().PersistentFlags().GetString("format")
	structured := isStructuredFormat(format)
	if dryRun {
		// finishWorktreeGC writes the report, then a nonzero dry-run exits on
		// the report protocol (ADR 0020 §6): handleRootError must not append a
		// Command Failure that would make --format=json stdout invalid JSON.
		return finishWorktreeGC(cmd, structured, true, result.GCRemovalSet, nil, nil, result.GCAmbiguous)
	}
	removed, skipped, failed := removeGCAttempts(cmd, issues, worktree.GCAttempts(result.GCRemovals, issuePresence(issues)))
	return finishWorktreeGC(cmd, structured, false, removed, skipped, failed, result.GCAmbiguous)
}

func finishWorktreeGC(cmd *cobra.Command, structured, dryRun bool, removed, skipped, failed, ambiguous []string) error {
	if structured {
		if err := writeWorktreeGCEnvelope(cmd, removed, skipped, failed, ambiguous, dryRun); err != nil {
			return err
		}
	} else {
		stdout, stderr := worktree.GCReportLines(dryRun, removed, skipped, failed, ambiguous)
		printLines(cmd.OutOrStdout(), stdout)
		printLines(cmd.ErrOrStderr(), stderr)
	}
	return skipCommandFailure(gcExitError(failed, ambiguous))
}

func removeGCAttempts(cmd *cobra.Command, issues map[string]*materialize.Issue, attempts []worktree.Meta) (removed, skipped, failed []string) {
	repoPath := currentCtx(cmd).RepoPath
	bindings := make([]string, len(attempts))
	removeFailed := make([]bool, len(attempts))
	removedFlags := make([]bool, len(attempts))
	for i, selected := range attempts {
		outcome, err := removeWorktreeAtPathTracked(repoPath, *issues[selected.Binding], selected.Path, cmd.ErrOrStderr())
		bindings[i] = selected.Binding
		removeFailed[i] = err != nil
		removedFlags[i] = outcome == worktreeRemoved
	}
	return worktree.PartitionGC(bindings, removeFailed, removedFlags)
}

func loadWorktreeReconcile(cmd *cobra.Command, retry string) (worktree.ReconcileResult, map[string]*materialize.Issue, error) {
	ctx := currentCtx(cmd)
	worktrees, err := worktree.ListManaged(armIO(), ctx.RepoPath)
	if err != nil {
		return worktree.ReconcileResult{}, nil, worktreeLifecycleError(
			"read managed worktrees", "git inventory unavailable",
			"verify --repo points at a git checkout, run `git worktree list --porcelain`, then retry `"+retry+"`", err)
	}
	registeredPaths, err := worktree.RegisteredPaths(armIO(), ctx.RepoPath)
	if err != nil {
		return worktree.ReconcileResult{}, nil, worktreeLifecycleError(
			"read registered worktree paths", "git inventory evidence is unavailable",
			"run `git worktree list --porcelain` and retry `"+retry+"`", err)
	}
	issues, err := loadIssuesForReconcile(ctx)
	if err != nil {
		return worktree.ReconcileResult{}, nil, worktreeLifecycleError(
			"load claim state", "worktree inventory read succeeded but materialized claim state is unavailable",
			"run `arm materialize` (or repair the ops worktree) and retry `"+retry+"`", err)
	}
	now := time.Now()
	result := worktree.ReconcileWithLocalEvidence(worktrees, worktreeFacts(issues, now), managedWorktreeRoots(ctx.RepoPath), registeredPaths)
	return result, issues, nil
}

func issuePresence(issues map[string]*materialize.Issue) map[string]bool {
	present := make(map[string]bool, len(issues))
	for id := range issues {
		present[id] = true
	}
	return present
}

func printLines(w io.Writer, lines []string) {
	for _, line := range lines {
		_, _ = fmt.Fprintln(w, line)
	}
}

func managedWorktreeRoots(repoPath string) []string {
	abs := repoPath
	if resolved, err := filepath.Abs(repoPath); err == nil {
		abs = resolved
	}
	return []string{worktree.CanonicalRoot(repoPath), worktree.NormalizePath(abs)}
}

func loadIssuesForReconcile(ctx *config.Context) (map[string]*materialize.Issue, error) {
	store := newSnapshotStore(ctx)
	snap, err := store.Load(context.Background())
	if err != nil {
		return nil, err
	}
	if snap.Issues == nil {
		return map[string]*materialize.Issue{}, nil
	}
	return snap.Issues, nil
}

func worktreeFacts(issues map[string]*materialize.Issue, now time.Time) map[string]worktree.IssueFacts {
	out := make(map[string]worktree.IssueFacts, len(issues))
	for id, iss := range issues {
		if iss == nil {
			continue
		}
		out[id] = worktree.IssueFacts{
			ID:           iss.ID,
			Status:       iss.Status,
			ClaimedBy:    iss.ClaimedBy,
			WorktreePath: iss.WorktreePath,
			ClaimStale:   iss.ClaimStale(now.Unix()),
		}
	}
	return out
}

func gcExitError(failed, ambiguous []string) error {
	return worktree.GCExit(failed, ambiguous)
}

func worktreeLifecycleError(operation, state, next string, cause error) error {
	return fmt.Errorf("%s: %w\nstate: %s\nnext: %s", operation, cause, state, next)
}

type worktreeRow struct {
	ID     string `json:"id,omitempty"`
	Path   string `json:"path,omitempty"`
	Class  string `json:"class,omitempty"`
	Action string `json:"action,omitempty"`
}

func worktreeListRows(result worktree.ReconcileResult) []worktreeRow {
	rows := make([]worktreeRow, 0,
		len(result.BoundWorktrees)+len(result.Orphans)+len(result.Ghosts)+
			len(result.GCRemovalSet)+len(result.Unrecognized)+len(result.GCAmbiguous))
	for _, id := range result.BoundWorktrees {
		rows = append(rows, worktreeRow{ID: id, Class: "bound"})
	}
	for _, id := range result.Orphans {
		rows = append(rows, worktreeRow{ID: id, Class: "orphan"})
	}
	for _, id := range result.Ghosts {
		rows = append(rows, worktreeRow{ID: id, Class: "ghost"})
	}
	for _, id := range result.GCRemovalSet {
		rows = append(rows, worktreeRow{ID: id, Class: "gc_ready"})
	}
	for _, path := range result.Unrecognized {
		rows = append(rows, worktreeRow{Path: path, Class: "unrecognized"})
	}
	for _, id := range result.GCAmbiguous {
		rows = append(rows, worktreeRow{ID: id, Class: "ambiguous"})
	}
	return rows
}

func writeWorktreeGCEnvelope(cmd *cobra.Command, removed, skipped, failed, ambiguous []string, dryRun bool) error {
	removedAction := "removed"
	if dryRun {
		removedAction = "would_remove"
	}
	rows := make([]worktreeRow, 0, len(removed)+len(skipped)+len(failed)+len(ambiguous))
	for _, id := range removed {
		rows = append(rows, worktreeRow{ID: id, Action: removedAction})
	}
	if !dryRun {
		for _, id := range skipped {
			rows = append(rows, worktreeRow{ID: id, Action: "skipped"})
		}
		for _, id := range failed {
			rows = append(rows, worktreeRow{ID: id, Action: "failed"})
		}
	}
	for _, id := range ambiguous {
		rows = append(rows, worktreeRow{ID: id, Action: "ambiguous"})
	}
	help := []string{"arm worktree list classifies bound, orphan, ghost, and gc-ready worktrees"}
	switch {
	case len(rows) == 0 && dryRun:
		help = []string{"dry-run: no worktrees would be removed", help[0]}
	case len(rows) == 0:
		help = []string{"no worktrees removed", help[0]}
	case dryRun:
		help = []string{"dry-run: no worktrees were removed", help[0]}
	}
	return writeCommandEnvelope(cmd.OutOrStdout(), "worktrees", rows, help, func(env *output.Envelope) error {
		if dryRun {
			if err := env.AddAdjunct("dry_run", true); err != nil {
				return err
			}
			if err := addSliceCountAdjuncts(env, "would_remove", removed); err != nil {
				return err
			}
		} else {
			if err := addSliceCountAdjuncts(env, "removed", removed); err != nil {
				return err
			}
			if err := addSliceCountAdjuncts(env, "skipped", skipped); err != nil {
				return err
			}
			if err := addSliceCountAdjuncts(env, "failed", failed); err != nil {
				return err
			}
		}
		return addSliceCountAdjuncts(env, "ambiguous", ambiguous)
	})
}

func addSliceCountAdjuncts(env *output.Envelope, key string, ids []string) error {
	if err := env.AddAdjunct(key, ids); err != nil {
		return err
	}
	return env.AddAdjunct(key+"_count", len(ids))
}

func writeWorktreeListEnvelope(cmd *cobra.Command, result worktree.ReconcileResult) error {
	help := []string{"arm worktree gc removes merged and cancelled worktrees"}
	if len(result.BoundWorktrees) == 0 && len(result.Orphans) == 0 &&
		len(result.Ghosts) == 0 && len(result.GCRemovalSet) == 0 &&
		len(result.Unrecognized) == 0 && len(result.GCAmbiguous) == 0 {
		help = []string{"no managed worktrees found", help[0]}
	}
	return writeCommandEnvelope(cmd.OutOrStdout(), "worktrees", worktreeListRows(result), help, func(env *output.Envelope) error {
		adjuncts := map[string]any{
			"bound":        result.BoundWorktrees,
			"orphans":      result.Orphans,
			"ghosts":       result.Ghosts,
			"gc_ready":     result.GCRemovalSet,
			"unrecognized": result.Unrecognized,
			"ambiguous":    result.GCAmbiguous,
		}
		for key, value := range adjuncts {
			if err := env.AddAdjunct(key, value); err != nil {
				return err
			}
		}
		return nil
	})
}
