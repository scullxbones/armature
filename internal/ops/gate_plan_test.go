package ops

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os/exec"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

type gateScript struct {
	calls    []string
	heads    []string
	headErr  error
	blob     []byte
	absent   bool
	showErr  error
	showSHA  string
	dirties  []bool
	dirtyErr error
	workerID string
	logPath  string
	workErr  error
	openErr  error
	opened   string
	runErr   error
	ran      []string
	body     []byte
	abs      string
	readErr  error
	readPath string
	recErr   error
	recID    string
	recLog   string
	evidence GateEvidence
	recorded bool
	nows     []int64
	closed   bool
	closeErr error
}

func (s *gateScript) run(profile, actions, runID, repo string) (string, string, error, bool) {
	if s.workerID == "" {
		s.workerID = "worker"
	}
	if s.logPath == "" {
		s.logPath = "worker.log"
	}
	if s.abs == "" {
		s.abs = "/abs/gate.log"
	}
	return RunGate(
		profile, "gates.json", actions, runID, repo,
		s.now, s.head, s.show, s.dirty, s.worker, s.openLog, s.runCmd, s.readLog, s.record,
	)
}

func (s *gateScript) now() int64 {
	s.calls = append(s.calls, "now")
	if len(s.nows) == 0 {
		return 10
	}
	n := s.nows[0]
	s.nows = s.nows[1:]
	return n
}

func (s *gateScript) head() (string, error) {
	s.calls = append(s.calls, "head")
	if s.headErr != nil {
		return "", s.headErr
	}
	if len(s.heads) == 0 {
		return "abc", nil
	}
	sha := s.heads[0]
	s.heads = s.heads[1:]
	return sha, nil
}

func (s *gateScript) show(sha string) ([]byte, bool, error) {
	s.calls = append(s.calls, "show")
	s.showSHA = sha
	if s.showErr != nil {
		return nil, false, s.showErr
	}
	return s.blob, s.absent, nil
}

func (s *gateScript) dirty() (bool, error) {
	s.calls = append(s.calls, "dirty")
	if s.dirtyErr != nil {
		err := s.dirtyErr
		s.dirtyErr = nil
		return false, err
	}
	if len(s.dirties) == 0 {
		return false, nil
	}
	bit := s.dirties[0]
	s.dirties = s.dirties[1:]
	return bit, nil
}

func (s *gateScript) worker() (string, string, error) {
	s.calls = append(s.calls, "worker")
	if s.workErr != nil {
		return "", "", s.workErr
	}
	return s.workerID, s.logPath, nil
}

func (s *gateScript) openLog(profile string) (string, io.WriteCloser, error) {
	s.calls = append(s.calls, "open")
	s.opened = profile
	if s.openErr != nil {
		return "", nil, s.openErr
	}
	return "rel.log", &gateCloser{script: s}, nil
}

func (s *gateScript) runCmd(command []string) error {
	s.calls = append(s.calls, "run")
	s.ran = append([]string(nil), command...)
	return s.runErr
}

func (s *gateScript) readLog(path string) ([]byte, string, error) {
	s.calls = append(s.calls, "read")
	s.readPath = path
	if s.readErr != nil {
		return nil, "", s.readErr
	}
	return s.body, s.abs, nil
}

func (s *gateScript) record(id, logPath string, ev GateEvidence) error {
	s.calls = append(s.calls, "record")
	s.recID = id
	s.recLog = logPath
	s.evidence = ev
	s.recorded = true
	return s.recErr
}

type gateCloser struct {
	script *gateScript
}

func (c *gateCloser) Write(p []byte) (int, error) { return len(p), nil }

func (c *gateCloser) Close() error {
	c.script.closed = true
	return c.script.closeErr
}

func gatesJSON(body string) []byte { return []byte(body) }

