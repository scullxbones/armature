// Package promotion matches a recorded delivery on the integration branch
// (ADR 0022) and requires a matching assessment or post-delivery Release Override.
// Callers use Evaluate, CheckReady, DeriveScope, RunMerged, and the
// remediation entries (Actions, Choices, ClaimRefusal). Kind names for
// empty-diff, legacy, and not-on-target stay inside this package; callers
// read Result.Kind.
package promotion

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/scullxbones/armature/internal/delivery"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/ports"
)

const (
	KindPromote           = "promote"
	kindNotOnTarget       = "not-on-target"
	KindMissingAssessment = "missing-assessment"
	kindEmptyDiff         = "empty-diff"
	kindLegacy            = "legacy"
	KindCheckFailed       = "check-failed"
	kindNotLeaf           = "not-leaf"
	kindNotDone           = "not-done"
)

// input is the borrowed snapshot evaluate needs. PriorOps is the source of
// attestations, post-delivery overrides, and promotion-check dedup.
// Graph supplies descendant status/children for not-leaf remediations.
// Opts carries the CLI Decide predicate so MERGED-1 next_actions match doctor/claim.
type input struct {
	Issue       IssueFacts
	PriorOps    []ops.Op
	Integration string
	PR          string
	Graph       Graph
	Opts        PlanOpts
}

type Result struct {
	issueID         string
	Kind            string
	Promote         bool
	targetSHA       string
	combinedPatchID string
	matchedCommit   string
	CheckPayload    ops.Payload
	MergedPayload   ops.Payload
	AppendCheck     bool
	Recovery        string
	err             error
}

type Error struct {
	issueID string
	kind    string
	msg     string
	graph   Graph
	opts    PlanOpts
	base    string
	tip     string
}

func (e *Error) Error() string {
	if e == nil {
		return ""
	}
	return e.msg
}

// RecoveryActions returns one command per next_actions entry. Never joins
// with "; " — callers must pass the slice through to the failure envelope.
func (e *Error) RecoveryActions() []string {
	if e == nil {
		return []string{"arm doctor"}
	}
	if e.kind == kindNotLeaf {
		acts := remediationsPlan(e.issueID, e.graph, e.opts).RenderNextActions()
		if len(acts) == 0 {
			return []string{"arm doctor"}
		}
		return acts
	}
	if e.kind == KindMissingAssessment {
		return missingAssessmentActions(e.issueID, e.base, e.tip)
	}
	return []string{recoveryArgv(e.issueID, e.kind)}
}

func recoveryArgv(issueID, kind string) string {
	switch kind {
	case KindMissingAssessment:
		return "arm review record --issue " + issueID + " --assessment <assessment.json> --bundle <bundle.json>"
	case kindLegacy, kindEmptyDiff:
		return delivery.RecordArgv(issueID)
	case kindNotOnTarget:
		return "arm merged --issue " + issueID
	case kindNotLeaf:
		// Without a graph, fail closed — never self-referential arm merged.
		return "arm doctor"
	default:
		return "arm doctor"
	}
}

