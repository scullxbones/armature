package materialize

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	claimpkg "github.com/scullxbones/armature/internal/claim"
	"github.com/scullxbones/armature/internal/issueid"
	"github.com/scullxbones/armature/internal/issueref"
	"github.com/scullxbones/armature/internal/oporder"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/ports"
	"github.com/scullxbones/armature/internal/traceability"
)

type Options struct {
	WriteStateFiles bool
	ExcludeWorkerID string
	OpsWorktree     string
	Ports           ports.IO
}

// result is the replay report returned by Run.
type result struct {
	IssueCount   int
	OpsProcessed int
	FullReplay   bool
	UnhandledOps []ops.Op
	Warnings     []string
}

func coverageRefs(issues map[string]*Issue) []issueref.IssueRef {
	refs := make([]issueref.IssueRef, 0, len(issues))
	for id, issue := range issues {
		refs = append(refs, issueref.IssueRef{
			ID:                      id,
			SourceLinkCount:         len(issue.SourceLinks),
			CitationAcceptanceCount: len(issue.CitationAcceptances),
			Confidence:              issue.Provenance.Confidence,
		})
	}
	return refs
}

func formatUnhandledOpsWarnings(unhandledOps []ops.Op) []string {
	if len(unhandledOps) == 0 {
		return nil
	}

	typeSet := make(map[string]bool)
	for _, op := range unhandledOps {
		typeSet[op.Type] = true
	}
	types := make([]string, 0, len(typeSet))
	for t := range typeSet {
		types = append(types, t)
	}
	slices.Sort(types)

	return []string{
		fmt.Sprintf("warning: %d op(s) with unknown types skipped: [%s]",
			len(unhandledOps), strings.Join(types, ", ")),
	}
}

func isUnknownOpTypeError(err error) bool {
	return strings.HasPrefix(err.Error(), "unknown op type: ")
}

func missingTargetReplayID(err error) (string, bool) {
	var miss missingTargetError
	if errors.As(err, &miss) {
		return miss.TargetID, true
	}
	return "", false
}

func applyOpsWithTolerance(state *State, allOps []ops.Op, toleratedMissingTargetIDs map[string]bool) ([]ops.Op, error) {
	var unhandledOps []ops.Op
	for _, op := range allOps {
		if err := state.ApplyOp(op); err != nil {
			if isUnknownOpTypeError(err) {
				unhandledOps = append(unhandledOps, op)
				continue
			}
			if missingTargetID, ok := missingTargetReplayID(err); ok {
				if toleratedMissingTargetIDs != nil && toleratedMissingTargetIDs[missingTargetID] {
					continue
				}
			}
			return unhandledOps, err
		}
	}
	return unhandledOps, nil
}

func purgeOrphanedIssues(pio ports.IO, issuesDir string, keep map[string]*Issue) error {
	issueIDs, err := pio.FS.ReadIssuesDir(issuesDir)
	if err != nil {
		return fmt.Errorf("read issues dir: %w", err)
	}
	for _, issueID := range issueIDs {
		if _, ok := keep[issueID]; ok {
			continue
		}
		if err := pio.FS.RemoveIssueJSON(issuesDir, issueID); err != nil {
			return fmt.Errorf("remove orphaned issue %s: %w", issueID, err)
		}
	}
	return nil
}

func runFullPipeline(stateDir string, allOps []ops.Op,
	byteOffsets map[string]int64, opts Options) (*State, result, error) {
	if opts.OpsWorktree != "" {
		if _, err := os.Stat(filepath.Join(opts.OpsWorktree, ".git")); err == nil {
			return runCommitIncremental(stateDir, allOps, byteOffsets, opts)
		}
	}
	return runFileConcat(stateDir, allOps, byteOffsets, opts, "")
}

func keepRecordedOffset(_, _ string, recorded int64) int64 {
	return recorded
}

func skipLogReadError(err error) bool {
	return err != nil
}

