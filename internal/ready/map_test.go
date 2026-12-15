package ready

import "github.com/scullxbones/armature/internal/materialize"

func queueFacts(index materialize.Index, issues map[string]*materialize.Issue, now int64) map[string]Facts {
	out := make(map[string]Facts, len(index))
	for id, e := range index {
		var priority, scopeEst, confidence, claimedBy string
		var scope []string
		var claimedAt, lastHeartbeat, lastActivity int64
		var claimTTL int
		var claimStale bool
		if issue := issues[id]; issue != nil {
			priority = issue.Priority
			scope = issue.Scope
			scopeEst = issue.EstComplexity
			confidence = issue.Provenance.Confidence
			claimedBy = issue.ClaimedBy
			claimedAt = issue.ClaimedAt
			lastHeartbeat = issue.LastHeartbeat
			claimTTL = issue.ClaimTTL
			lastActivity = issue.LastClaimingWorkerActivity
			claimStale = issue.ClaimStale(now)
		}
		out[id] = NewFacts(
			e.Type, e.Status, e.Parent, e.Title, priority, e.AssignedWorker, scopeEst, confidence, claimedBy,
			claimedAt, lastHeartbeat, lastActivity, claimTTL, claimStale,
			scope, e.Children, e.BlockedBy, e.Blocks,
		)
	}
	return out
}

func claimFactsFromIssues(issues map[string]*materialize.Issue, now int64) map[string]Facts {
	out := make(map[string]Facts, len(issues))
	for id, issue := range issues {
		if issue == nil {
			continue
		}
		out[id] = NewFacts(
			"", issue.Status, "", issue.Title, "", issue.AssignedWorker, "", "", issue.ClaimedBy,
			issue.ClaimedAt, issue.LastHeartbeat, issue.LastClaimingWorkerActivity,
			issue.ClaimTTL, issue.ClaimStale(now),
			nil, nil, nil, nil,
		)
	}
	return out
}
