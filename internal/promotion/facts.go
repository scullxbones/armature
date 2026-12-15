package promotion

type assessmentFact struct {
	BaseSHA string
	HeadSHA string
}

// IssueFacts is the borrowed issue snapshot Evaluate and DeriveScope read.
// Callers build it with NewIssueFacts.
type IssueFacts struct {
	id                     string
	status                 string
	children               []string
	base                   string
	tip                    string
	integrationBranch      string
	assessmentAttestations []assessmentFact
}

// NewIssueFacts copies the columns promotion reads off an issue.
// baseHeads are attestation (base, head) pairs.
func NewIssueFacts(id, status, base, tip, integration string, children []string, baseHeads [][2]string) IssueFacts {
	f := IssueFacts{
		id:                id,
		status:            status,
		base:              base,
		tip:               tip,
		integrationBranch: integration,
		children:          append([]string(nil), children...),
	}
	for _, pair := range baseHeads {
		f.assessmentAttestations = append(f.assessmentAttestations, assessmentFact{BaseSHA: pair[0], HeadSHA: pair[1]})
	}
	return f
}