func runFileConcat(stateDir string, allOps []ops.Op,
	byteOffsets map[string]int64, opts Options, lastCommitWorktree string) (*State, result, error) {
	issuesStateDir, cp, err := prepareWriteState(opts.Ports, stateDir, opts.WriteStateFiles)
	if err != nil {
		return nil, result{}, err
	}

	fullReplay := len(cp.ByteOffsets) == 0 || cp.StateVersion != currentStateVersion
	state, err := loadOrNewState(opts.Ports, issuesStateDir, fullReplay)
	if err != nil {
		return nil, result{}, err
	}

	state.RetractDerivedPromotions()
	applyOps := allOps
	if !fullReplay && opts.OpsWorktree != "" {
		delta, deltaErr := ownedLogOps(opts.Ports, opts.OpsWorktree, cp.ByteOffsets, keepRecordedOffset)
		if deltaErr != nil {
			return nil, result{}, deltaErr
		}
		applyOps = delta
	}
	sortOpsByTimestamp(applyOps)

	unhandledOps, err := applyOpsWithTolerance(state, applyOps, nil)
	if err != nil {
		return nil, result{}, err
	}

	state.RunRollup()

	if opts.WriteStateFiles {
		offsets := byteOffsets
		if offsets == nil {
			offsets = make(map[string]int64)
		}
		newCp := checkpoint{ByteOffsets: offsets}
		if lastCommitWorktree != "" {
			head, headErr := opts.Ports.Git.Open(lastCommitWorktree).HeadSHA()
			if headErr != nil {
				return nil, result{}, fmt.Errorf("ops HEAD: %w", headErr)
			}
			newCp.LastCommitSHA = head
		}
		if err := persistReplayArtifacts(opts.Ports, stateDir, state, fullReplay, newCp); err != nil {
			return nil, result{}, err
		}
	}

	warnings := formatUnhandledOpsWarnings(unhandledOps)
	return state, result{
		IssueCount:   len(state.Issues),
		OpsProcessed: len(applyOps),
		FullReplay:   fullReplay,
		UnhandledOps: unhandledOps,
		Warnings:     warnings,
	}, nil
}

func runExcludeWorker(allOps []ops.Op, excludeWorkerID string) (*State, result, error) {
	var filteredOps []ops.Op
	toleratedMissingTargetIDs := make(map[string]bool)
	for _, op := range allOps {
		if op.WorkerID != excludeWorkerID {
			filteredOps = append(filteredOps, op)
		} else {
			toleratedMissingTargetIDs[op.TargetID] = true
		}
	}

	sortOpsByTimestamp(filteredOps)

	state := NewState()

	unhandledOps, err := applyOpsWithTolerance(state, filteredOps, toleratedMissingTargetIDs)
	if err != nil {
		return nil, result{}, err
	}

	state.RunRollup()

	warnings := formatUnhandledOpsWarnings(unhandledOps)

	return state, result{
		IssueCount:   len(state.Issues),
		OpsProcessed: len(filteredOps),
		FullReplay:   true,
		UnhandledOps: unhandledOps,
		Warnings:     warnings,
	}, nil
}

func Run(stateDir string, allOps []ops.Op, byteOffsets map[string]int64, opts Options) (*State, result, error) {
	if opts.ExcludeWorkerID != "" {
		return runExcludeWorker(allOps, opts.ExcludeWorkerID)
	}
	return runFullPipeline(stateDir, allOps, byteOffsets, opts)
}

func loadOrNewState(pio ports.IO, issuesStateDir string, fullReplay bool) (*State, error) {
	state := NewState()
	if fullReplay {
		return state, nil
	}
	loadedIssues, err := LoadAllIssues(pio, issuesStateDir)
	if err != nil {
		return nil, fmt.Errorf("load prior state: %w", err)
	}
	state.Issues = loadedIssues
	return state, nil
}

