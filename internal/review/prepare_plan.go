package review

import (
	"encoding/json"
	"fmt"
	"path/filepath"
)

// PlanPrepare builds the review bundle for arm review prepare and the text
// the shell prints. body is the bundle JSON. line is the human sentence when
// outputFile is set and structured is false. bundleID is set when outputFile
// is set and structured is true; the shell prints the bundles row from it.
//
// issue is nil when the snapshot has no such issue. title, issueType, and
// outcome are that issue's fields. resolve runs only after the issue and its
// acceptance criteria are accepted. It returns the git directory, the binding
// issue id, and the fallback used when the binding issue id is empty.
// evidence runs only when issuesDir and the delivery head are both set.
// The shell supplies git and those two effects. This function does not read
// the clock, git, or the filesystem itself.
func PlanPrepare(
	git gitAdapter,
	issueID, base, head, outputFile string,
	structured bool,
	issue *IssueData,
	title, issueType, outcome, issuesDir string,
	resolve func() (gitDir, bindingIssue string, envIssue func() string, err error),
	evidence func() ([]byte, error),
) (body []byte, line, bundleID string, err error) {
	if issue == nil {
		return nil, "", "", fmt.Errorf("issue %q not found", issueID)
	}
	criteria, err := ParseAcceptanceCriteria(json.RawMessage(issue.Acceptance))
	if err != nil {
		return nil, "", "", fmt.Errorf("failed to parse acceptance criteria: %w", err)
	}
	gitDir, bindingIssue, envIssue, err := resolve()
	if err != nil {
		return nil, "", "", fmt.Errorf("resolve git dir for activity log: %w", err)
	}
	logPath := activityLogPath(gitDir, bindingIssue, issueID, envIssue)
	bundle, err := Prepare(
		git, issueID, title, issue.DefinitionOfDone, issueType, outcome,
		issue.Scope, criteria, base, head, logPath,
	)
	if err != nil {
		return nil, "", "", fmt.Errorf("prepare review bundle: %w", err)
	}
	if err := preparedEvidence(bundle, issuesDir, evidence); err != nil {
		return nil, "", "", fmt.Errorf("attach gate evidence: %w", err)
	}
	body, err = json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		return nil, "", "", fmt.Errorf("marshal bundle to JSON: %w", err)
	}
	line, bundleID = preparePresentation(outputFile, structured, bundle.BundleID)
	return body, line, bundleID, nil
}

// activityLogPath is the worktree activity log when the resolved binding
// issue is the one being prepared. An empty binding issue uses envIssue.
// Any other binding, or an empty git directory, leaves the log unset.
func activityLogPath(gitDir, bindingIssue, issueID string, envIssue func() string) string {
	resolved := bindingIssue
	if resolved == "" && gitDir != "" && envIssue != nil {
		resolved = envIssue()
	}
	if gitDir == "" || resolved != issueID {
		return ""
	}
	return filepath.Join(gitDir, "armature-activity.log")
}

// preparedEvidence attaches gate records when the shell has an issues
// directory and the bundle has a delivery head. Otherwise it leaves the
// bundle unchanged and does not call evidence.
func preparedEvidence(bundle *ReviewBundle, issuesDir string, evidence func() ([]byte, error)) error {
	if issuesDir == "" || bundle.Delivery.HeadSHA == "" {
		return nil
	}
	records, err := evidence()
	if err != nil {
		return err
	}
	return AttachGateEvidence(bundle, records)
}

// preparePresentation chooses the human sentence or the structured bundle id.
// Stdout (no output file) is neither: the shell prints body itself.
func preparePresentation(outputFile string, structured bool, bundleID string) (line, id string) {
	if outputFile == "" {
		return "", ""
	}
	if !structured {
		return fmt.Sprintf("Review bundle written to %s\n", outputFile), ""
	}
	return "", bundleID
}
