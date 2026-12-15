package delivery

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRecordDoneWritesDone_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	issue := &materialize.Issue{ID: "THIN-DELIV", Status: ops.StatusOpen, Outcome: "kept", Branch: "task/THIN-DELIV", PR: "4"}
	var steps []string
	var got ops.Op
	body, human, err := RecordDone(
		issue, nil, "THIN-DELIV", "base", "tip", "worker-1", "main",
		func() int64 {
			steps = append(steps, "now")
			return 42
		},
		func() error {
			steps = append(steps, "owner")
			return nil
		},
		func(payload *ops.Payload) error {
			steps = append(steps, "write")
			payload.Tip = "resolved"
			payload.Base = "resolved-base"
			return nil
		},
		func(op ops.Op, proceed func() (bool, error), after func() error) (bool, error) {
			steps = append(steps, "append")
			got = op
			write, proceedErr := proceed()
			require.NoError(t, proceedErr)
			require.True(t, write)
			require.NoError(t, after())
			return true, nil
		},
		func() (*materialize.Issue, []ops.Op, error) {
			return &materialize.Issue{Status: ops.StatusOpen}, nil, nil
		},
	)
	require.NoError(t, err)
	assert.Equal(t, []string{"write", "now", "append"}, steps)
	assert.Equal(t, "THIN-DELIV → done\n", human)
	assert.JSONEq(t, `{"issue":"THIN-DELIV","status":"done"}`, jsonText(t, body))
	assert.Equal(t, ops.Op{
		Type: ops.OpTransition, TargetID: "THIN-DELIV", Timestamp: 42, WorkerID: "worker-1",
		Payload: ops.Payload{
			To: ops.StatusDone, Base: "resolved-base", Tip: "resolved",
			Outcome: "kept", Branch: "task/THIN-DELIV", PR: "4", IntegrationBranch: "main",
		},
	}, got)
}

func TestRecordDoneOwnerGate_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	for _, status := range []string{ops.StatusClaimed, ops.StatusInProgress} {
		t.Run(status, func(t *testing.T) {
			t.Parallel()
			var calls int
			var afterCalls int
			_, _, err := RecordDone(
				&materialize.Issue{Status: status}, nil, "T", "b", "t", "w", "main", fixedNow(1),
				func() error {
					calls++
					return nil
				},
				func(*ops.Payload) error { return nil },
				func(_ ops.Op, _ func() (bool, error), after func() error) (bool, error) {
					require.Equal(t, 1, calls)
					require.NoError(t, after())
					afterCalls = calls
					return true, nil
				},
				openReload,
			)
			require.NoError(t, err)
			assert.Equal(t, 2, afterCalls)
		})
	}

	ownerErr := errors.New("NOT-CLAIM-OWNER")
	_, _, err := RecordDone(
		&materialize.Issue{Status: ops.StatusClaimed}, nil, "T", "b", "t", "w", "main", func() int64 {
			t.Fatal("clock sampled after owner refusal")
			return 0
		},
		func() error { return ownerErr },
		func(*ops.Payload) error { t.Fatal("snapshot written after owner refusal"); return nil },
		func(ops.Op, func() (bool, error), func() error) (bool, error) {
			t.Fatal("op appended after owner refusal")
			return false, nil
		},
		openReload,
	)
	assert.ErrorIs(t, err, ownerErr)

	for _, status := range []string{ops.StatusOpen, ops.StatusDone, ops.StatusBlocked, ""} {
		t.Run("skip-"+status, func(t *testing.T) {
			t.Parallel()
			issue := &materialize.Issue{Status: status, IntegrationBranch: "keep"}
			if status == "" {
				issue = nil
			}
			_, human, err := RecordDone(
				issue, nil, "T", "b", "t", "w", "main", fixedNow(1),
				func() error { t.Fatal("owner checked"); return nil },
				func(*ops.Payload) error { return nil },
				func(ops.Op, func() (bool, error), func() error) (bool, error) { return true, nil },
				openReload,
			)
			require.NoError(t, err)
			assert.Equal(t, "T → done\n", human)
		})
	}
}

func TestRecordDonePayload_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	done := &materialize.Issue{
		Status: ops.StatusDone, Outcome: "shipped", Branch: "task/T", PR: "9", IntegrationBranch: "release",
	}
	var kept ops.Payload
	_, _, err := RecordDone(done, nil, "T", "base", "tip", "w", "main", fixedNow(1),
		func() error { return nil },
		func(payload *ops.Payload) error { kept = *payload; return nil },
		func(ops.Op, func() (bool, error), func() error) (bool, error) { return true, nil },
		openReload,
	)
	require.NoError(t, err)
	assert.Equal(t, "release", kept.IntegrationBranch)
	assert.Equal(t, "shipped", kept.Outcome)
	assert.Equal(t, "task/T", kept.Branch)
	assert.Equal(t, "9", kept.PR)

	open := &materialize.Issue{Status: ops.StatusOpen, Outcome: "partial", Branch: "task/T", PR: "3", IntegrationBranch: "release"}
	_, _, err = RecordDone(open, nil, "T", "base", "tip", "w", "develop", fixedNow(1),
		func() error { return nil },
		func(payload *ops.Payload) error { kept = *payload; return nil },
		func(ops.Op, func() (bool, error), func() error) (bool, error) { return true, nil },
		openReload,
	)
	require.NoError(t, err)
	assert.Equal(t, "develop", kept.IntegrationBranch, "a not-done issue takes the configured integration branch")
	assert.Equal(t, "partial", kept.Outcome)

	empty := &materialize.Issue{Status: ops.StatusDone}
	_, _, err = RecordDone(empty, nil, "T", "base", "tip", "w", "main", fixedNow(1),
		func() error { return nil },
		func(payload *ops.Payload) error { kept = *payload; return nil },
		func(ops.Op, func() (bool, error), func() error) (bool, error) { return true, nil },
		openReload,
	)
	require.NoError(t, err)
	assert.Equal(t, "main", kept.IntegrationBranch)
}

