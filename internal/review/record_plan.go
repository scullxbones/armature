package review

import (
	"fmt"
	"strings"

	"github.com/scullxbones/armature/internal/attestation"
)

const (
	recordStatusDuplicate = "duplicate"
	recordStatusRecorded  = "recorded"
)

// RecordFacts is the state the arm review record shell has already loaded.
// Zero observation fields mean that load has not happened yet. The shell
// records each observation, calls PlanRecord, and performs the one effect
// the plan names.
type RecordFacts struct {
	IssueID        string
	AssessmentPath string
	BundleArg      string
	Structured     bool

	// BundleStatDone is set after the shell stats a JSON-looking bundle argument.
	// BundleMissing is that stat's failure.
	BundleStatDone bool
	BundleMissing  bool

	AssessmentRead  bool
	AssessmentBytes []byte
	AssessmentErr   error

	BundleRead    bool
	BundleBytes   []byte
	BundleReadErr error

	SnapshotLoaded bool
	IssueFound     bool
	Issue          IssueData
	Attestations   []attestation.AssessmentAttestation

	// Appended is set after the assessment-attested op is on the log.
	// Recorded is the attestation from that decision. The next plan prints it
	// and does not read gate or activity logs again.
	Appended bool
	Recorded *attestation.AssessmentAttestation
}

// RecordPlan is the next effect for arm review record. At most one action
// flag is set. When none are set, the shell prints Plain or the structured
// row (Status, BundleID, Rating) and returns Err.
type RecordPlan struct {
	StatBundle     bool
	ReadAssessment bool
	ReadBundle     bool
	LoadSnapshot   bool
	Append         bool
	Attestation    *attestation.AssessmentAttestation
	Plain          string
	Status         string
	BundleID       string
	Rating         string
	Err            error
}

// PlanRecord decides the next arm review record effect from facts the shell
// has loaded. It does not read the clock, git, or the filesystem.
func PlanRecord(f RecordFacts) RecordPlan {
	if f.Appended {
		return recordOutcome(false, f.Recorded, f.Structured)
	}
	if plan, stop := planRecordFlags(f); stop {
		return plan
	}
	if plan, stop := planRecordAssessment(f); stop {
		return plan
	}
	if plan, stop := planRecordBundle(f); stop {
		return plan
	}
	if plan, stop := planRecordIssue(f); stop {
		return plan
	}
	return planRecordDecision(f)
}

func planRecordFlags(f RecordFacts) (RecordPlan, bool) {
	if f.IssueID == "" {
		return RecordPlan{Err: fmt.Errorf("--issue is required")}, true
	}
	if f.AssessmentPath == "" {
		return RecordPlan{Err: fmt.Errorf("--assessment is required")}, true
	}
	if !bundleArgLooksLikeJSON(f.BundleArg) {
		return RecordPlan{}, false
	}
	if !f.BundleStatDone {
		return RecordPlan{StatBundle: true}, true
	}
	if f.BundleMissing {
		return RecordPlan{Err: fmt.Errorf("--bundle expects a file path, not JSON content")}, true
	}
	return RecordPlan{}, false
}

func bundleArgLooksLikeJSON(value string) bool {
	trimmed := strings.TrimSpace(value)
	return strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")
}

func planRecordAssessment(f RecordFacts) (RecordPlan, bool) {
	if !f.AssessmentRead {
		return RecordPlan{ReadAssessment: true}, true
	}
	if f.AssessmentErr != nil {
		return RecordPlan{Err: f.AssessmentErr}, true
	}
	if _, err := decodedAssessment(f); err != nil {
		return RecordPlan{Err: err}, true
	}
	return RecordPlan{}, false
}

func planRecordBundle(f RecordFacts) (RecordPlan, bool) {
	if f.BundleArg == "" {
		return RecordPlan{}, false
	}
	if !f.BundleRead {
		return RecordPlan{ReadBundle: true}, true
	}
	if f.BundleReadErr != nil {
		return RecordPlan{Err: f.BundleReadErr}, true
	}
	if _, err := decodedBundle(f); err != nil {
		return RecordPlan{Err: err}, true
	}
	return RecordPlan{}, false
}

func planRecordIssue(f RecordFacts) (RecordPlan, bool) {
	if !f.SnapshotLoaded {
		return RecordPlan{LoadSnapshot: true}, true
	}
	if !f.IssueFound {
		return RecordPlan{Err: fmt.Errorf("issue %q not found", f.IssueID)}, true
	}
	return RecordPlan{}, false
}

func planRecordDecision(f RecordFacts) RecordPlan {
	assessment, err := decodedAssessment(f)
	if err != nil {
		return RecordPlan{Err: err}
	}
	bundle, err := decodedBundle(f)
	if err != nil {
		return RecordPlan{Err: err}
	}
	result, err := RecordWithDuplicateCheck(RecordInput{
		Assessment: &assessment,
		Bundle:     bundle,
		Issue:      &f.Issue,
		IssueID:    f.IssueID,
	}, f.Attestations)
	if err != nil {
		return RecordPlan{Err: err}
	}
	if result.IsDuplicate {
		return recordOutcome(true, result.Attestation, f.Structured)
	}
	return RecordPlan{Append: true, Attestation: result.Attestation}
}

func decodedAssessment(f RecordFacts) (ConformanceAssessment, error) {
	assessment, err := DecodeConformanceAssessment(f.AssessmentBytes)
	if err != nil {
		return ConformanceAssessment{}, fmt.Errorf("parse assessment JSON: %w", err)
	}
	return assessment, nil
}

func decodedBundle(f RecordFacts) (*ReviewBundle, error) {
	if f.BundleArg == "" {
		return nil, nil
	}
	bundle, err := DecodeReviewBundle(f.BundleBytes)
	if err != nil {
		return nil, fmt.Errorf("parse bundle JSON: %w", err)
	}
	return &bundle, nil
}

func recordOutcome(duplicate bool, att *attestation.AssessmentAttestation, structured bool) RecordPlan {
	bundleID := att.BundleID
	rating := att.Rating.String()
	if structured && duplicate {
		return RecordPlan{Status: recordStatusDuplicate, BundleID: bundleID}
	}
	if structured {
		return RecordPlan{Status: recordStatusRecorded, BundleID: bundleID, Rating: rating}
	}
	if duplicate {
		return RecordPlan{Plain: fmt.Sprintf("Assessment for bundle %s already recorded (idempotent)\n", bundleID)}
	}
	return RecordPlan{Plain: fmt.Sprintf("Assessment for bundle %s recorded with rating %s\n", bundleID, rating)}
}