func sortOpsByTimestamp(allOps []ops.Op) {
	claimpkg.SortForReplay(allOps)
}

func ApplyOpsSorted(state *State, proposed []ops.Op) error {
	if state == nil {
		return fmt.Errorf("ApplyOpsSorted: state is nil")
	}
	state.RetractDerivedPromotions()
	ordered := append([]ops.Op(nil), proposed...)
	sortOpsByTimestamp(ordered)
	for _, op := range ordered {
		if err := state.ApplyOp(op); err != nil {
			return fmt.Errorf("%s %s: %w", op.Type, op.TargetID, err)
		}
	}
	state.RunRollup()
	return nil
}

func runCommitIncremental(stateDir string, headDiskOps []ops.Op, _ map[string]int64, opts Options) (*State, result, error) {
	_, cp, err := prepareWriteState(opts.Ports, stateDir, opts.WriteStateFiles)
	if err != nil {
		return nil, result{}, err
	}
	fullReplay := cp.LastCommitSHA == "" || cp.StateVersion != currentStateVersion
	if !fullReplay {
		located, err := oporder.LocateOps(opts.Ports.Git, oporder.LocateInput{
			OpsWorktree:       opts.OpsWorktree,
			FromCommit:        cp.LastCommitSHA,
			ExtraPublishedTip: "HEAD",
		})
		switch {
		case err != nil && oporder.IsFromCommitMissing(err):
		case err != nil:
			return nil, result{}, fmt.Errorf("locate ops: %w", err)
		default:
			return replayFromCheckpoint(stateDir, opts, cp, located, headDiskOps)
		}
	}
	located, err := oporder.LocateOps(opts.Ports.Git, oporder.LocateInput{
		OpsWorktree:       opts.OpsWorktree,
		ExtraPublishedTip: "HEAD",
	})
	if err != nil {
		return nil, result{}, fmt.Errorf("locate ops: %w", err)
	}
	return applyCommitLocated(stateDir, opts, checkpoint{}, located, true, headDiskOps)
}

func mergeCommittedWithPending(committed, pending []ops.Op) []ops.Op {
	var pendingCreates, pendingRest []ops.Op
	for _, op := range pending {
		if op.Type == ops.OpCreate {
			pendingCreates = append(pendingCreates, op)
			continue
		}
		pendingRest = append(pendingRest, op)
	}
	sortOpsByTimestamp(pendingRest)
	var committedCreates, committedRest []ops.Op
	for _, op := range committed {
		if op.Type == ops.OpCreate {
			committedCreates = append(committedCreates, op)
			continue
		}
		committedRest = append(committedRest, op)
	}
	out := make([]ops.Op, 0, len(committed)+len(pending))
	out = append(out, committedCreates...)
	out = append(out, pendingCreates...)
	out = append(out, committedRest...)
	return append(out, pendingRest...)
}