func evaluate(git ports.Git, in input) Result {
	id := in.Issue.id
	res := Result{issueID: id, Recovery: recoveryArgv(id, KindCheckFailed)}
	if in.Issue.status != ops.StatusDone {
		res.Kind = kindNotDone
		res.Recovery = recoveryArgv(id, kindNotDone)
		return res
	}
	if len(in.Issue.children) > 0 {
		res.Kind = kindNotLeaf
		acts := remediationsPlan(id, in.Graph, in.Opts).RenderNextActions()
		res.Recovery = firstRemediation(acts)
		res.err = &Error{
			issueID: id,
			kind:    kindNotLeaf,
			msg:     "issue " + id + " is not a leaf; parents roll up when children are merged",
			graph:   in.Graph,
			opts:    in.Opts,
		}
		return res
	}

	base, tip, integration := deliveryOf(in)
	if base == "" || tip == "" {
		res.Kind = kindLegacy
		res.Recovery = recoveryArgv(id, kindLegacy)
		res.err = &Error{issueID: id, kind: kindLegacy, msg: "done issue " + id + " has no delivery snapshot"}
		return res
	}

	target, err := git.ResolveRevision(integration)
	if err != nil {
		return refuse(res, in, target, tip, KindCheckFailed, fmt.Errorf("resolve integration branch %s: %w", integration, err))
	}
	res.targetSHA = target

	patchID, matched, kind, matchErr := matchDelivery(git, base, tip, target)
	res.combinedPatchID = patchID
	if matchErr != nil {
		return refuse(res, in, target, tip, KindCheckFailed, matchErr)
	}
	res.matchedCommit = matched

	if kind == kindEmptyDiff || kind == kindNotOnTarget {
		return refuse(res, in, target, tip, kind, &Error{issueID: id, kind: kind, msg: checkMessage(id, kind)})
	}

	if !in.Opts.SkipAssessment && !hasMatchingAssessment(in, base, tip) {
		return refuse(res, in, target, tip, KindMissingAssessment, &Error{
			issueID: id, kind: KindMissingAssessment, msg: checkMessage(id, KindMissingAssessment),
			base: base, tip: tip,
		})
	}

	res.Kind = KindPromote
	res.Promote = true
	res.Recovery = ""
	res.CheckPayload = checkPayload(target, tip, KindPromote, patchID, matched)
	res.AppendCheck = !alreadyChecked(in.PriorOps, id, target, tip, KindPromote)
	res.MergedPayload = ops.Payload{
		To:              ops.StatusMerged,
		PR:              in.PR,
		TargetSHA:       target,
		CombinedPatchID: patchID,
		MatchedCommit:   matched,
	}
	return res
}

func checkMessage(id, kind string) string {
	switch kind {
	case kindEmptyDiff:
		return "delivery range for " + id + " is empty; nothing matches"
	case kindNotOnTarget:
		return "delivery for " + id + " is not on the integration branch"
	case KindMissingAssessment:
		return "delivery for " + id + " is on the target but no matching assessment is recorded"
	default:
		return "promotion check for " + id + " failed"
	}
}

func refuse(res Result, in input, target, tip, kind string, err error) Result {
	res.Kind = kind
	res.err = err
	res.Recovery = recoveryArgv(in.Issue.id, kind)
	return failCheck(res, in, target, tip, kind)
}

func failCheck(res Result, in input, target, tip, kind string) Result {
	res.CheckPayload = checkPayload(target, tip, kind, res.combinedPatchID, res.matchedCommit)
	res.AppendCheck = target != "" && tip != "" && !alreadyChecked(in.PriorOps, in.Issue.id, target, tip, kind)
	return res
}

func checkPayload(target, tip, result, patchID, matched string) ops.Payload {
	return ops.Payload{
		TargetSHA:       target,
		Tip:             tip,
		Result:          result,
		CombinedPatchID: patchID,
		MatchedCommit:   matched,
	}
}

func deliveryOf(in input) (base, tip, integration string) {
	base = in.Issue.base
	tip = in.Issue.tip
	integration = strings.TrimSpace(in.Integration)
	if integration == "" {
		integration = strings.TrimSpace(in.Issue.integrationBranch)
	}
	if integration == "" {
		integration = "main"
	}
	if base != "" && tip != "" {
		return base, tip, integration
	}
	last, ok := ops.LastTransitionPayload(in.PriorOps, in.Issue.id)
	if !ok || last.To != ops.StatusDone {
		return base, tip, integration
	}
	if base == "" {
		base = last.Base
	}
	if tip == "" {
		tip = last.Tip
	}
	if strings.TrimSpace(in.Integration) == "" && last.IntegrationBranch != "" {
		integration = last.IntegrationBranch
	}
	return base, tip, integration
}

func matchDelivery(git ports.Git, base, tip, target string) (patchID, matched, kind string, err error) {
	if base == tip {
		return "", "", kindEmptyDiff, nil
	}
	paths, err := git.DiffNameOnlyTwoDot(base, tip)
	if err != nil {
		return "", "", KindCheckFailed, err
	}
	diff, err := git.DiffTwoDot(base, tip)
	if err != nil {
		return "", "", KindCheckFailed, err
	}
	if len(paths) == 0 || strings.TrimSpace(diff) == "" {
		return "", "", kindEmptyDiff, nil
	}
	patchID, err = git.StablePatchID(diff)
	if err != nil {
		return "", "", KindCheckFailed, err
	}

	commits, err := git.FirstParentAfter(base, target)
	if err != nil {
		return patchID, "", KindCheckFailed, err
	}
	skipTreeOnly := containsRename(git, base, tip)
	for _, sha := range commits {
		ok, matchErr := qualifies(git, sha, tip, diff, patchID, paths, skipTreeOnly)
		if matchErr != nil {
			return patchID, "", KindCheckFailed, matchErr
		}
		if ok {
			return patchID, sha, KindPromote, nil
		}
	}
	return patchID, "", kindNotOnTarget, nil
}

