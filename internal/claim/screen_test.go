package claim

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const screenSentinel = ".armature-default-worktree"

type screenIn struct {
	TTL              int
	TTLFlagSet       bool
	ConfigDefaultTTL int
	WorktreeFlag     string
	DefaultSentinel  string
	IssueFlag        string
	From             string
	Args             []string
}

type screenOut struct {
	TTL          int
	IssueID      string
	WorktreeFlag string
	Canonical    bool
}

func errHas(t *testing.T, err error, sub string) {
	t.Helper()
	require.Error(t, err)
	assert.Contains(t, err.Error(), sub)
}

func TestScreenInvocation_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		in      screenIn
		want    screenOut
		wantErr string
	}{
		{
			name: "unset ttl takes positive config default",
			in:   screenIn{TTL: 60, ConfigDefaultTTL: 90, WorktreeFlag: screenSentinel, DefaultSentinel: screenSentinel, IssueFlag: "T1"},
			want: screenOut{TTL: 90, IssueID: "T1", WorktreeFlag: screenSentinel, Canonical: true},
		},
		{
			name: "explicit ttl ignores config",
			in:   screenIn{TTL: 30, TTLFlagSet: true, ConfigDefaultTTL: 90, WorktreeFlag: screenSentinel, DefaultSentinel: screenSentinel, IssueFlag: "T1"},
			want: screenOut{TTL: 30, IssueID: "T1", WorktreeFlag: screenSentinel, Canonical: true},
		},
		{
			name: "nonpositive config keeps flag default",
			in:   screenIn{TTL: 60, ConfigDefaultTTL: 0, WorktreeFlag: screenSentinel, DefaultSentinel: screenSentinel, IssueFlag: "T1"},
			want: screenOut{TTL: 60, IssueID: "T1", WorktreeFlag: screenSentinel, Canonical: true},
		},
		{
			name: "negative config keeps flag default",
			in:   screenIn{TTL: 60, ConfigDefaultTTL: -1, WorktreeFlag: screenSentinel, DefaultSentinel: screenSentinel, IssueFlag: "T1"},
			want: screenOut{TTL: 60, IssueID: "T1", WorktreeFlag: screenSentinel, Canonical: true},
		},
		{
			name:    "zero ttl",
			in:      screenIn{TTL: 0, TTLFlagSet: true, WorktreeFlag: screenSentinel, DefaultSentinel: screenSentinel, IssueFlag: "T1"},
			wantErr: "must be > 0 minutes",
		},
		{
			name:    "missing worktree",
			in:      screenIn{TTL: 60, IssueFlag: "THIN-CLAIM-WT"},
			wantErr: "--worktree is required",
		},
		{
			name:    "from without explicit destination",
			in:      screenIn{TTL: 60, WorktreeFlag: screenSentinel, DefaultSentinel: screenSentinel, IssueFlag: "THIN-ARGS", From: "/parent"},
			wantErr: "--from requires an explicit --worktree",
		},
		{
			name: "explicit destination allows from",
			in:   screenIn{TTL: 60, WorktreeFlag: "/dest", DefaultSentinel: screenSentinel, IssueFlag: "THIN-ARGS", From: "/parent"},
			want: screenOut{TTL: 60, IssueID: "THIN-ARGS", WorktreeFlag: "/dest", Canonical: false},
		},
		{
			name:    "extra arg beside explicit worktree and issue flag",
			in:      screenIn{TTL: 60, WorktreeFlag: "/dest", DefaultSentinel: screenSentinel, IssueFlag: "THIN-ARGS", Args: []string{"extra-one"}},
			wantErr: "accepts at most 1 arg(s), received 2",
		},
		{
			name: "positional issue with explicit worktree ignores a second positional",
			in:   screenIn{TTL: 60, WorktreeFlag: "/dest", DefaultSentinel: screenSentinel, Args: []string{"THIN-ARGS", "extra"}},
			want: screenOut{TTL: 60, IssueID: "THIN-ARGS", WorktreeFlag: "/dest", Canonical: false},
		},
		{
			name: "spaced worktree value after issue flag",
			in:   screenIn{TTL: 60, WorktreeFlag: screenSentinel, DefaultSentinel: screenSentinel, IssueFlag: "T1", Args: []string{"/dest"}},
			want: screenOut{TTL: 60, IssueID: "T1", WorktreeFlag: "/dest", Canonical: false},
		},
		{
			name: "spaced issue then worktree",
			in:   screenIn{TTL: 60, WorktreeFlag: screenSentinel, DefaultSentinel: screenSentinel, Args: []string{"T1", "/dest"}},
			want: screenOut{TTL: 60, IssueID: "T1", WorktreeFlag: "/dest", Canonical: false},
		},
		{
			name: "bare sentinel worktree keeps canonical and takes positional issue",
			in:   screenIn{TTL: 60, WorktreeFlag: screenSentinel, DefaultSentinel: screenSentinel, Args: []string{"T1"}},
			want: screenOut{TTL: 60, IssueID: "T1", WorktreeFlag: screenSentinel, Canonical: true},
		},
		{
			name:    "missing issue",
			in:      screenIn{TTL: 60, WorktreeFlag: screenSentinel, DefaultSentinel: screenSentinel},
			wantErr: "issue ID is required",
		},
		{
			name: "one positional is not an extra arg when the worktree is explicit",
			in:   screenIn{TTL: 60, WorktreeFlag: "/dest", DefaultSentinel: screenSentinel, Args: []string{"T1"}},
			want: screenOut{TTL: 60, IssueID: "T1", WorktreeFlag: "/dest", Canonical: false},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ttl, issue, worktree, canonical, err := ScreenInvocation(
				tt.in.TTL, tt.in.TTLFlagSet, tt.in.ConfigDefaultTTL,
				tt.in.WorktreeFlag, tt.in.DefaultSentinel, tt.in.IssueFlag, tt.in.From, tt.in.Args,
			)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want.TTL, ttl)
			assert.Equal(t, tt.want.IssueID, issue)
			assert.Equal(t, tt.want.WorktreeFlag, worktree)
			assert.Equal(t, tt.want.Canonical, canonical)
		})
	}
}

