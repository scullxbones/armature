package ops

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

func TestPlanGateRunRejectsProfileBeforeLoad_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	for _, profile := range []string{"", " ", "foo/bar", "../evil", "foo bar"} {
		t.Run(profile, func(t *testing.T) {
			t.Parallel()
			facts := GateRunFacts{Profile: profile, GatesFile: "gates.json", HeadResolved: true, HeadSHA: "abc"}
			plan := PlanGateRun(facts)
			require.EqualError(t, plan.Err, "invalid gate profile "+quote(profile)+": must match "+gateProfilePattern)
			require.False(t, plan.SkipFailure)
			require.Zero(t, effectCount(plan))
			require.Empty(t, plan.Stdout)
		})
	}
	for _, profile := range []string{"full", "a.b", "a_b", "a-b", "A1"} {
		t.Run(profile, func(t *testing.T) {
			t.Parallel()
			plan := PlanGateRun(GateRunFacts{Profile: profile})
			require.True(t, plan.ResolveHead)
			require.NoError(t, plan.Err)
			require.Equal(t, 1, effectCount(plan))
		})
	}
}

func TestPlanGateRunStepsInOrder_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	facts := GateRunFacts{Profile: "full", GatesFile: "gates.json", Profiles: map[string][]string{"full": {"echo", "hi"}}}
	plan := PlanGateRun(facts)
	require.True(t, plan.ResolveHead)
	require.Equal(t, 1, effectCount(plan))

	facts.HeadResolved = true
	facts.HeadSHA = "abc"
	plan = PlanGateRun(facts)
	require.True(t, plan.LoadBlob)
	require.Equal(t, 1, effectCount(plan))

	facts.LoadAttempted = true
	plan = PlanGateRun(facts)
	require.True(t, plan.CheckDirty)
	require.Equal(t, 1, effectCount(plan))

	facts.DirtyChecked = true
	plan = PlanGateRun(facts)
	require.True(t, plan.ResolveWorker)
	require.Equal(t, 1, effectCount(plan))

	facts.WorkerResolved = true
	plan = PlanGateRun(facts)
	require.True(t, plan.CreateLog)
	require.Equal(t, 1, effectCount(plan))

	facts.LogCreated = true
	plan = PlanGateRun(facts)
	require.True(t, plan.Run)
	require.Equal(t, 1, effectCount(plan))
	require.Equal(t, []string{"echo", "hi"}, plan.Command)
	plan.Command[0] = "mutated"
	require.Equal(t, []string{"echo", "hi"}, facts.Profiles["full"])

	facts.Ran = true
	plan = PlanGateRun(facts)
	require.True(t, plan.RecheckDirty)
	require.Equal(t, 1, effectCount(plan))

	facts.DirtyRechecked = true
	plan = PlanGateRun(facts)
	require.True(t, plan.RecheckHead)
	require.Equal(t, 1, effectCount(plan))

	facts.HeadRechecked = true
	facts.AfterHEAD = "abc"
	plan = PlanGateRun(facts)
	require.True(t, plan.ReadLog)
	require.Equal(t, 1, effectCount(plan))

	facts.LogRead = true
	facts.LogBytes = []byte("out")
	facts.AbsLog = "/abs/gate.log"
	facts.Start = 10
	facts.End = 12
	plan = PlanGateRun(facts)
	require.True(t, plan.Record)
	require.Equal(t, 1, effectCount(plan))
	require.Empty(t, plan.Stdout)
	require.Equal(t, []string{"echo", "hi"}, plan.Evidence.Command)
	plan.Evidence.Command[0] = "mutated"
	require.Equal(t, "echo", facts.Profiles["full"][0])
}

func TestPlanGateRunProfileMessages_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	base := GateRunFacts{Profile: "full", GatesFile: "gates.json", HeadResolved: true, HeadSHA: "abc", LoadAttempted: true}

	loadErr := errors.New("boom")
	broken := base
	broken.LoadErr = loadErr
	broken.Profiles = map[string][]string{"full": {"true"}}
	plan := PlanGateRun(broken)
	require.EqualError(t, plan.Err, "load gates.json at HEAD: boom")
	require.ErrorIs(t, plan.Err, loadErr)
	require.Zero(t, effectCount(plan))

	absent := base
	absent.Profiles = map[string][]string{}
	plan = PlanGateRun(absent)
	require.EqualError(t, plan.Err, "no gates configured: add a gates map to gates.json (arm gate run is opt-in)")

	nilMap := base
	plan = PlanGateRun(nilMap)
	require.EqualError(t, plan.Err, "no gates configured: add a gates map to gates.json (arm gate run is opt-in)")

	unknown := base
	unknown.Profile = "fast"
	unknown.Profiles = map[string][]string{"full": {"true"}}
	plan = PlanGateRun(unknown)
	require.EqualError(t, plan.Err, `gate profile "fast" is not configured`)

	empty := base
	empty.Profiles = map[string][]string{"full": {}}
	plan = PlanGateRun(empty)
	require.EqualError(t, plan.Err, `gate profile "full" has an empty command`)

	nilCmd := base
	nilCmd.Profiles = map[string][]string{"full": nil}
	plan = PlanGateRun(nilCmd)
	require.EqualError(t, plan.Err, `gate profile "full" has an empty command`)
}