func TestRecordDoneIdenticalNoop_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	issue, all := identicalDone("THIN-DELIV", "base", "tip", "main")
	body, human, err := RecordDone(
		issue, all, "THIN-DELIV", "base", "tip", "w", "develop", func() int64 {
			t.Fatal("clock sampled")
			return 0
		},
		func() error { t.Fatal("owner checked"); return nil },
		func(*ops.Payload) error { t.Fatal("snapshot written"); return nil },
		func(ops.Op, func() (bool, error), func() error) (bool, error) {
			t.Fatal("op appended")
			return false, nil
		},
		func() (*materialize.Issue, []ops.Op, error) {
			t.Fatal("reloaded")
			return nil, nil, nil
		},
	)
	require.NoError(t, err)
	assert.Equal(t, "no-op: identical payload, nothing appended\n", human)
	assert.JSONEq(t, `{"issue":"THIN-DELIV","noop":true,"status":"done"}`, jsonText(t, body))
}

func TestRecordDoneAppendNoopAndErrors_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	snapErr := errors.New("write delivery ref")
	_, _, err := RecordDone(
		&materialize.Issue{Status: ops.StatusOpen}, nil, "T", "b", "t", "w", "main", func() int64 {
			t.Fatal("clock sampled before snapshot success")
			return 0
		},
		func() error { return nil },
		func(*ops.Payload) error { return snapErr },
		func(ops.Op, func() (bool, error), func() error) (bool, error) {
			t.Fatal("appended after snapshot error")
			return false, nil
		},
		openReload,
	)
	assert.ErrorIs(t, err, snapErr)

	appendErr := errors.New("publish _armature")
	_, _, err = RecordDone(
		&materialize.Issue{Status: ops.StatusOpen}, nil, "T", "b", "t", "w", "main", fixedNow(1),
		func() error { return nil },
		func(*ops.Payload) error { return nil },
		func(ops.Op, func() (bool, error), func() error) (bool, error) { return false, appendErr },
		openReload,
	)
	assert.ErrorIs(t, err, appendErr)

	body, human, err := RecordDone(
		&materialize.Issue{Status: ops.StatusOpen}, nil, "T", "b", "t", "w", "main", fixedNow(1),
		func() error { return nil },
		func(*ops.Payload) error { return nil },
		func(ops.Op, func() (bool, error), func() error) (bool, error) { return false, nil },
		openReload,
	)
	require.NoError(t, err)
	assert.Equal(t, "no-op: identical payload, nothing appended\n", human)
	assert.JSONEq(t, `{"issue":"T","noop":true,"status":"done"}`, jsonText(t, body))
}

func TestRecordDoneProceed_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	issue, all := identicalDone("T", "base", "tip", "main")
	reloadErr := errors.New("read ops")

	body, _, err := recordWithReload(t, func() (*materialize.Issue, []ops.Op, error) {
		return issue, all, reloadErr
	})
	require.NoError(t, err)
	assert.JSONEq(t, `{"issue":"T","status":"done"}`, jsonText(t, body))

	body, human, err := recordWithReload(t, func() (*materialize.Issue, []ops.Op, error) {
		return issue, all, nil
	})
	require.NoError(t, err)
	assert.Equal(t, "no-op: identical payload, nothing appended\n", human)
	assert.JSONEq(t, `{"issue":"T","noop":true,"status":"done"}`, jsonText(t, body))

	body, _, err = recordWithReload(t, func() (*materialize.Issue, []ops.Op, error) {
		return nil, nil, nil
	})
	require.NoError(t, err)
	assert.JSONEq(t, `{"issue":"T","status":"done"}`, jsonText(t, body))

	changed := *issue
	changed.Status = ops.StatusOpen
	body, _, err = recordWithReload(t, func() (*materialize.Issue, []ops.Op, error) {
		return &changed, all, nil
	})
	require.NoError(t, err)
	assert.JSONEq(t, `{"issue":"T","status":"done"}`, jsonText(t, body))
}

func recordWithReload(t *testing.T, reload func() (*materialize.Issue, []ops.Op, error)) (any, string, error) {
	t.Helper()
	return RecordDone(
		&materialize.Issue{Status: ops.StatusOpen, Outcome: "shipped", Branch: "task/T", PR: "9"},
		nil, "T", "base", "tip", "w", "main", fixedNow(7),
		func() error { return nil },
		func(*ops.Payload) error { return nil },
		func(_ ops.Op, proceed func() (bool, error), _ func() error) (bool, error) {
			wrote, err := proceed()
			require.NoError(t, err)
			return wrote, nil
		},
		reload,
	)
}

func identicalDone(id, base, tip, integration string) (*materialize.Issue, []ops.Op) {
	issue := &materialize.Issue{
		ID: id, Status: ops.StatusDone, Outcome: "shipped", Branch: "task/" + id, PR: "9",
		IntegrationBranch: integration,
	}
	payload := ops.Payload{
		To: ops.StatusDone, Base: base, Tip: tip,
		Outcome: issue.Outcome, Branch: issue.Branch, PR: issue.PR, IntegrationBranch: integration,
	}
	return issue, []ops.Op{{Type: ops.OpTransition, TargetID: id, Payload: payload}}
}

func fixedNow(n int64) func() int64 {
	return func() int64 { return n }
}

func openReload() (*materialize.Issue, []ops.Op, error) {
	return &materialize.Issue{Status: ops.StatusOpen}, nil, nil
}

func jsonText(t *testing.T, body any) string {
	t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	return string(raw)
}
