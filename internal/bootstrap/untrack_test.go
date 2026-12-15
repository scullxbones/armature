package bootstrap

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

type memIndex struct {
	tracked         map[string]bool
	staged          []string
	reads           int
	second          []string
	useSecond       bool
	readErrAt       int
	removeErr       map[string]error
	noStageOnRemove bool
	commitErr       error
	restoreErr      error
	commits         []string
	restores        [][]string
	removes         []string
	trackedAt       []string
}

func newMem() *memIndex {
	return &memIndex{tracked: map[string]bool{}, removeErr: map[string]error{}}
}

func (m *memIndex) IsTracked(path string) bool {
	m.trackedAt = append(m.trackedAt, path)
	return m.tracked[path]
}

func (m *memIndex) StagedPaths() ([]string, error) {
	m.reads++
	if m.readErrAt == m.reads {
		return nil, errors.New("staged read failed")
	}
	if m.useSecond && m.reads > 1 {
		return append([]string(nil), m.second...), nil
	}
	return append([]string(nil), m.staged...), nil
}

func (m *memIndex) RemoveFromIndex(path string) error {
	m.removes = append(m.removes, path)
	if err := m.removeErr[path]; err != nil {
		return err
	}
	delete(m.tracked, path)
	if !m.noStageOnRemove {
		m.staged = append(m.staged, path)
	}
	return nil
}

func (m *memIndex) CommitIndexNoVerify(message string) error {
	m.commits = append(m.commits, message)
	return m.commitErr
}

func (m *memIndex) RestoreIndexFromHEAD(paths []string) error {
	m.restores = append(m.restores, append([]string(nil), paths...))
	return m.restoreErr
}

func TestUntrackLocalOnlyNoop_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	idx := newMem()
	require.NoError(t, UntrackLocalOnly(idx, ""))
	require.Empty(t, idx.commits)
	require.Empty(t, idx.removes)
	require.Equal(t, 1, idx.reads)
	require.Equal(t, []string{"gates", "review", "hooks/*.sh.template"}, idx.trackedAt)
}

func TestUntrackLocalOnlyLeavesUnrelatedStageAlone_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	idx := newMem()
	idx.staged = []string{"extra.txt"}
	require.NoError(t, UntrackLocalOnly(idx, ""))
	require.Empty(t, idx.commits)
	require.Empty(t, idx.removes)
	require.Equal(t, 1, idx.reads)
}

func TestUntrackLocalOnlyRefusesMixedStage_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	idx := newMem()
	idx.tracked["gates"] = true
	idx.staged = []string{"gates", "gates/a", "gates-x", "review", "review/a", "hooks/a.sh.template", "hooks/a.sh", "hooks/a.sh.template.bak"}
	err := UntrackLocalOnly(idx, "")
	require.EqualError(t, err, "refusing to untrack local-only ops paths: unrelated staged changes in the ops worktree "+
		"would be swept into the cleanup commit: gates-x, hooks/a.sh, hooks/a.sh.template.bak")
	require.Empty(t, idx.commits)
	require.Empty(t, idx.removes)
	require.Empty(t, idx.restores)
}

func TestUntrackLocalOnlyRefusesPendingWithUnrelated_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	idx := newMem()
	idx.staged = []string{"notes.txt", "gates/full-1.log"}
	err := UntrackLocalOnly(idx, "")
	require.EqualError(t, err, "refusing to untrack local-only ops paths: unrelated staged changes in the ops worktree "+
		"would be swept into the cleanup commit: notes.txt")
	require.Empty(t, idx.commits)
}

func TestUntrackLocalOnlyRefusesPrefixedSidecar_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	idx := newMem()
	idx.tracked[".armature/review"] = true
	idx.staged = []string{"kept.txt"}
	err := UntrackLocalOnly(idx, ".armature/")
	require.EqualError(t, err, "refusing to untrack local-only ops paths: unrelated staged changes in the ops worktree "+
		"would be swept into the cleanup commit: kept.txt")
	require.Equal(t, []string{".armature/gates", ".armature/review"}, idx.trackedAt)
}

