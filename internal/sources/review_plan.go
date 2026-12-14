package sources

import (
	"fmt"
	"sort"
	"strings"
)

const noStaleSources = "No stale sources detected."

// Cite is one issue and the source entries it links. The command builds
// this from materialized state; the plan does not read the snapshot.
type Cite struct {
	ID      string
	Title   string
	Sources []string
}

// Cited is one issue a stale source still points at.
type Cited struct {
	ID    string
	Title string
}

// Review is the stale-review decision. Message is the human sentence when
// Items is empty. Items are sorted by source id.
type Review struct {
	Message string
	Items   []ReviewItem
}

// ReviewItem is one source the operator should look at. Issues is nil when
// nothing cites the source, which is what the JSON report encodes as null.
type ReviewItem struct {
	SourceID string
	Summary  string
	Issues   []Cited
}

// Note is one ops note the command appends after an interactive review.
// Timestamp is the injected now, in Unix seconds.
type Note struct {
	IssueID   string
	Message   string
	Timestamp int64
	WorkerID  string
}

// PlanStaleReview decides which verify results an operator must review.
// results is the slice from Lifecycle.VerifyAll, including the non-OK error
// that function returns alongside a partial report. A VerifyError stops the
// plan. The plan does not read the clock; note time is PlanReviewNotes.
func PlanStaleReview(results []verifyResult, cites []Cite) (Review, error) {
	var items []ReviewItem
	for _, result := range results {
		item, include, err := reviewItem(result, cites)
		if err != nil {
			return Review{}, err
		}
		if !include {
			continue
		}
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool {
		return idLess(items[i].SourceID, items[j].SourceID)
	})
	if len(items) == 0 {
		return Review{Message: noStaleSources}, nil
	}
	return Review{Items: items}, nil
}

func reviewItem(result verifyResult, cites []Cite) (ReviewItem, bool, error) {
	switch result.Status {
	case VerifyError:
		return ReviewItem{}, false, fmt.Errorf("read cache for %s: %w", result.ID, result.Error)
	case VerifyChanged, VerifyMissing, VerifyStale:
		return ReviewItem{
			SourceID: result.ID,
			Summary:  changeSummary(result),
			Issues:   citedIssues(cites, result.ID),
		}, true, nil
	default:
		return ReviewItem{}, false, nil
	}
}

func changeSummary(result verifyResult) string {
	switch result.Status {
	case VerifyChanged:
		return fmt.Sprintf("fingerprint changed (stored: %s, current: %s)",
			prefix(result.Stored, 8), prefix(result.Current, 8))
	case VerifyMissing:
		return "no cache found"
	case VerifyStale:
		return "last sync failed; cached content may be stale"
	default:
		return ""
	}
}

// prefix is the same leading-byte cut as ops.TruncateWorkerID. sources does
// not import ops; the review sentence is owned here.
func prefix(id string, n int) string {
	out := make([]byte, 0, len(id))
	for _, b := range []byte(id) {
		if len(out) >= n {
			break
		}
		out = append(out, b)
	}
	return string(out)
}

func idLess(left, right string) bool {
	return strings.Compare(left, right) == -1
}

func citedIssues(cites []Cite, sourceID string) []Cited {
	var cited []Cited
	for _, cite := range cites {
		if !hasSource(cite.Sources, sourceID) {
			continue
		}
		cited = append(cited, Cited{ID: cite.ID, Title: cite.Title})
	}
	sort.Slice(cited, func(i, j int) bool {
		return idLess(cited[i].ID, cited[j].ID)
	})
	return cited
}

func hasSource(ids []string, sourceID string) bool {
	for _, id := range ids {
		if id == sourceID {
			return true
		}
	}
	return false
}

// PlanReviewNotes names the notes for decisions aligned with items.
// Code 1 is confirmed and code 2 is flagged, matching the stale-review TUI.
// Every other code, including skip and pending, produces no note. now is the
// Unix timestamp copied onto each note. This function does not call the clock.
func PlanReviewNotes(items []ReviewItem, decisions []int, workerID string, now int64) []Note {
	var notes []Note
	for i, item := range items {
		word, ok := decisionWord(decisions[i])
		if !ok {
			continue
		}
		for _, issue := range item.Issues {
			notes = append(notes, Note{
				IssueID:   issue.ID,
				Message:   fmt.Sprintf("stale-review: source %s %s — %s", item.SourceID, word, item.Summary),
				Timestamp: now,
				WorkerID:  workerID,
			})
		}
	}
	return notes
}

func decisionWord(code int) (string, bool) {
	switch code {
	case 1:
		return "confirmed", true
	case 2:
		return "flagged", true
	default:
		return "", false
	}
}

// ReviewCompleteLine is the human sentence printed after an interactive review.
func ReviewCompleteLine(confirmed, total int) string {
	return fmt.Sprintf("Stale review complete. Confirmed: %d/%d", confirmed, total)
}