func applyCommitLocated(
	stateDir string,
	opts Options,
	cp checkpoint,
	located []oporder.LocatedOp,
	fullReplay bool,
	headDiskOps []ops.Op,
) (*State, result, error) {
	oporder.SortLocated(located)
	state, loadErr := loadOrNewState(opts.Ports, filepath.Join(stateDir, "issues"), fullReplay)
	if loadErr != nil {
		return nil, result{}, loadErr
	}
	state.RetractDerivedPromotions()
	offsetHint := cp.ByteOffsets
	if fullReplay {
		offsetHint = nil
	} else {
		var skipErr error
		located, skipErr = skipLocatedCoveredByOffsets(opts.Ports, opts.OpsWorktree, located, offsetHint)
		if skipErr != nil {
			return nil, result{}, skipErr
		}
	}
	committed := oporder.Ops(located)
	pending, pendErr := uncommittedWorktreeOps(opts.Ports, opts.OpsWorktree, offsetHint)
	if pendErr != nil {
		return nil, result{}, pendErr
	}
	newOps := mergeCommittedWithPending(committed, pending)
	unhandledOps, err := applyOpsWithTolerance(state, newOps, nil)
	if err != nil {
		return nil, result{}, err
	}
	warnUnhandled := unhandledOps
	if len(headDiskOps) > 0 {
		warnUnhandled = unhandledPresentOnHeadDisk(unhandledOps, headDiskOps)
	}
	state.RunRollup()
	head, headErr := opts.Ports.Git.Open(opts.OpsWorktree).HeadSHA()
	if headErr != nil {
		return nil, result{}, fmt.Errorf("ops HEAD: %w", headErr)
	}
	if opts.WriteStateFiles {
		offsets := diskByteOffsets(opts.Ports, opts.OpsWorktree)
		if offsets == nil {
			offsets = make(map[string]int64)
		}
		if err := persistReplayArtifacts(opts.Ports, stateDir, state, fullReplay, checkpoint{
			LastCommitSHA: head,
			ByteOffsets:   offsets,
		}); err != nil {
			return nil, result{}, err
		}
	}
	return state, result{
		IssueCount:   len(state.Issues),
		OpsProcessed: len(newOps),
		FullReplay:   fullReplay,
		UnhandledOps: unhandledOps,
		Warnings:     formatUnhandledOpsWarnings(warnUnhandled),
	}, nil
}

func prepareWriteState(pio ports.IO, stateDir string, write bool) (issuesStateDir string, cp checkpoint, err error) {
	issuesStateDir = filepath.Join(stateDir, "issues")
	if !write {
		return issuesStateDir, checkpoint{}, nil
	}
	if err := pio.FS.MkdirAll(issuesStateDir, 0755); err != nil {
		return "", checkpoint{}, fmt.Errorf("create state dir: %w", err)
	}
	cp, err = LoadCheckpoint(pio, filepath.Join(stateDir, "checkpoint.json"))
	if err != nil {
		return "", checkpoint{}, fmt.Errorf("load checkpoint: %w", err)
	}
	return issuesStateDir, cp, nil
}

func persistReplayArtifacts(pio ports.IO, stateDir string, state *State, fullReplay bool, cp checkpoint) error {
	issuesStateDir := filepath.Join(stateDir, "issues")
	index := state.BuildIndex()
	if err := WriteIndex(pio, filepath.Join(stateDir, "index.json"), index); err != nil {
		return fmt.Errorf("write index: %w", err)
	}
	for _, issue := range state.Issues {
		if err := issueid.Validate(issue.ID); err != nil {
			return fmt.Errorf("validate materialized issue ID %q: %w", issue.ID, err)
		}
		if err := WriteIssue(pio, issuesStateDir, *issue); err != nil {
			return fmt.Errorf("write issue %s: %w", issue.ID, err)
		}
	}
	if fullReplay {
		if err := purgeOrphanedIssues(pio, issuesStateDir, state.Issues); err != nil {
			return err
		}
	}
	readyPath := filepath.Join(stateDir, "ready.json")
	_ = pio.FS.WriteFile(readyPath, []byte("[]"), 0644) //nolint:errcheck
	if err := writeCheckpoint(pio, filepath.Join(stateDir, "checkpoint.json"), cp); err != nil {
		return fmt.Errorf("write checkpoint: %w", err)
	}
	cov := traceability.Compute(coverageRefs(state.Issues))
	tracePath := filepath.Join(stateDir, "traceability.json")
	_ = traceability.Write(pio, tracePath, cov) //nolint:errcheck
	return nil
}

