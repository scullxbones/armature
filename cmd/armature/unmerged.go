package main

import (
	"fmt"
	"strings"

	"github.com/scullxbones/armature/internal/adapters"
	"github.com/scullxbones/armature/internal/config"
	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/spf13/cobra"
)

func transitionBranchPath(ctx *config.Context, _ string) string {
	if ctx == nil {
		return "."
	}
	if ctx.InvocationPath != "" {
		return ctx.InvocationPath
	}
	if ctx.RepoPath != "" {
		return ctx.RepoPath
	}
	return "."
}

func warnDoneNotMerged(cmd *cobra.Command, ctx *config.Context, issueID string) {
	if ctx == nil {
		return
	}
	live, _, err := replayIssueOps(ctx.IssuesDir, issueID)
	if err != nil || live == nil {
		return
	}
	if !doneTipOffIntegration(ctx, live) {
		return
	}
	integration := live.IntegrationBranch
	if integration == "" {
		integration = ctx.Config.IntegrationBranchOrDefault()
	}
	_, _ = fmt.Fprintf(cmd.ErrOrStderr(),
		"WARNING: %s is done on its branch and is not merged to %s.\n"+
			"Merge the delivery to %s, then run: arm merged --issue %s\n",
		issueID, integration, integration, issueID)
}

func doneTipOffIntegration(ctx *config.Context, issue *materialize.Issue) bool {
	if ctx == nil || issue == nil || issue.Status != ops.StatusDone {
		return false
	}
	tip := strings.TrimSpace(issue.Tip)
	if tip == "" {
		return false
	}
	integration := strings.TrimSpace(issue.IntegrationBranch)
	if integration == "" {
		integration = ctx.Config.IntegrationBranchOrDefault()
	}
	git := adapters.New(ctx.RepoPath)
	if _, err := git.ResolveRevision(integration); err != nil {
		return true
	}
	onTarget, err := git.IsAncestor(tip, integration)
	if err != nil {
		return true
	}
	return !onTarget
}

func unmergedDoneIDs(ctx *config.Context, issues map[string]*materialize.Issue) []string {
	if ctx == nil {
		return nil
	}
	var ids []string
	for id, issue := range issues {
		if doneTipOffIntegration(ctx, issue) {
			ids = append(ids, id)
		}
	}
	return ids
}

func warnUnmergedDoneIssues(cmd *cobra.Command, ctx *config.Context, issues map[string]*materialize.Issue) {
	ids := unmergedDoneIDs(ctx, issues)
	if len(ids) == 0 {
		return
	}
	_, _ = fmt.Fprintf(cmd.OutOrStdout(),
		"WARNING: done issues whose delivery tip is not on the integration branch: %s\n"+
			"Merge each tip, then run arm merged --issue <id>. done is not merged.\n",
		strings.Join(ids, ", "))
}
