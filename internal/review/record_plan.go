package review

import (
	"fmt"

	"github.com/scullxbones/armature/internal/attestation"
)

const (
	recordStatusDuplicate = "duplicate"
	recordStatusRecorded  = "recorded"
)

// Recorded is the outcome of arm review record. Append is set when the shell
// must write an assessment-attested op. Line is the human sentence. When Line
// is empty the shell prints the structured row (Status, BundleID, Rating).
type Recorded struct {
	Append   *attestation.AssessmentAttestation
	Line     string
	Status   string
	BundleID string
	Rating   string
}

// PlanRecord decides whether an assessment is recorded or a duplicate, and the
// text the shell prints. It does not read the clock, git, or the filesystem.
// The shell loads the issue and documents, calls PlanRecord once, appends when
// Append is set, then prints. A later change to a gate or activity log cannot
// turn that completed record into an error.
func PlanRecord(input RecordInput, existing []attestation.AssessmentAttestation, structured bool) (Recorded, error) {
	if input.Issue == nil {
		return Recorded{}, fmt.Errorf("issue %q not found", input.IssueID)
	}
	result, err := RecordWithDuplicateCheck(input, existing)
	if err != nil {
		return Recorded{}, err
	}
	return recordOutcome(result.IsDuplicate, result.Attestation, structured), nil
}

func recordOutcome(duplicate bool, att *attestation.AssessmentAttestation, structured bool) Recorded {
	bundleID := att.BundleID
	rating := att.Rating.String()
	if structured && duplicate {
		return Recorded{Status: recordStatusDuplicate, BundleID: bundleID}
	}
	if structured {
		return Recorded{Append: att, Status: recordStatusRecorded, BundleID: bundleID, Rating: rating}
	}
	if duplicate {
		return Recorded{Line: fmt.Sprintf("Assessment for bundle %s already recorded (idempotent)\n", bundleID)}
	}
	return Recorded{
		Append: att,
		Line:   fmt.Sprintf("Assessment for bundle %s recorded with rating %s\n", bundleID, rating),
	}
}
