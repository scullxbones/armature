package main

import (
	"fmt"
	"path/filepath"

	"github.com/google/uuid"
	"github.com/scullxbones/armature/internal/adapters"
	"github.com/scullxbones/armature/internal/config"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/sources"
	"github.com/spf13/cobra"
)

func sourcesDir(ctx *config.Context) string {
	if ctx == nil {
		return filepath.Join(".", "sources")
	}
	return filepath.Join(ctx.IssuesDir, "sources")
}

func sourcesLifecycle(appCtx *config.Context, dir string) *sources.Lifecycle {
	if appCtx.WorktreePath != "" {
		gc := adapters.New(appCtx.WorktreePath)
		return sources.NewLifecycleWithCommitter(armIO(), dir, appCtx.WorktreePath, gc)
	}
	return sources.NewLifecycle(armIO(), dir)
}

func newSourcesCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sources",
		Short: "Manage external knowledge sources",
	}

	cmd.AddCommand(newSourcesAddCmd())
	cmd.AddCommand(newSourcesSyncCmd())
	cmd.AddCommand(newSourcesVerifyCmd())
	cmd.AddCommand(newSourcesLinkCmd())
	cmd.AddCommand(newAcceptCitationCmd())
	cmd.AddCommand(newStaleReviewCmd())

	return cmd
}

func newSourcesAddCmd() *cobra.Command {
	var url, providerType, title string

	cmd := &cobra.Command{
		Use:   "add",
		Short: "Add a new source to the manifest",
		RunE: func(cmd *cobra.Command, args []string) error {
			appCtx := currentCtx(cmd)
			dir := sourcesDir(appCtx)

			lc := sourcesLifecycle(appCtx, dir)

			entry := sources.SourceEntry{
				ID:           uuid.New().String(),
				URL:          url,
				Title:        title,
				ProviderType: providerType,
			}

			if providerType == "filesystem" && !filepath.IsAbs(url) {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(),
					"warning: relative filesystem path %q will be resolved from working directory at sync time; "+
						"safe when arm sync is always run from the repo root; use an absolute path to avoid this dependency\n", url)
			}

			registered, err := lc.Register(entry)
			if err != nil {
				return fmt.Errorf("register source: %w", err)
			}

			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "added source %s (%s)\n", registered.ID, registered.URL)
			return nil
		},
	}

	cmd.Flags().StringVar(&url, "url", "", "URL or path of the source")
	cmd.Flags().StringVar(&providerType, "type", "", "provider type: filesystem, confluence, sharepoint")
	cmd.Flags().StringVar(&title, "title", "", "optional title for the source")
	_ = cmd.MarkFlagRequired("url")
	_ = cmd.MarkFlagRequired("type")

	return cmd
}

func newSourcesSyncCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "sync",
		Short: "Fetch and cache content for all sources",
		RunE: func(cmd *cobra.Command, args []string) error {
			appCtx := currentCtx(cmd)
			dir := sourcesDir(appCtx)

			lc := sourcesLifecycle(appCtx, dir)

			entries, err := lc.ListAll()
			if err != nil {
				return fmt.Errorf("list sources: %w", err)
			}

			if len(entries) == 0 {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "no sources in manifest")
				return nil
			}

			workerID, logPath, err := resolveWorkerAndLogCmd(cmd)
			if err != nil {
				return fmt.Errorf("worker not initialized: %w", err)
			}

			results, err := lc.SyncAll(cmd.Context())

			for _, result := range results {
				if result.Error != nil {
					_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "sync %s: %v\n", result.ID, result.Error)
				} else {
					o := ops.Op{
						Type:      ops.OpSourceFingerprint,
						TargetID:  result.ID,
						Timestamp: nowEpoch(),
						WorkerID:  workerID,
						Payload: ops.Payload{
							SHA:      result.Fingerprint,
							Provider: result.ProviderType,
						},
					}
					if syncErr := appendLowStakesOp(mustState(cmd), logPath, o); syncErr != nil {
						_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "warning: emit source-fingerprint for %s: %v\n", result.ID, syncErr)
					}
					_, _ = fmt.Fprintf(cmd.OutOrStdout(), "synced %s  fp=%s\n", result.ID, ops.TruncateWorkerID(result.Fingerprint, 8))
				}
			}

			if err != nil {
				return err
			}

			return nil
		},
	}
}

func newSourcesVerifyCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "verify",
		Short: "Verify cached content matches stored fingerprints",
		RunE: func(cmd *cobra.Command, args []string) error {
			appCtx := currentCtx(cmd)
			dir := sourcesDir(appCtx)

			lc := sources.NewLifecycle(armIO(), dir)

			entries, err := lc.ListAll()
			if err != nil {
				return fmt.Errorf("list sources: %w", err)
			}

			if len(entries) == 0 {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "no sources in manifest")
				return nil
			}

			results, err := lc.VerifyAll()

			for _, result := range results {
				if result.Error != nil {
					_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%-40s  ERROR  %v\n", result.ID, result.Error)
				} else {
					switch result.Status {
					case sources.VerifyOK:
						_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%-40s  OK\n", result.ID)
					case sources.VerifyStale:
						_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%-40s  STALE  (cached content exists but last sync failed)\n", result.ID)
					case sources.VerifyMissing:
						_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%-40s  MISSING\n", result.ID)
					case sources.VerifyChanged:
						_, _ = fmt.Fprintf(cmd.OutOrStdout(), "%-40s  CHANGED  (stored=%s actual=%s)\n",
							result.ID, ops.TruncateWorkerID(result.Stored, 8), ops.TruncateWorkerID(result.Current, 8))
					}
				}
			}

			// The per-source lines above are the verify report and are already
			// on stdout; a non-OK result is that report's payload, not a
			// Command Failure (ADR 0020 §7). Exit non-zero on the protocol.
			if err != nil {
				return skipCommandFailure(err)
			}
			return nil
		},
	}
}

func newSourcesLinkCmd() *cobra.Command {
	var issueIDs []string
	var sourceID string

	cmd := &cobra.Command{
		Use:   "link [issue-id]",
		Short: "Link one or more issues to a source entry in the manifest",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(issueIDs) == 0 && len(args) > 0 {
				issueIDs = []string{args[0]}
			}
			if len(issueIDs) == 0 {
				return fmt.Errorf("issue ID is required (via --issue flag or positional argument)")
			}

			state := mustState(cmd)
			ctx := state.ctx

			dir := sourcesDir(ctx)
			lc := sources.NewLifecycle(armIO(), dir)

			entry, err := lc.Get(sourceID)
			if err != nil {
				return fmt.Errorf("source-id %q not found in manifest: %w", sourceID, err)
			}
			workerID, logPath, err := resolveWorkerAndLogCmd(cmd)
			if err != nil {
				return err
			}

			for _, issueID := range issueIDs {
				op := ops.Op{
					Type:      ops.OpSourceLink,
					TargetID:  issueID,
					Timestamp: nowEpoch(),
					WorkerID:  workerID,
					Payload: ops.Payload{
						SourceID:  sourceID,
						SourceURL: entry.URL,
					},
				}
				if err := appendLowStakesOp(state, logPath, op); err != nil {
					return err
				}

				result := map[string]string{"issue": issueID, "source_id": sourceID, "source_url": entry.URL}
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), string(marshalOrNil(result)))
			}
			return nil
		},
	}

	cmd.Flags().StringArrayVar(&issueIDs, "issue", nil, "issue ID to link (repeatable)")
	cmd.Flags().StringVar(&sourceID, "source-id", "", "UUID of the source entry in the manifest")
	_ = cmd.MarkFlagRequired("source-id")
	return cmd
}