func replayFromCheckpoint(stateDir string, opts Options, cp checkpoint, located []oporder.LocatedOp, headDiskOps []ops.Op) (*State, result, error) {
	rebuild, err := shouldRebuildFromCommittedHistory(opts.Ports, opts.OpsWorktree, cp, located)
	if err != nil {
		return nil, result{}, err
	}
	if !rebuild {
		return applyCommitLocated(stateDir, opts, cp, located, false, headDiskOps)
	}
	located, err = oporder.LocateOps(opts.Ports.Git, oporder.LocateInput{
		OpsWorktree:       opts.OpsWorktree,
		ExtraPublishedTip: "HEAD",
	})
	if err != nil {
		return nil, result{}, fmt.Errorf("locate ops: %w", err)
	}
	return applyCommitLocated(stateDir, opts, checkpoint{}, located, true, headDiskOps)
}

func unhandledPresentOnHeadDisk(unhandled, headDisk []ops.Op) []ops.Op {
	if len(unhandled) == 0 || len(headDisk) == 0 {
		return nil
	}
	remain := make(map[string]int, len(headDisk))
	for _, op := range headDisk {
		key, err := ops.MarshalOp(op)
		if err != nil {
			continue
		}
		remain[string(key)]++
	}
	var out []ops.Op
	for _, op := range unhandled {
		key, err := ops.MarshalOp(op)
		if err != nil {
			continue
		}
		k := string(key)
		if remain[k] == 0 {
			continue
		}
		remain[k]--
		out = append(out, op)
	}
	return out
}

func shouldRebuildFromCommittedHistory(pio ports.IO, worktree string, cp checkpoint, located []oporder.LocatedOp) (bool, error) {
	if worktree == "" || cp.LastCommitSHA == "" {
		return false, nil
	}
	gc := pio.Git.Open(worktree)
	pendingBeyondLast := false
	for name, off := range cp.ByteOffsets {
		if off <= 0 {
			continue
		}
		if off > int64(len(committedLogBytes(gc, cp.LastCommitSHA, name))) {
			pendingBeyondLast = true
			break
		}
	}
	if !pendingBeyondLast {
		return false, nil
	}
	if len(located) > 0 {
		return true, nil
	}
	pending, pendErr := uncommittedWorktreeOps(pio, worktree, cp.ByteOffsets)
	if pendErr != nil {
		return false, pendErr
	}
	return len(pending) > 0, nil
}

func skipLocatedCoveredByOffsets(pio ports.IO, worktree string, located []oporder.LocatedOp, offsets map[string]int64) ([]oporder.LocatedOp, error) {
	skipLeft, err := skipLeftFromOffsets(pio, worktree, located, offsets)
	if err != nil {
		return nil, err
	}
	if len(skipLeft) == 0 {
		return located, nil
	}
	out := make([]oporder.LocatedOp, 0, len(located))
	for _, loc := range located {
		if skipLeft[loc.LogFile()] > 0 {
			skipLeft[loc.LogFile()]--
			continue
		}
		out = append(out, loc)
	}
	return out, nil
}

func skipLeftFromOffsets(pio ports.IO, worktree string, located []oporder.LocatedOp, offsets map[string]int64) (map[string]int, error) {
	if len(located) == 0 || len(offsets) == 0 {
		return map[string]int{}, nil
	}
	gc := pio.Git.Open(worktree)
	head, err := gc.HeadSHA()
	if err != nil {
		return nil, fmt.Errorf("ops HEAD: %w", err)
	}
	locatedN := map[string]int{}
	for _, loc := range located {
		locatedN[loc.LogFile()]++
	}
	skipLeft := map[string]int{}
	for name, n := range locatedN {
		applied := offsets[name]
		if applied <= 0 {
			continue
		}
		skipLeft[name] = skipCountFromCommitted(committedLogBytes(gc, head, name), applied, name, n)
	}
	return skipLeft, nil
}

func skipCountFromCommitted(committed []byte, applied int64, filename string, locatedN int) int {
	if applied >= int64(len(committed)) {
		return locatedN
	}
	parsed, _ := parseOwnedLogOps(committed[applied:], filename) //nolint:errcheck
	n := locatedN - len(parsed)
	if n < 0 {
		return 0
	}
	return n
}