func TestPlanGateRunEvidenceAndFinish_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	facts := observed("full")
	facts.LogBytes = []byte("hello-gate\n")
	plan := PlanGateRun(facts)
	require.True(t, plan.Record)
	sum := sha256.Sum256(facts.LogBytes)
	ev := plan.Evidence
	require.Equal(t, "full", ev.Profile)
	require.Equal(t, []string{"echo", "hi"}, ev.Command)
	require.Equal(t, "abc", ev.HeadSHA)
	require.Equal(t, int64(10), ev.Start)
	require.Equal(t, int64(12), ev.End)
	require.Equal(t, 0, ev.Exit)
	require.False(t, ev.Uncommitted)
	require.False(t, ev.CI)
	require.Empty(t, ev.ActionsRunID)
	require.Empty(t, ev.ActionsRepository)
	require.Equal(t, hex.EncodeToString(sum[:]), ev.OutputHash)
	require.Equal(t, "hello-gate\n", ev.OutputHead)
	require.Empty(t, ev.OutputTail)
	require.Equal(t, "/abs/gate.log", ev.LogPath)

	facts.Recorded = true
	done := PlanGateRun(facts)
	require.Equal(t, "gate full exit=0 log=rel.log\n", done.Stdout)
	require.Empty(t, done.Stderr)
	require.NoError(t, done.Err)
	require.False(t, done.SkipFailure)
	require.Zero(t, effectCount(done))
}

func TestPlanGateRunUncommitted_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		before  bool
		after   bool
		head    string
		want    bool
		warning bool
	}{
		{name: "clean", head: "abc", want: false},
		{name: "before", before: true, head: "abc", want: true, warning: true},
		{name: "after", after: true, head: "abc", want: true, warning: true},
		{name: "head moved", head: "def", want: true, warning: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			facts := observed("full")
			facts.BeforeDirty = tc.before
			facts.AfterDirty = tc.after
			facts.AfterHEAD = tc.head
			plan := PlanGateRun(facts)
			require.Equal(t, tc.want, plan.Evidence.Uncommitted)
			facts.Recorded = true
			done := PlanGateRun(facts)
			if tc.warning {
				require.Equal(t, "warning: dirty tree — gate evidence recorded as uncommitted (not citable)\n", done.Stderr)
			} else {
				require.Empty(t, done.Stderr)
			}
			require.Equal(t, "gate full exit=0 log=rel.log\n", done.Stdout)
		})
	}
}

func TestPlanGateRunExitCode_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	plain := errors.New("lookup failed")
	facts := observed("full")
	facts.RunErr = plain
	facts.Recorded = true
	plan := PlanGateRun(facts)
	require.Equal(t, "gate full exit=1 log=rel.log\n", plan.Stdout)
	require.EqualError(t, plan.Err, "gate full exited 1: lookup failed")
	require.ErrorIs(t, plan.Err, plain)
	require.True(t, plan.SkipFailure)

	exitErr := exec.CommandContext(t.Context(), "sh", "-c", "exit 2").Run()
	require.Error(t, exitErr)
	facts.RunErr = exitErr
	plan = PlanGateRun(facts)
	require.Equal(t, "gate full exit=2 log=rel.log\n", plan.Stdout)
	require.EqualError(t, plan.Err, "gate full exited 2: exit status 2")
	require.ErrorIs(t, plan.Err, exitErr)
	require.True(t, plan.SkipFailure)

	record := observed("fast")
	record.RunErr = exitErr
	ev := PlanGateRun(record).Evidence
	require.Equal(t, 2, ev.Exit)
}

