package promotion

import (
	"errors"
	"strings"
	"testing"

	"github.com/scullxbones/armature/internal/ops"
	"github.com/stretchr/testify/require"
)

type scriptShell struct {
	loadPR          string
	loadErr         error
	violHas         bool
	violErr         error
	prep            Result
	prepGraph       Graph
	prepOpts        PlanOpts
	prepErr         error
	appendCheckErr  error
	appendPRErr     error
	promoteWrote    bool
	promoteErr      error
	reloadPresent   bool
	reloadStatus    string
	reloadErr       error
	reeval          Result
	reevalErr       error
	teardownErr     error
	teardownLiveErr error
	stderr          strings.Builder
	stdout          strings.Builder
}

func (s *scriptShell) LoadIssue() (string, error) { return s.loadPR, s.loadErr }
func (s *scriptShell) Violations() (bool, error)  { return s.violHas, s.violErr }
func (s *scriptShell) Prepare() (Result, Graph, PlanOpts, error) {
	return s.prep, s.prepGraph, s.prepOpts, s.prepErr
}
func (s *scriptShell) AppendCheck(ops.Payload) error { return s.appendCheckErr }
func (s *scriptShell) AppendPR(ops.Payload) error    { return s.appendPRErr }
func (s *scriptShell) Promote() (bool, error)        { return s.promoteWrote, s.promoteErr }
func (s *scriptShell) Reload() (bool, string, error) {
	return s.reloadPresent, s.reloadStatus, s.reloadErr
}
func (s *scriptShell) Reevaluate() (Result, error) { return s.reeval, s.reevalErr }
func (s *scriptShell) Teardown() error             { return s.teardownErr }
func (s *scriptShell) TeardownLive() error         { return s.teardownLiveErr }
func (s *scriptShell) Stderr(msg string)           { s.stderr.WriteString(msg) }
func (s *scriptShell) Stdout(msg string)           { s.stdout.WriteString(msg) }

func TestRunMergedSteps_REQ_THINCMD(t *testing.T) {
	t.Parallel()

	t.Run("missing issue", func(t *testing.T) {
		t.Parallel()
		err := RunMerged("NO", "", false, false, "", &scriptShell{})
		require.EqualError(t, err, "issue NO not found")
	})

	t.Run("violation stderr", func(t *testing.T) {
		t.Parallel()
		sh := &scriptShell{loadPR: "1", violErr: errors.New("boom")}
		err := RunMerged("T", "1", false, true, ops.StatusDone, sh)
		require.Error(t, err)
		require.Contains(t, sh.stderr.String(), "cannot verify hook log")
	})

	t.Run("promote", func(t *testing.T) {
		t.Parallel()
		sh := &scriptShell{
			loadPR:       "4",
			prep:         Result{Promote: true, AppendCheck: true, CheckPayload: ops.Payload{Result: KindPromote}},
			promoteWrote: true,
		}
		err := RunMerged("T", "4", true, true, ops.StatusDone, sh)
		require.NoError(t, err)
		require.Contains(t, sh.stdout.String(), "Marked T as merged (PR #4)")
	})

	t.Run("load error", func(t *testing.T) {
		t.Parallel()
		sh := &scriptShell{loadErr: errors.New("read")}
		err := RunMerged("T", "", true, true, ops.StatusDone, sh)
		require.EqualError(t, err, "read")
	})

	t.Run("prepare error", func(t *testing.T) {
		t.Parallel()
		sh := &scriptShell{prepErr: errors.New("prep")}
		err := RunMerged("T", "", true, true, ops.StatusDone, sh)
		require.EqualError(t, err, "prep")
	})

	t.Run("append check error", func(t *testing.T) {
		t.Parallel()
		sh := &scriptShell{
			prep:           Result{AppendCheck: true, Promote: true},
			appendCheckErr: errors.New("check"),
		}
		err := RunMerged("T", "", true, true, ops.StatusDone, sh)
		require.EqualError(t, err, "check")
	})

	t.Run("promote error", func(t *testing.T) {
		t.Parallel()
		sh := &scriptShell{prep: Result{Promote: true}, promoteErr: errors.New("promote")}
		err := RunMerged("T", "", true, true, ops.StatusDone, sh)
		require.EqualError(t, err, "promote")
	})

	t.Run("lost race reevaluate error", func(t *testing.T) {
		t.Parallel()
		sh := &scriptShell{
			prep:          Result{Promote: true},
			promoteWrote:  false,
			reloadPresent: true,
			reloadStatus:  ops.StatusDone,
			reevalErr:     errors.New("race"),
		}
		err := RunMerged("T", "", true, true, ops.StatusDone, sh)
		require.EqualError(t, err, "race")
	})

	t.Run("reload error", func(t *testing.T) {
		t.Parallel()
		sh := &scriptShell{prep: Result{Promote: true}, reloadErr: errors.New("reload")}
		err := RunMerged("T", "", true, true, ops.StatusDone, sh)
		require.EqualError(t, err, "reload")
	})

	t.Run("already merged teardown error", func(t *testing.T) {
		t.Parallel()
		sh := &scriptShell{loadPR: "4", teardownErr: errors.New("teardown")}
		err := RunMerged("T", "4", true, true, ops.StatusMerged, sh)
		require.EqualError(t, err, "teardown")
	})

	t.Run("already merged append pr error", func(t *testing.T) {
		t.Parallel()
		sh := &scriptShell{loadPR: "old", appendPRErr: errors.New("pr")}
		err := RunMerged("T", "new", true, true, ops.StatusMerged, sh)
		require.EqualError(t, err, "pr")
	})

	t.Run("live already merged teardown", func(t *testing.T) {
		t.Parallel()
		sh := &scriptShell{
			prep:            Result{Promote: true},
			reloadPresent:   true,
			reloadStatus:    ops.StatusMerged,
			teardownLiveErr: errors.New("live"),
		}
		err := RunMerged("T", "", true, true, ops.StatusDone, sh)
		require.EqualError(t, err, "live")
	})

	t.Run("live already merged line", func(t *testing.T) {
		t.Parallel()
		sh := &scriptShell{prep: Result{Promote: true}, reloadPresent: true, reloadStatus: ops.StatusMerged}
		err := RunMerged("T", "4", true, true, ops.StatusDone, sh)
		require.NoError(t, err)
		require.Contains(t, sh.stdout.String(), "already merged")
	})
}