func parseOwnedLogOps(content []byte, filename string) ([]ops.Op, error) {
	scanner := bufio.NewScanner(bytes.NewReader(content))
	scanner.Buffer(make([]byte, 1<<20), 1<<20)
	var out []ops.Op
	for scanner.Scan() {
		raw := scanner.Bytes()
		if len(raw) == 0 {
			continue
		}
		op, err := ops.ParseLine(raw)
		if err != nil {
			continue
		}
		if filename != "" && !ops.WorkerOwnsLog(op.WorkerID, filename) {
			continue
		}
		out = append(out, op)
	}
	return out, scanner.Err()
}

func committedLogBytes(gc ports.Git, head, name string) []byte {
	for _, rel := range []string{"ops/" + name, ".armature/ops/" + name} {
		content, err := gc.ShowFileAtCommit(head, rel)
		if err == nil {
			return content
		}
	}
	return nil
}

func uncommittedWorktreeOps(pio ports.IO, worktree string, offsets map[string]int64) ([]ops.Op, error) {
	if worktree == "" {
		return nil, nil
	}
	gc := pio.Git.Open(worktree)
	head, err := gc.HeadSHA()
	if err != nil {
		return nil, fmt.Errorf("ops HEAD: %w", err)
	}
	return ownedLogOps(pio, worktree, offsets, func(dirRel, name string, recorded int64) int64 {
		committed, showErr := gc.ShowFileAtCommit(head, dirRel+"/"+name)
		if showErr != nil {
			alt, altErr := gc.ShowFileAtCommit(head, "ops/"+name)
			if altErr == nil {
				committed = alt
			}
		}
		start := int64(len(committed))
		if recorded > start {
			start = recorded
		}
		return start
	})
}

func ownedLogOps(pio ports.IO, worktree string, offsets map[string]int64, startAt func(dirRel, name string, recorded int64) int64) ([]ops.Op, error) {
	if worktree == "" {
		return nil, nil
	}
	var extra []ops.Op
	for _, dir := range worktreeOpsLogDirs(worktree) {
		entries, readErr := os.ReadDir(dir.abs)
		if readErr != nil {
			if os.IsNotExist(readErr) {
				continue
			}
			return nil, readErr
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".log") {
				continue
			}
			diskPath := filepath.Join(dir.abs, e.Name())
			start := int64(0)
			if offsets != nil {
				start = offsets[e.Name()]
			}
			start = startAt(dir.rel, e.Name(), start)
			suffix, readErr := ops.ReadLogFromOffset(pio, diskPath, start)
			if skipLogReadError(readErr) {
				continue
			}
			for _, op := range suffix {
				if !ops.WorkerOwnsLog(op.WorkerID, e.Name()) {
					continue
				}
				extra = append(extra, op)
			}
		}
	}
	return extra, nil
}

func diskByteOffsets(pio ports.IO, worktree string) map[string]int64 {
	out := make(map[string]int64)
	for _, dir := range worktreeOpsLogDirs(worktree) {
		loaded, err := ops.LoadFromDirValidated(pio, dir.abs)
		if err != nil {
			continue
		}
		for name, off := range loaded.PhysicalEOF {
			if off > out[name] {
				out[name] = off
			}
		}
	}
	return out
}

func worktreeOpsLogDirs(worktree string) []struct{ abs, rel string } {
	return []struct{ abs, rel string }{
		{filepath.Join(worktree, "ops"), "ops"},
		{filepath.Join(worktree, ".armature", "ops"), ".armature/ops"},
	}
}

func ReplayOpsTolerant(allOps []ops.Op) (state *State, skipped int, firstErr error) {
	ordered := append([]ops.Op(nil), allOps...)
	sortOpsByTimestamp(ordered)
	state = NewState()
	for _, op := range ordered {
		if err := state.ApplyOp(op); err != nil {
			skipped++
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	state.RunRollup()
	return state, skipped, firstErr
}