func TestRunGateRejectsProfileBeforeEffects_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	for _, profile := range []string{"", " ", "foo/bar", "../evil", "foo bar"} {
		t.Run(profile, func(t *testing.T) {
			t.Parallel()
			s := &gateScript{}
			stdout, stderr, err, skip := s.run(profile, "", "", "")
			require.EqualError(t, err, "invalid gate profile "+quote(profile)+": must match "+gateProfilePattern)
			require.False(t, skip)
			require.Empty(t, stdout)
			require.Empty(t, stderr)
			require.Empty(t, s.calls)
			require.False(t, s.closed)
		})
	}
	for _, profile := range []string{"full", "a.b", "a_b", "a-b", "A1"} {
		t.Run("valid "+profile, func(t *testing.T) {
			t.Parallel()
			s := &gateScript{headErr: errors.New("no head")}
			_, _, err, skip := s.run(profile, "", "", "")
			require.EqualError(t, err, "resolve HEAD: no head")
			require.False(t, skip)
			require.Equal(t, []string{"head"}, s.calls)
		})
	}
}

func TestRunGateLoadMessages_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	showErr := errors.New("boom")
	s := &gateScript{showErr: showErr, blob: gatesJSON(`{"full":{"command":["true"]}}`)}
	_, _, err, skip := s.run("full", "", "", "")
	require.EqualError(t, err, "load gates.json at HEAD: boom")
	require.ErrorIs(t, err, showErr)
	require.False(t, skip)
	require.Equal(t, "abc", s.showSHA)

	s = &gateScript{absent: true}
	_, _, err, _ = s.run("full", "", "", "")
	require.EqualError(t, err, "no gates configured: add a gates map to gates.json (arm gate run is opt-in)")

	s = &gateScript{blob: gatesJSON(`{}`)}
	_, _, err, _ = s.run("full", "", "", "")
	require.EqualError(t, err, "no gates configured: add a gates map to gates.json (arm gate run is opt-in)")

	s = &gateScript{blob: gatesJSON(`null`)}
	_, _, err, _ = s.run("full", "", "", "")
	require.EqualError(t, err, "no gates configured: add a gates map to gates.json (arm gate run is opt-in)")

	s = &gateScript{blob: gatesJSON(`{`)}
	_, _, err, _ = s.run("full", "", "", "")
	require.Error(t, err)
	require.Contains(t, err.Error(), "load gates.json at HEAD: parse gates.json:")

	s = &gateScript{blob: gatesJSON(`{"full":{"command":["true"]}}`)}
	_, _, err, _ = s.run("fast", "", "", "")
	require.EqualError(t, err, `gate profile "fast" is not configured`)

	s = &gateScript{blob: gatesJSON(`{"full":{"command":[]}}`)}
	_, _, err, _ = s.run("full", "", "", "")
	require.EqualError(t, err, `gate profile "full" has an empty command`)

	s = &gateScript{blob: gatesJSON(`{"full":{}}`)}
	_, _, err, _ = s.run("full", "", "", "")
	require.EqualError(t, err, `gate profile "full" has an empty command`)

	dirtyErr := errors.New("dirty")
	s = &gateScript{blob: gatesJSON(`{"full":{"command":["true"]}}`), dirtyErr: dirtyErr}
	_, _, err, _ = s.run("full", "", "", "")
	require.EqualError(t, err, "check working tree: dirty")
	require.ErrorIs(t, err, dirtyErr)

	workErr := errors.New("no worker")
	s = &gateScript{blob: gatesJSON(`{"full":{"command":["true"]}}`), workErr: workErr}
	_, _, err, _ = s.run("full", "", "", "")
	require.EqualError(t, err, "no worker")
	require.False(t, s.closed)
}

