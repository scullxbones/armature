package contextreport

import (
	"bytes"
	"fmt"
	"io/fs"
	"sort"
	"time"

	ctxpkg "github.com/scullxbones/armature/internal/context"
	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/output"
	"github.com/scullxbones/armature/internal/ready"
)

// dynamicInvocationPaths includes render-context as live RenderAgent JSON;
// wrapping it would change the CLI contract.
func dynamicInvocationPaths() []string {
	return []string{"list", "ready", "show", "render-context"}
}

func aocEnvelopePaths() []string {
	return []string{"list", "ready", "show"}
}

func priceDynamicInvocations(state *materialize.State, index materialize.Index, files fs.FS) ([]artifact, []byte, error) {
	listPayload, err := measureList(index)
	if err != nil {
		return nil, nil, err
	}
	readyPayload, err := measureReady(index, state, time.Unix(fixtureReadyNow, 0))
	if err != nil {
		return nil, nil, err
	}
	showPayload, err := measureShow(state)
	if err != nil {
		return nil, nil, err
	}
	renderPayload, bundlePayload, err := measureRenderContext(state, files)
	if err != nil {
		return nil, nil, err
	}

	artifacts := []artifact{
		price("list", classInvocation, listPayload),
		price("ready", classInvocation, readyPayload),
		price("show", classInvocation, showPayload),
		price("render-context", classInvocation, renderPayload),
	}
	return artifacts, bundlePayload, nil
}

func measureList(index materialize.Index) ([]byte, error) {
	ids := make([]string, 0, len(index))
	for id := range index {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	var buf bytes.Buffer
	if err := output.WriteListEnvelope(&buf, output.ListRows(outputListFacts(index), ids), nil, false, false); err != nil {
		return nil, fmt.Errorf("render list envelope: %w", err)
	}
	return buf.Bytes(), nil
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
			"", issue.Status, "", issue.Title, "", "", "", "", issue.ClaimedBy,
			issue.ClaimedAt, issue.LastHeartbeat, issue.LastClaimingWorkerActivity,
			issue.ClaimTTL, issue.ClaimStale(now),
			nil, nil, nil, nil,
		)
	}
	return out
}

func planReady(index materialize.Index, issues map[string]*materialize.Issue, now int64) ([]ready.ReadyEntry, []ready.ExpiredClaimEntry) {
	_, entries, expired, _, _ := ready.PlanQueue(
		readyQueueFacts(index, issues, now),
		readyClaimFacts(issues, now),
		"", "", "",
		false, false, false, false,
	)
	return entries, expired
}

func contextFacts(state *materialize.State) map[string]ctxpkg.IssueFacts {
	if state == nil {
		return nil
	}
	out := make(map[string]ctxpkg.IssueFacts, len(state.Issues))
	for id, issue := range state.Issues {
		if issue == nil {
			continue
		}
		f := ctxpkg.IssueFacts{
			ID:               issue.ID,
			Title:            issue.Title,
			Type:             issue.Type,
			Status:           issue.Status,
			Parent:           issue.Parent,
			Priority:         issue.Priority,
			DefinitionOfDone: issue.DefinitionOfDone,
			Outcome:          issue.Outcome,
			Scope:            append([]string(nil), issue.Scope...),
			ContextFiles:     append([]string(nil), issue.ContextFiles...),
			Children:         append([]string(nil), issue.Children...),
			BlockedBy:        append([]string(nil), issue.BlockedBy...),
			Blocks:           append([]string(nil), issue.Blocks...),
			Context:          append([]byte(nil), issue.Context...),
		}
		for _, n := range issue.Notes {
			f.Notes = append(f.Notes, ctxpkg.NoteFact{Timestamp: n.Timestamp, Msg: n.Msg, Deleted: n.Deleted})
		}
		for _, d := range issue.Decisions {
			f.Decisions = append(f.Decisions, ctxpkg.DecisionFact{Topic: d.Topic, Choice: d.Choice, Rationale: d.Rationale})
		}
		out[id] = f
	}
	return out
}

func measureReady(index materialize.Index, state *materialize.State, now time.Time) ([]byte, error) {
	entries, expired := planReady(index, state.Issues, now.Unix())
	var buf bytes.Buffer
	if err := output.WriteReadyEnvelope(
		&buf,
		readyOutputIssues(entries),
		nil,
		false,
		readyOutputExpired(expired),
		"",
		"",
	); err != nil {
		return nil, fmt.Errorf("render ready envelope: %w", err)
	}
	return buf.Bytes(), nil
}

func measureShow(state *materialize.State) ([]byte, error) {
	issue, ok := state.Issues[fixtureShowIssue]
	if !ok || issue == nil {
		return nil, fmt.Errorf("fixture issue %s not found", fixtureShowIssue)
	}
	row := output.MarshalIssue(outputIssueFacts(issue))
	row, trunc := output.TruncateShowIssue(row)
	var buf bytes.Buffer
	if err := output.WriteShowEnvelope(&buf, []string{issue.ID}, []output.IssueJSON{row}, trunc); err != nil {
		return nil, fmt.Errorf("render show envelope: %w", err)
	}
	return buf.Bytes(), nil
}

func measureRenderContext(state *materialize.State, files fs.FS) (invocation, bundle []byte, err error) {
	facts := contextFacts(state)
	raw, err := ctxpkg.RenderAgent(fixtureShowIssue, facts, ctxpkg.Options{Files: files, SkipTruncate: true})
	if err != nil {
		return nil, nil, fmt.Errorf("render render-context bundle: %w", err)
	}
	agent, err := ctxpkg.RenderAgent(fixtureShowIssue, facts, ctxpkg.Options{Files: files, TokenBudget: defaultTokenBudget})
	if err != nil {
		return nil, nil, fmt.Errorf("render render-context invocation: %w", err)
	}
	return append([]byte(agent), '\n'), []byte(raw), nil
}