func TestRequireIssueAndInferred_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	require.NoError(t, RequireIssue("T1", true))
	require.EqualError(t, RequireIssue("THIN-MISSING", false), "issue THIN-MISSING not found")
	require.NoError(t, RejectInferred("T1", "verified"))
	require.NoError(t, RejectInferred("T1", ""))
	err := RejectInferred("T1", "inferred")
	require.EqualError(t, err, "cannot claim T1: node has confidence=inferred — wait for a human to confirm it")
}

func TestRequireBranchMapping_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	require.NoError(t, RequireBranchMapping("task", "task/THIN-EPIC"))
	require.EqualError(t, RequireBranchMapping("epic", ""), `cannot create worktree for issue type "epic": no branch mapping`)
	require.EqualError(t, RequireBranchMapping("note", ""), `cannot create worktree for issue type "note": no branch mapping`)
}

func TestFromAlignment_REQ_LNGHZN_S9_T1(t *testing.T) {
	t.Parallel()
	require.NoError(t, RejectFromTipMismatch("task/T", "", "aaa", false))
	require.NoError(t, RejectFromTipMismatch("task/T", "aaa", "aaa", true))
	require.EqualError(t, RejectFromTipMismatch("task/T", "old", "new", true),
		"existing branch task/T tip old does not match --from tip new; use a new issue branch or align it manually")
	require.NoError(t, RejectFromParentMismatch("task/T", "", "main", false))
	require.NoError(t, RejectFromParentMismatch("task/T", "main", "main", true))
	require.EqualError(t, RejectFromParentMismatch("task/T", "story", "main", true),
		"existing branch task/T parent story does not match --from branch main")
	require.NoError(t, RejectDetachedFrom("/wt", "feature"))
	errHas(t, RejectDetachedFrom("/wt", ""), "must be on a branch")
	errHas(t, RejectDetachedFrom("/wt", "HEAD"), "must be on a branch")
	require.EqualError(t, RejectUnregisteredFrom("/foreign"), "--from path /foreign is not an existing worktree of this repository")
}

