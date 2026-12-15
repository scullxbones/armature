package delivery

import (
	"fmt"

	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/ops"
)

// RecordDone records a done delivery. The shell has already parsed the flags,
// resolved the worker, and replayed the issue. checkOwner, writeSnapshot, and
// appendOp are the effects, and RecordDone calls them in that order. reload is
// the replay the append predicate reads. now is sampled after the snapshot
// write succeeds, when the done op is built, so an intervening transition
// cannot sort after it. The shell's clock stays outside this package.
// body is the structured result and human is the line the shell prints,
// including its trailing newline.
func RecordDone(
	issue *materialize.Issue,
	all []ops.Op,
	issueID, base, tip, workerID, integrationDefault string,
	now func() int64,
	checkOwner func() error,
	writeSnapshot func(*ops.Payload) error,
	appendOp func(ops.Op, func() (bool, error), func() error) (bool, error),
	reload func() (*materialize.Issue, []ops.Op, error),
) (body any, human string, err error) {
	if err := refuseUnowned(issue, checkOwner); err != nil {
		return nil, "", err
	}
	payload := donePayload(issue, base, tip, integrationDefault)
	if sameDone(issue, all, issueID, payload) {
		return noopResult(issueID)
	}
	if err := writeSnapshot(&payload); err != nil {
		return nil, "", err
	}
	wrote, err := appendOp(
		doneOp(issueID, workerID, now(), payload),
		proceedWrite(reload, issueID, payload),
		recheckOwner(issue, checkOwner),
	)
	if err != nil {
		return nil, "", err
	}
	if !wrote {
		return noopResult(issueID)
	}
	return recordBody(issueID, false), fmt.Sprintf("%s → %s\n", issueID, ops.StatusDone), nil
}

func refuseUnowned(issue *materialize.Issue, checkOwner func() error) error {
	if !needsOwner(issueStatus(issue)) {
		return nil
	}
	return checkOwner()
}

func recheckOwner(issue *materialize.Issue, checkOwner func() error) func() error {
	return func() error {
		return refuseUnowned(issue, checkOwner)
	}
}

func needsOwner(status string) bool {
	return status == ops.StatusClaimed || status == ops.StatusInProgress
}

func issueStatus(issue *materialize.Issue) string {
	if issue == nil {
		return ""
	}
	return issue.Status
}

func donePayload(issue *materialize.Issue, base, tip, integrationDefault string) ops.Payload {
	payload := ops.Payload{To: ops.StatusDone, Base: base, Tip: tip}
	if issue != nil {
		payload.Outcome = issue.Outcome
		payload.Branch = issue.Branch
		payload.PR = issue.PR
		if issue.Status == ops.StatusDone {
			payload.IntegrationBranch = issue.IntegrationBranch
		}
	}
	if payload.IntegrationBranch == "" {
		payload.IntegrationBranch = integrationDefault
	}
	return payload
}

func sameDone(issue *materialize.Issue, all []ops.Op, issueID string, payload ops.Payload) bool {
	if issue == nil {
		return false
	}
	return ops.IdenticalTransition(all, issueID, issue.Status, issue.Outcome, issue.Branch, issue.PR, payload)
}

func doneOp(issueID, workerID string, now int64, payload ops.Payload) ops.Op {
	return ops.Op{
		Type:      ops.OpTransition,
		TargetID:  issueID,
		Timestamp: now,
		WorkerID:  workerID,
		Payload:   payload,
	}
}

func proceedWrite(reload func() (*materialize.Issue, []ops.Op, error), issueID string, payload ops.Payload) func() (bool, error) {
	return func() (bool, error) {
		live, all, err := reload()
		if err != nil {
			return true, nil
		}
		if sameDone(live, all, issueID, payload) {
			return false, nil
		}
		return true, nil
	}
}

const identicalNoopLine = "no-op: identical payload, nothing appended\n"

func noopResult(issueID string) (any, string, error) {
	return recordBody(issueID, true), identicalNoopLine, nil
}

func recordBody(issueID string, noop bool) any {
	if noop {
		return map[string]any{"issue": issueID, "status": ops.StatusDone, "noop": true}
	}
	return map[string]string{"issue": issueID, "status": ops.StatusDone}
}
