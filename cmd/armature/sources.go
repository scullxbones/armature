package main

import (
	"context"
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

func sourcesAdd(appCtx *config.Context, dir, id, url, title, provider string) error {
	if appCtx.WorktreePath != "" {
		return sources.Add(armIO(), dir, appCtx.WorktreePath, adapters.New(appCtx.WorktreePath), id, url, title, provider)
	}
	return sources.Add(armIO(), dir, "", nil, id, url, title, provider)
}

func sourcesSync(ctx context.Context, appCtx *config.Context, dir string) ([]string, []bool, []string, []string, []string, error) {
	if appCtx.WorktreePath != "" {
		return sources.Sync(ctx, armIO(), dir, appCtx.WorktreePath, adapters.New(appCtx.WorktreePath))
	}
	return sources.Sync(ctx, armIO(), dir, "", nil)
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

			id := uuid.New().String()
			if providerType == "filesystem" && !filepath.IsAbs(url) {
				_, _ = fmt.Fprintf(cmd.ErrOrStderr(),
					"warning: relative filesystem path %q will be resolved from working directory at sync time; "+
						"safe when arm sync is always run from the repo root; use an absolute path to avoid this dependency\n", url)
			}

			if err := sourcesAdd(appCtx, dir, id, url, title, providerType); err != nil {
				return fmt.Errorf("register source: %w", err)
			}

			_, _ = fmt.Fprintf(cmd.OutOrStdout(), "added source %s (%s)\n", id, url)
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

			n, err := sources.Count(armIO(), dir)
			if err != nil {
				return fmt.Errorf("list sources: %w", err)
			}
			if n == 0 {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "no sources in manifest")
				return nil
			}

			workerID, logPath, err := resolveWorkerAndLogCmd(cmd)
			if err != nil {
				return fmt.Errorf("worker not initialized: %w", err)
			}

			lines, toStderr, ids, fingerprints, providers, syncErr := sourcesSync(cmd.Context(), appCtx, dir)
			success := 0
			for i, line := range lines {
				if toStderr[i] {
					_, _ = fmt.Fprintln(cmd.ErrOrStderr(), line)
					continue
				}
				o := ops.Op{
					Type:      ops.OpSourceFingerprint,
					TargetID:  ids[success],
					Timestamp: nowEpoch(),
					WorkerID:  workerID,
					Payload: ops.Payload{
						SHA:      fingerprints[success],
						Provider: providers[success],
					},
				}
				if err := appendLowStakesOp(mustState(cmd), logPath, o); err != nil {
					_, _ = fmt.Fprintf(cmd.ErrOrStderr(), "warning: emit source-fingerprint for %s: %v\n", ids[success], err)
				}
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), line)
				success++
			}
			return syncErr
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

			n, err := sources.Count(armIO(), dir)
			if err != nil {
				return fmt.Errorf("list sources: %w", err)
			}
			if n == 0 {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), "no sources in manifest")
				return nil
			}

			lines, err := sources.Verify(armIO(), dir)
			for _, line := range lines {
				_, _ = fmt.Fprintln(cmd.OutOrStdout(), line)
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
			sourceURL, err := sources.Lookup(armIO(), dir, sourceID)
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
						SourceURL: sourceURL,
					},
				}
				if err := appendLowStakesOp(state, logPath, op); err != nil {
					return err
				}

				result := map[string]string{"issue": issueID, "source_id": sourceID, "source_url": sourceURL}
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