func TestRejectOccupiedDestination_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	require.EqualError(t, RejectOccupiedDestination(true, true, "/already"), "new worktree path /already must not exist")
	require.NoError(t, RejectOccupiedDestination(true, false, "/fresh"))
	require.NoError(t, RejectOccupiedDestination(false, true, "/canonical"))
	require.NoError(t, RejectOccupiedDestination(false, false, "/canonical"))
}

func TestRejectUnregisteredWorktree(t *testing.T) {
	t.Parallel()
	require.NoError(t, RejectUnregisteredWorktree(false, false, "/missing"))
	require.NoError(t, RejectUnregisteredWorktree(true, true, "/ours"))
	errHas(t, RejectUnregisteredWorktree(true, false, "/other"), "not registered to this repository")
}

func TestDecideExistingBinding_REQ_369(t *testing.T) {
	t.Parallel()
	require.NoError(t, DecideExistingBinding("/wt", "task-02", "task/task-02", "", "", false, false))
	errHas(t, DecideExistingBinding("/wt", "task-02", "task/task-02", "task-01", "ref: refs/heads/task/task-01", true, true), "already bound to task-01")
	require.NoError(t, DecideExistingBinding("/wt", "task-02", "task/task-02", "task-02", "ref: refs/heads/task/task-02", true, true))
	require.NoError(t, DecideExistingBinding("/wt", "task-02", "task/task-02", "", "", true, false))
	require.NoError(t, DecideExistingBinding("/wt", "task-02", "task/task-02", "task-02", "0123456789abcdef", true, true))

	err := DecideExistingBinding("/wt", "task-02", "task/task-02", "", "0123456789abcdef", true, true)
	errHas(t, err, "detached HEAD")
	errHas(t, err, "task/task-02")

	err = DecideExistingBinding("/wt", "task-02", "task/task-02", "", "ref: refs/heads/other", true, true)
	errHas(t, err, "on branch \"other\"")
	errHas(t, err, "expected \"task/task-02\"")
	assert.NotContains(t, err.Error(), "merged")
}

func TestReportRaceLoss(t *testing.T) {
	t.Parallel()
	human, reason, same := ReportRaceLoss("T1", "worker-a", "worker-b")
	assert.False(t, same)
	assert.Equal(t, "lost_claim_race", reason)
	assert.Equal(t, "Claim lost for T1 (claimed by worker-b)\n", human)

	human, _, same = ReportRaceLoss("T1", "worker-a", "worker-a")
	assert.True(t, same)
	assert.Contains(t, human, "same worker ID, worker-a")
	assert.NotContains(t, human, "claimed by worker-a)")
}

func TestParentAdvanceTarget(t *testing.T) {
	t.Parallel()
	id, ok := ParentAdvanceTarget("story-01", "open", true)
	require.True(t, ok)
	assert.Equal(t, "story-01", id)
	_, ok = ParentAdvanceTarget("", "open", true)
	assert.False(t, ok)
	_, ok = ParentAdvanceTarget("story-01", "open", false)
	assert.False(t, ok)
	_, ok = ParentAdvanceTarget("story-01", "in_progress", true)
	assert.False(t, ok)
	_, ok = ParentAdvanceTarget("story-01", "claimed", true)
	assert.False(t, ok)
}