func TestUntrackLocalOnlyCommitsTrackedSidecar_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	idx := newMem()
	idx.tracked["review"] = true
	require.NoError(t, UntrackLocalOnly(idx, ""))
	require.Equal(t, []string{"review"}, idx.removes)
	require.Equal(t, []string{untrackCommitMessage}, idx.commits)
	require.Empty(t, idx.restores)
	require.Equal(t, 2, idx.reads)
}

func TestUntrackLocalOnlyCommitsOnlyTheThirdSidecar_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	idx := newMem()
	idx.tracked["ops/hooks/*.sh.template"] = true
	require.NoError(t, UntrackLocalOnly(idx, "ops/"))
	require.Equal(t, []string{"ops/hooks/*.sh.template"}, idx.removes)
	require.Equal(t, []string{untrackCommitMessage}, idx.commits)
}

func TestUntrackLocalOnlyCommitsPendingWithoutRemove_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	idx := newMem()
	idx.staged = []string{"gates/full-1.log", "review/note.json"}
	idx.commitErr = errors.New("commit broke")
	idx.useSecond = true
	idx.second = []string{"second-read"}
	err := UntrackLocalOnly(idx, "")
	require.EqualError(t, err, "commit local-only untracking: commit broke")
	require.Empty(t, idx.removes)
	require.Equal(t, 1, idx.reads)
	require.Equal(t, [][]string{{"gates/full-1.log", "review/note.json"}}, idx.restores)
}

func TestUntrackLocalOnlySkipsCommitWhenRemovalStagesNothing_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	idx := newMem()
	idx.tracked["gates"] = true
	idx.noStageOnRemove = true
	require.NoError(t, UntrackLocalOnly(idx, ""))
	require.Equal(t, []string{"gates"}, idx.removes)
	require.Empty(t, idx.commits)
}

func TestUntrackLocalOnlyRestoresPendingWhenRemoveFails_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	idx := newMem()
	idx.tracked["gates"] = true
	idx.tracked["review"] = true
	idx.staged = []string{"gates/already"}
	idx.removeErr["review"] = errors.New("rm failed")
	err := UntrackLocalOnly(idx, "")
	require.EqualError(t, err, "untrack sidecar review: rm failed")
	require.Equal(t, []string{"gates", "review"}, idx.removes)
	require.Empty(t, idx.commits)
	require.Equal(t, [][]string{{"gates/already"}}, idx.restores)
}

func TestUntrackLocalOnlyReportsRestoreFailure_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	idx := newMem()
	idx.tracked["gates"] = true
	idx.commitErr = errors.New("commit broke")
	idx.restoreErr = errors.New("restore broke")
	err := UntrackLocalOnly(idx, "")
	require.EqualError(t, err, "commit local-only untracking: commit broke (also restore staged removals: restore broke)")
	require.Equal(t, [][]string{{"gates"}}, idx.restores)
}

func TestUntrackLocalOnlyRestoresWhenSecondStageReadFails_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	idx := newMem()
	idx.tracked["gates"] = true
	idx.staged = []string{"gates/already"}
	idx.readErrAt = 2
	idx.restoreErr = errors.New("restore broke")
	err := UntrackLocalOnly(idx, "")
	require.EqualError(t, err, "inspect ops index after untracking sidecars: staged read failed (also restore staged removals: restore broke)")
	require.Empty(t, idx.commits)
	require.Equal(t, [][]string{{"gates/already"}}, idx.restores)
}

func TestUntrackLocalOnlyReportsFirstStageRead_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	idx := newMem()
	idx.tracked["gates"] = true
	idx.readErrAt = 1
	err := UntrackLocalOnly(idx, "")
	require.EqualError(t, err, "inspect ops index before untracking sidecars: staged read failed")
	require.Empty(t, idx.removes)
	require.Empty(t, idx.commits)
	require.Empty(t, idx.restores)
}
