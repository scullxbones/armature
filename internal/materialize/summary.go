package materialize

import (
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/scullxbones/armature/internal/traceability"
)

// Summarize writes the dag summary for one session and runs sign-off when
// the session approves drafts. structured is json or agent format.
// nonInteractive is the session flag. Either one lists drafts instead of
// opening the review. review runs only for an interactive session that has
// drafts; it returns the approved ids and whether the reviewer signed off.
// signOff runs when a sign-off happens. Its artifact function renders the
// markdown at the time the command samples, after the transition ops.
func Summarize(
	out io.Writer,
	state *State,
	cov traceability.Coverage,
	root string,
	approveAll bool,
	structured bool,
	nonInteractive bool,
	review func(drafts []*Issue, cited []bool) (approved []string, done bool, err error),
	signOff func(approved []string, artifact func(now time.Time) string),
) error {
	drafts := selectDrafts(state, root)
	batch := structured || nonInteractive
	if len(drafts) == 0 {
		writeEmptySummary(out, batch, approveAll)
		return nil
	}
	if batch {
		summarizeBatch(out, drafts, cov, approveAll, signOff)
		return nil
	}
	return summarizeInteractive(out, drafts, cov, review, signOff)
}

func selectDrafts(state *State, root string) []*Issue {
	if state == nil {
		return nil
	}
	if root != "" {
		return sortedDrafts(walkDrafts(state, root))
	}
	var drafts []*Issue
	for _, issue := range state.Issues {
		if issue.Provenance.Confidence == traceability.ConfidenceDraft {
			drafts = append(drafts, issue)
		}
	}
	return sortedDrafts(drafts)
}

func walkDrafts(state *State, id string) []*Issue {
	issue, ok := state.Issues[id]
	if !ok {
		return nil
	}
	var result []*Issue
	if issue.Provenance.Confidence == traceability.ConfidenceDraft {
		result = append(result, issue)
	}
	for _, childID := range issue.Children {
		result = append(result, walkDrafts(state, childID)...)
	}
	return result
}

func sortedDrafts(drafts []*Issue) []*Issue {
	order := make([]string, 0, len(drafts))
	grouped := make(map[string][]*Issue, len(drafts))
	for _, issue := range drafts {
		if _, seen := grouped[issue.ID]; !seen {
			order = append(order, issue.ID)
		}
		grouped[issue.ID] = append(grouped[issue.ID], issue)
	}
	sort.Strings(order)
	sorted := make([]*Issue, 0, len(drafts))
	for _, id := range order {
		sorted = append(sorted, grouped[id]...)
	}
	return sorted
}

func summarizeBatch(
	out io.Writer,
	drafts []*Issue,
	cov traceability.Coverage,
	approveAll bool,
	signOff func(approved []string, artifact func(now time.Time) string),
) {
	if approveAll {
		ids := draftIDs(drafts)
		signOff(ids, func(now time.Time) string {
			return summaryMarkdown(drafts, ids, cov, now)
		})
	}
	writeSummaryJSON(out, pendingRows(drafts), approveAll)
}

func summarizeInteractive(
	out io.Writer,
	drafts []*Issue,
	cov traceability.Coverage,
	review func(drafts []*Issue, cited []bool) (approved []string, done bool, err error),
	signOff func(approved []string, artifact func(now time.Time) string),
) error {
	writeCoverage(out, cov)
	approved, done, err := review(drafts, citedFlags(drafts, cov))
	if err != nil {
		return err
	}
	if done {
		signOff(approved, func(now time.Time) string {
			return summaryMarkdown(drafts, approved, cov, now)
		})
	}
	return nil
}

func writeEmptySummary(out io.Writer, batch, approveAll bool) {
	if !batch {
		_, _ = fmt.Fprintln(out, "No draft nodes found.")
		return
	}
	writeSummaryJSON(out, []pendingRow{}, approveAll)
}

func writeCoverage(out io.Writer, cov traceability.Coverage) {
	_, _ = fmt.Fprintf(out, "Traceability: %.1f%% (%d/%d nodes cited)\n\n",
		cov.CoveragePct, cov.CitedNodes, cov.TotalNodes)
}

type pendingRow struct {
	IssueID string `json:"issue_id"`
	Title   string `json:"title"`
	Status  string `json:"status"`
}

func pendingRows(drafts []*Issue) []pendingRow {
	rows := make([]pendingRow, len(drafts))
	for i, issue := range drafts {
		rows[i] = pendingRow{IssueID: issue.ID, Title: issue.Title, Status: issue.Status}
	}
	return rows
}

func draftIDs(drafts []*Issue) []string {
	ids := make([]string, len(drafts))
	for i, issue := range drafts {
		ids[i] = issue.ID
	}
	return ids
}

func writeSummaryJSON(out io.Writer, pending []pendingRow, approveAll bool) {
	data, err := json.MarshalIndent(map[string]any{
		"pending_dag_confirmation": pending,
		"count":                    len(pending),
		"approve_all":              approveAll,
	}, "", "  ")
	if err != nil {
		data = nil
	}
	_, _ = fmt.Fprintln(out, string(data))
}

func citedFlags(drafts []*Issue, cov traceability.Coverage) []bool {
	uncited := uncitedIDs(cov)
	flags := make([]bool, len(drafts))
	for i, issue := range drafts {
		_, miss := uncited[issue.ID]
		flags[i] = !miss
	}
	return flags
}

func uncitedIDs(cov traceability.Coverage) map[string]struct{} {
	set := make(map[string]struct{})
	for _, id := range cov.Uncited {
		set[id] = struct{}{}
	}
	for _, id := range cov.DraftUncited {
		set[id] = struct{}{}
	}
	return set
}

func summaryMarkdown(reviewed []*Issue, approved []string, cov traceability.Coverage, now time.Time) string {
	approvedSet := make(map[string]struct{}, len(approved))
	for _, id := range approved {
		approvedSet[id] = struct{}{}
	}
	var sb strings.Builder
	sb.WriteString("# DAG Summary Review\n\n")
	fmt.Fprintf(&sb, "**Date:** %s\n\n", now.UTC().Format("2006-01-02T15:04:05Z"))
	fmt.Fprintf(&sb, "**Traceability:** %.1f%% (%d/%d cited)\n\n",
		cov.CoveragePct, cov.CitedNodes, cov.TotalNodes)
	sb.WriteString("## Review Results\n\n")
	sb.WriteString("| ID | Title | Status |\n|---|---|---|\n")
	for _, issue := range reviewed {
		status := "skipped/rejected"
		if _, ok := approvedSet[issue.ID]; ok {
			status = "approved"
		}
		fmt.Fprintf(&sb, "| %s | %s | %s |\n", issue.ID, issue.Title, status)
	}
	return sb.String()
}