// containsRename is the ADR 0022 rename exception: git -M rename detection
// (including content-modifying renames). Mixed add/delete of dissimilar
// blobs must still use tree matching.
func containsRename(git ports.Git, base, tip string) bool {
	entries, err := git.DiffNameStatusRange(base, tip)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Status, "R") {
			return true
		}
	}
	return false
}

func qualifies(git ports.Git, sha, tip, deliveryDiff, deliveryPatchID string, paths []string, skipTreeOnly bool) (bool, error) {
	isAnc, err := git.IsAncestor(tip, sha)
	if err != nil {
		return false, err
	}
	if isAnc {
		return true, nil
	}

	commitDiff, err := git.CommitDiff(sha)
	if err != nil {
		return false, err
	}
	commitPatchID, err := git.StablePatchID(commitDiff)
	if err != nil {
		return false, err
	}
	if deliveryPatchID != "" && deliveryPatchID == commitPatchID {
		if commitDiff == deliveryDiff {
			return true, nil
		}
		eq, treeErr := treeEqual(git, sha, tip, paths)
		if treeErr != nil {
			return false, treeErr
		}
		if eq {
			return true, nil
		}
	}
	if skipTreeOnly {
		return false, nil
	}
	return treeEqual(git, sha, tip, paths)
}

func treeEqual(git ports.Git, sha, tip string, paths []string) (bool, error) {
	if len(paths) == 0 {
		return false, nil
	}
	for _, p := range paths {
		modeC, oidC, err := git.TreeEntry(sha, p)
		if err != nil {
			return false, err
		}
		modeT, oidT, err := git.TreeEntry(tip, p)
		if err != nil {
			return false, err
		}
		if modeC != modeT || oidC != oidT {
			return false, nil
		}
	}
	return true, nil
}

func hasMatchingAssessment(in input, base, tip string) bool {
	for _, att := range in.Issue.assessmentAttestations {
		if att.BaseSHA == base && att.HeadSHA == tip {
			return true
		}
	}
	ordered := append([]ops.Op(nil), in.PriorOps...)
	slices.SortStableFunc(ordered, func(a, b ops.Op) int {
		if n := cmp.Compare(a.Timestamp, b.Timestamp); n != 0 {
			return n
		}
		return cmp.Compare(assessmentReplayKey(a), assessmentReplayKey(b))
	})
	deliverySeen := false
	for _, op := range ordered {
		if op.TargetID != in.Issue.id {
			continue
		}
		switch op.Type {
		case ops.OpAssessmentAttested:
			var att struct {
				BaseSHA string `json:"base_sha"`
				HeadSHA string `json:"head_sha"`
			}
			if err := json.Unmarshal(op.Payload.Assessment, &att); err != nil {
				continue
			}
			if att.BaseSHA == base && att.HeadSHA == tip {
				return true
			}
		case ops.OpTransition:
			if op.Payload.To == ops.StatusDone && op.Payload.Base == base && op.Payload.Tip == tip {
				deliverySeen = true
			}
		case ops.OpDAGTransition:
			if !deliverySeen {
				continue
			}
			if op.Payload.SkippedValidateGate &&
				op.Payload.To == "verified" &&
				strings.TrimSpace(op.Payload.Rationale) != "" &&
				op.Payload.Base == base &&
				op.Payload.Tip == tip {
				return true
			}
		}
	}
	return false
}

func assessmentReplayKey(op ops.Op) int {
	switch op.Type {
	case ops.OpCreate:
		return 0
	case ops.OpTransition:
		return 1
	case ops.OpNoteDelete:
		return 3
	default:
		return 2
	}
}

func alreadyChecked(prior []ops.Op, issueID, targetSHA, tip, result string) bool {
	for _, op := range prior {
		if op.Type != ops.OpPromotionCheck || op.TargetID != issueID {
			continue
		}
		if op.Payload.TargetSHA == targetSHA && op.Payload.Tip == tip && op.Payload.Result == result {
			return true
		}
	}
	return false
}