func TestRunGateRecordsThenPrints_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	s := &gateScript{
		blob:    gatesJSON(`{"full":{"command":["echo","hi"]}}`),
		body:    []byte("hello-gate\n"),
		nows:    []int64{10, 12},
		heads:   []string{"abc", "abc"},
		dirties: []bool{false, false},
	}
	stdout, stderr, err, skip := s.run("full", "false", "12", "o/r")
	require.NoError(t, err)
	require.False(t, skip)
	require.Equal(t, "gate full exit=0 log=rel.log\n", stdout)
	require.Empty(t, stderr)
	require.True(t, s.closed)
	require.Equal(t, []string{"head", "show", "dirty", "worker", "open", "now", "run", "now", "dirty", "head", "read", "record"}, s.calls)
	require.Equal(t, []string{"echo", "hi"}, s.evidence.Command)
	require.Equal(t, []string{"echo", "hi"}, s.ran)
	require.Equal(t, "rel.log", s.readPath)
	require.Equal(t, "worker", s.recID)
	require.Equal(t, "worker.log", s.recLog)
	sum := sha256.Sum256(s.body)
	require.Equal(t, hex.EncodeToString(sum[:]), s.evidence.OutputHash)
	require.Equal(t, "hello-gate\n", s.evidence.OutputHead)
	require.Empty(t, s.evidence.OutputTail)
	require.Equal(t, "/abs/gate.log", s.evidence.LogPath)
	require.Equal(t, "abc", s.evidence.HeadSHA)
	require.Equal(t, int64(10), s.evidence.Start)
	require.Equal(t, int64(12), s.evidence.End)
	require.Equal(t, 0, s.evidence.Exit)
	require.False(t, s.evidence.Uncommitted)
	require.False(t, s.evidence.CI)
	require.Empty(t, s.evidence.ActionsRunID)

	s.closeErr = errors.New("disk")
	stdout, stderr, err, skip = s.run("full", "", "", "")
	require.NoError(t, err)
	require.False(t, skip)
	require.Equal(t, "gate full exit=0 log=rel.log\n", stdout)
	require.Equal(t, "warning: close gate log: disk\n", stderr)
}

func TestRunGateUncommitted_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		dirties []bool
		heads   []string
		want    bool
	}{
		{name: "clean", dirties: []bool{false, false}, heads: []string{"abc", "abc"}, want: false},
		{name: "before", dirties: []bool{true, false}, heads: []string{"abc", "abc"}, want: true},
		{name: "after", dirties: []bool{false, true}, heads: []string{"abc", "abc"}, want: true},
		{name: "head moved", dirties: []bool{false, false}, heads: []string{"abc", "def"}, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := &gateScript{
				blob:    gatesJSON(`{"full":{"command":["true"]}}`),
				dirties: tc.dirties,
				heads:   tc.heads,
			}
			stdout, stderr, err, skip := s.run("full", "", "", "")
			require.NoError(t, err)
			require.False(t, skip)
			require.Equal(t, "gate full exit=0 log=rel.log\n", stdout)
			require.Equal(t, tc.want, s.evidence.Uncommitted)
			if tc.want {
				require.Equal(t, "warning: dirty tree — gate evidence recorded as uncommitted (not citable)\n", stderr)
			} else {
				require.Empty(t, stderr)
			}
		})
	}
}