func TestRebindExisting_REQ_GIT234_MIN(t *testing.T) {
	t.Parallel()
	assert.True(t, RebindExisting(true, "already_at_dest"))
	assert.True(t, RebindExisting(true, "fresh"))
	assert.False(t, RebindExisting(true, "adopt"))
	assert.False(t, RebindExisting(true, "refuse"))
	assert.False(t, RebindExisting(true, ""))
	assert.False(t, RebindExisting(false, "already_at_dest"))
	assert.False(t, RebindExisting(false, "fresh"))
}

func TestClassifyFailure_REQ_LNGHZN_S6_T2(t *testing.T) {
	t.Parallel()
	usage := []string{
		"issue ID is required (via --issue flag or positional argument)",
		"issue ID \"../x\" must not contain path separators",
		"--worktree is required",
		"--from requires an explicit --worktree <new-path> destination",
		"accepts at most 2 arg(s), received 3",
		"ttl 0 is out of range (must be > 0 minutes)",
		"ttl 9 is out of range (must not overflow claim TTL seconds)",
	}
	for _, msg := range usage {
		code, next, publish := ClassifyFailure(msg, false)
		assert.Equal(t, "USAGE", code, msg)
		assert.Equal(t, []string{"arm claim --help"}, next, msg)
		assert.False(t, publish, msg)
	}

	code, next, _ := ClassifyFailure("issue THIN-MISSING not found", false)
	assert.Equal(t, "CLAIM-1", code)
	assert.Equal(t, []string{"arm ready", "arm list"}, next)

	_, next, _ = ClassifyFailure("issue task-01 not found after claim", false)
	assert.Equal(t, []string{"arm doctor", "arm show"}, next)

	_, next, _ = ClassifyFailure("cannot claim T: scope overlap — use --force to override", false)
	assert.Equal(t, []string{"arm claim --force --worktree"}, next)

	_, fromNext, _ := ClassifyFailure("--from path /x is not an existing worktree of this repository", false)
	assert.Equal(t, []string{"arm claim --worktree <new-path> --from <existing-branch-attached-worktree>"}, fromNext)
	_, detachedNext, _ := ClassifyFailure("--from worktree /x must be on a branch", false)
	assert.Equal(t, fromNext, detachedNext)

	_, next, _ = ClassifyFailure("cannot claim T: node has confidence=inferred — wait", false)
	assert.Equal(t, []string{"arm confirm <node-id>"}, next)

	code, _, publish := ClassifyFailure("publish _armature class=rejected", true)
	assert.True(t, publish)
	assert.Empty(t, code)

	code, next, publish = ClassifyFailure("add worktree: path missing", false)
	assert.False(t, publish)
	assert.Equal(t, "CLAIM-1", code)
	assert.Equal(t, []string{"arm doctor", "arm show"}, next)

	// A publish flag does not override an earlier usage rule.
	code, _, publish = ClassifyFailure("--worktree is required", true)
	assert.Equal(t, "USAGE", code)
	assert.False(t, publish)
}

func TestClassifyFailure_IssueIDMustNotBothHalves(t *testing.T) {
	t.Parallel()
	code, next, _ := ClassifyFailure("issue ID is fine", false)
	assert.Equal(t, []string{"arm doctor", "arm show"}, next)
	_, next, _ = ClassifyFailure("value must not be empty", false)
	assert.Equal(t, []string{"arm doctor", "arm show"}, next)
	_, next, _ = ClassifyFailure("record not found", false)
	assert.Equal(t, []string{"arm doctor", "arm show"}, next)
	_, next, _ = ClassifyFailure("--from worktree /x is detached", false)
	assert.Equal(t, []string{"arm doctor", "arm show"}, next)
	_, next, _ = ClassifyFailure("worktree must be on a branch someday", false)
	assert.Equal(t, []string{"arm doctor", "arm show"}, next)
	assert.False(t, strings.Contains(code, "USAGE"))
}

func TestManagedWorktreeExcludePattern_REQ_LNGHZN_S5(t *testing.T) {
	t.Parallel()
	assert.Equal(t, ".worktrees/", ManagedWorktreeExcludePattern)
}