func TestPlanGateRunActionsCI_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		actions  string
		runID    string
		repo     string
		wantCI   bool
		wantID   string
		wantRepo string
	}{
		{name: "unset"},
		{name: "not exactly true", actions: "true ", runID: "12", repo: "o/r"},
		{name: "false with ids", actions: "false", runID: "12", repo: "o/r"},
		{name: "missing run", actions: "true", repo: "o/r"},
		{name: "missing repo", actions: "true", runID: "12"},
		{name: "blank run", actions: "true", runID: "  \t", repo: "o/r"},
		{name: "internal space", actions: "true", runID: "1 2", repo: "o/r"},
		{name: "internal tab in repo", actions: "true", runID: "12", repo: "o\tr"},
		{name: "internal newline", actions: "true", runID: "1\n2", repo: "o/r"},
		{name: "trimmed", actions: "true", runID: "  12 \n", repo: "\to/r  ", wantCI: true, wantID: "12", wantRepo: "o/r"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			facts := observed("full")
			facts.GitHubActions = tc.actions
			facts.ActionsRunID = tc.runID
			facts.ActionsRepository = tc.repo
			ev := PlanGateRun(facts).Evidence
			require.Equal(t, tc.wantCI, ev.CI)
			require.Equal(t, tc.wantID, ev.ActionsRunID)
			require.Equal(t, tc.wantRepo, ev.ActionsRepository)
		})
	}
}

func TestGateOutputExcerptFitsExactlyTwoChunks_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	in := bytes.Repeat([]byte("x"), gateOutputChunkSize*2)
	head, tail := gateOutputExcerpt(in)
	require.Equal(t, string(in), head)
	require.Empty(t, tail)

	short := []byte("hello")
	head, tail = gateOutputExcerpt(short)
	require.Equal(t, "hello", head)
	require.Empty(t, tail)

	emptyHead, emptyTail := gateOutputExcerpt(nil)
	require.Empty(t, emptyHead)
	require.Empty(t, emptyTail)
}

func TestGateOutputExcerptSplitsLongASCII_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	in := bytes.Repeat([]byte("x"), gateOutputChunkSize*2+1)
	head, tail := gateOutputExcerpt(in)
	require.Equal(t, strings.Repeat("x", gateOutputChunkSize), head)
	require.Equal(t, strings.Repeat("x", gateOutputChunkSize), tail)

	facts := observed("full")
	facts.LogBytes = in
	ev := PlanGateRun(facts).Evidence
	require.Equal(t, head, ev.OutputHead)
	require.Equal(t, tail, ev.OutputTail)
}

func TestGateOutputExcerptWalksUTF8Boundaries_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	prefix := append(bytes.Repeat([]byte("a"), gateOutputChunkSize-1), []byte("世")...)
	suffix := append([]byte("世"), bytes.Repeat([]byte("c"), gateOutputChunkSize-1)...)
	in := append(append(prefix, bytes.Repeat([]byte("b"), 8)...), suffix...)
	require.Greater(t, len(in), gateOutputChunkSize*2)

	head, tail := gateOutputExcerpt(in)
	require.True(t, utf8.ValidString(head))
	require.True(t, utf8.ValidString(tail))
	require.Equal(t, strings.Repeat("a", gateOutputChunkSize-1), head)
	require.Equal(t, strings.Repeat("c", gateOutputChunkSize-1), tail)
}

func TestGateOutputExcerptContinuationWalk_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	// A continuation byte at index 0 forces the head walk to stop at 0.
	// A tail region of continuation bytes forces the tail walk to the end.
	in := bytes.Repeat([]byte{0x80}, gateOutputChunkSize*2+1)
	head, tail := gateOutputExcerpt(in)
	require.Empty(t, head)
	require.Empty(t, tail)
	require.NotPanics(t, func() {
		_, _ = gateOutputExcerpt(in)
	})
}

func observed(profile string) GateRunFacts {
	return GateRunFacts{
		Profile:        profile,
		GatesFile:      "gates.json",
		HeadResolved:   true,
		HeadSHA:        "abc",
		LoadAttempted:  true,
		Profiles:       map[string][]string{profile: {"echo", "hi"}},
		DirtyChecked:   true,
		WorkerResolved: true,
		LogCreated:     true,
		Ran:            true,
		Start:          10,
		End:            12,
		DirtyRechecked: true,
		HeadRechecked:  true,
		AfterHEAD:      "abc",
		LogRead:        true,
		LogBytes:       []byte("out"),
		AbsLog:         "/abs/gate.log",
		LogFilePath:    "rel.log",
	}
}

func effectCount(plan GateRunPlan) int {
	n := 0
	if plan.ResolveHead {
		n++
	}
	if plan.LoadBlob {
		n++
	}
	if plan.CheckDirty {
		n++
	}
	if plan.ResolveWorker {
		n++
	}
	if plan.CreateLog {
		n++
	}
	if plan.Run {
		n++
	}
	if plan.RecheckDirty {
		n++
	}
	if plan.RecheckHead {
		n++
	}
	if plan.ReadLog {
		n++
	}
	if plan.Record {
		n++
	}
	return n
}

func quote(s string) string {
	return `"` + s + `"`
}