func TestRunGateExitAndLaterErrors_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	plain := errors.New("lookup failed")
	s := &gateScript{blob: gatesJSON(`{"full":{"command":["missing"]}}`), runErr: plain, nows: []int64{3, 4}}
	stdout, stderr, err, skip := s.run("full", "", "", "")
	require.True(t, s.recorded)
	require.Equal(t, 1, s.evidence.Exit)
	require.Equal(t, "gate full exit=1 log=rel.log\n", stdout)
	require.EqualError(t, err, "gate full exited 1: lookup failed")
	require.ErrorIs(t, err, plain)
	require.True(t, skip)
	require.Empty(t, stderr)

	exitErr := exec.CommandContext(t.Context(), "sh", "-c", "exit 2").Run()
	require.Error(t, exitErr)
	s = &gateScript{blob: gatesJSON(`{"fast":{"command":["sh","-c","exit 2"]}}`), runErr: exitErr}
	stdout, _, err, skip = s.run("fast", "", "", "")
	require.Equal(t, 2, s.evidence.Exit)
	require.Equal(t, "gate fast exit=2 log=rel.log\n", stdout)
	require.EqualError(t, err, "gate fast exited 2: exit status 2")
	require.ErrorIs(t, err, exitErr)
	require.True(t, skip)

	s = &gateScript{
		blob: gatesJSON(`{"full":{"command":["true"]}}`),
		body: []byte("collected 0 items\nno tests ran\n"),
	}
	stdout, _, err, skip = s.run("full", "", "", "")
	require.True(t, s.recorded)
	require.Equal(t, 1, s.evidence.Exit)
	require.Equal(t, "gate full exit=1 log=rel.log\n", stdout)
	require.Error(t, err)
	require.Contains(t, err.Error(), "vacuous gate")
	require.True(t, skip)

	recheck := errors.New("recheck")
	second := &secondDirty{gateScript: &gateScript{blob: gatesJSON(`{"full":{"command":["true"]}}`)}, err: recheck}
	_, _, err, skip = RunGate(
		"full", "gates.json", "", "", "",
		second.now, second.head, second.show, second.dirty, second.worker,
		second.openLog, second.runCmd, second.readLog, second.record,
	)
	require.EqualError(t, err, "recheck working tree: recheck")
	require.ErrorIs(t, err, recheck)
	require.False(t, skip)
	require.False(t, second.recorded)
	require.True(t, second.closed)

	headErr := errors.New("moved")
	s = &gateScript{blob: gatesJSON(`{"full":{"command":["true"]}}`), heads: []string{"abc"}}
	late := &lateHead{gateScript: s, err: headErr}
	_, _, err, _ = RunGate(
		"full", "gates.json", "", "", "",
		late.now, late.head, late.show, late.dirty, late.worker,
		late.openLog, late.runCmd, late.readLog, late.record,
	)
	require.EqualError(t, err, "recheck HEAD: moved")
	require.False(t, late.recorded)

	readErr := errors.New("read")
	s = &gateScript{blob: gatesJSON(`{"full":{"command":["true"]}}`), readErr: readErr}
	_, _, err, _ = s.run("full", "", "", "")
	require.EqualError(t, err, "read")
	require.False(t, s.recorded)
	require.True(t, s.closed)

	openErr := errors.New("open")
	s = &gateScript{blob: gatesJSON(`{"full":{"command":["true"]}}`), openErr: openErr}
	_, _, err, _ = s.run("full", "", "", "")
	require.EqualError(t, err, "open")
	require.False(t, s.closed)

	recErr := errors.New("append")
	s = &gateScript{blob: gatesJSON(`{"full":{"command":["true"]}}`), recErr: recErr}
	_, _, err, _ = s.run("full", "", "", "")
	require.EqualError(t, err, "record gate evidence: append")
	require.ErrorIs(t, err, recErr)
	require.True(t, s.closed)
}

type secondDirty struct {
	*gateScript
	err  error
	seen int
}

func (s *secondDirty) dirty() (bool, error) {
	s.seen++
	if s.seen == 2 {
		return false, s.err
	}
	return false, nil
}

type lateHead struct {
	*gateScript
	err  error
	seen int
}

func (s *lateHead) head() (string, error) {
	s.seen++
	if s.seen == 2 {
		return "", s.err
	}
	return "abc", nil
}

func TestRunGateActionsCI_REQ_THINCMD(t *testing.T) {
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
			s := &gateScript{blob: gatesJSON(`{"full":{"command":["true"]}}`)}
			_, _, err, _ := s.run("full", tc.actions, tc.runID, tc.repo)
			require.NoError(t, err)
			require.Equal(t, tc.wantCI, s.evidence.CI)
			require.Equal(t, tc.wantID, s.evidence.ActionsRunID)
			require.Equal(t, tc.wantRepo, s.evidence.ActionsRepository)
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

	s := &gateScript{blob: gatesJSON(`{"full":{"command":["true"]}}`), body: in}
	_, _, err, _ := s.run("full", "", "", "")
	require.NoError(t, err)
	require.Equal(t, head, s.evidence.OutputHead)
	require.Equal(t, tail, s.evidence.OutputTail)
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
	in := bytes.Repeat([]byte{0x80}, gateOutputChunkSize*2+1)
	head, tail := gateOutputExcerpt(in)
	require.Empty(t, head)
	require.Empty(t, tail)
	require.NotPanics(t, func() {
		_, _ = gateOutputExcerpt(in)
	})
}

func quote(s string) string {
	return `"` + s + `"`
}
