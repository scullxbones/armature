package validate

import (
	"testing"

	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/sources"
)

func sourceSetFromJSON(t *testing.T, data []byte) SourceSet {
	t.Helper()
	if len(data) == 0 {
		return SourceSet{}
	}
	var m sources.Manifest
	if err := m.Unmarshal(data); err != nil {
		return UnreadableSources(err)
	}
	ids := make(map[string]struct{}, len(m.Entries))
	for id := range m.Entries {
		ids[id] = struct{}{}
	}
	return KnownSources(ids)
}

func factsFromIssues(issues map[string]*materialize.Issue, now int64) map[string]IssueFacts {
	out := make(map[string]IssueFacts, len(issues))
	for id, issue := range issues {
		if issue == nil {
			continue
		}
		out[id] = issueFacts(issue, now)
	}
	return out
}

func issueFacts(issue *materialize.Issue, now int64) IssueFacts {
	f := IssueFacts{
		ID:                  issue.ID,
		Type:                issue.Type,
		Status:              issue.Status,
		Title:               issue.Title,
		Parent:              issue.Parent,
		DefinitionOfDone:    issue.DefinitionOfDone,
		EstComplexity:       issue.EstComplexity,
		Outcome:             issue.Outcome,
		ClaimedBy:           issue.ClaimedBy,
		ClaimStale:          issue.ClaimStale(now),
		CitationAcceptances: len(issue.CitationAcceptances),
		Scope:               append([]string(nil), issue.Scope...),
		ContextFiles:        append([]string(nil), issue.ContextFiles...),
		Children:            append([]string(nil), issue.Children...),
		BlockedBy:           append([]string(nil), issue.BlockedBy...),
		Blocks:              append([]string(nil), issue.Blocks...),
		Acceptance:          append([]byte(nil), issue.Acceptance...),
		Context:             append([]byte(nil), issue.Context...),
	}
	for _, link := range issue.SourceLinks {
		f.SourceEntryIDs = append(f.SourceEntryIDs, link.SourceEntryID)
	}
	for _, d := range issue.Decisions {
		f.Decisions = append(f.Decisions, DecisionFact{Topic: d.Topic, Choice: d.Choice})
	}
	return f
}

func validateState(state *materialize.State, opts Options) Result {
	if state == nil {
		return Validate(nil, opts)
	}
	return Validate(factsFromIssues(state.Issues, opts.Now), opts)
}
