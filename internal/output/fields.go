package output

import (
	"encoding/json"
	"strings"
)

// ExtractIssueFields returns one scalar per comma-separated name, in request
// order. An unknown name is empty. derived is "true" when the issue was
// rollup-promoted and empty otherwise. blocked_by and blocks are a JSON
// array, or "[]" when the list is absent.
func ExtractIssueFields(issue IssueFacts, fieldList string) []string {
	names := strings.Split(fieldList, ",")
	values := make([]string, 0, len(names))
	for _, name := range names {
		values = append(values, issueField(issue, strings.TrimSpace(name)))
	}
	return values
}

func issueField(issue IssueFacts, name string) string {
	if value, ok := textField(issue, name); ok {
		return value
	}
	if value, ok := listField(issue, name); ok {
		return value
	}
	if value, ok := gitField(issue, name); ok {
		return value
	}
	return ""
}

func textField(issue IssueFacts, name string) (string, bool) {
	switch name {
	case "id":
		return issue.ID, true
	case "title":
		return issue.Title, true
	case "type":
		return issue.Type, true
	case "status":
		return issue.Status, true
	case "parent":
		return issue.Parent, true
	case "outcome":
		return issue.Outcome, true
	case "priority":
		return issue.Priority, true
	case "scope":
		return strings.Join(issue.Scope, ","), true
	case "assigned_worker":
		return issue.AssignedWorker, true
	case "claimed_by":
		return issue.ClaimedBy, true
	default:
		return "", false
	}
}

func listField(issue IssueFacts, name string) (string, bool) {
	switch name {
	case "blocked_by":
		return renderJSONList(issue.BlockedBy), true
	case "blocks":
		return renderJSONList(issue.Blocks), true
	default:
		return "", false
	}
}

func gitField(issue IssueFacts, name string) (string, bool) {
	switch name {
	case "branch":
		return issue.Branch, true
	case "base":
		return issue.Base, true
	case "tip":
		return issue.Tip, true
	case "pr":
		return issue.PR, true
	case "integration_branch":
		return issue.IntegrationBranch, true
	case "target_sha":
		return issue.TargetSHA, true
	case "combined_patch_id":
		return issue.CombinedPatchID, true
	case "matched_commit":
		return issue.MatchedCommit, true
	case "derived":
		return derivedText(issue.Derived), true
	default:
		return "", false
	}
}

func derivedText(derived bool) string {
	if derived {
		return "true"
	}
	return ""
}

func renderJSONList(values []string) string {
	if values == nil {
		return "[]"
	}
	rendered, err := json.Marshal(values)
	if err != nil {
		return "[]"
	}
	return string(rendered)
}
