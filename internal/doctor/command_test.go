package doctor

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/scullxbones/armature/internal/config"
	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/portfake"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCommandCleanReport_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	issuesDir := initIssuesDir(t)
	require.NoError(t, os.WriteFile(filepath.Join(issuesDir, "ops", "w.log"), nil, 0o644))
	now := time.Unix(1_700_000_000, 0).UTC()
	var treeCalls int
	text, rows, help, exit, skip, err := Command(
		false, false, false, false, false, false,
		now,
		issuesDir, filepath.Join(issuesDir, "state"), "", "",
		portfake.IO(),
		func() ([]string, func(string, []string) (string, []string), error) {
			treeCalls++
			return nil, nil, nil
		},
		nil, nil, nil,
	)
	require.NoError(t, err)
	assert.Equal(t, 1, treeCalls)
	assert.Nil(t, rows)
	assert.Nil(t, help)
	assert.Nil(t, exit)
	assert.False(t, skip)
	assert.Contains(t, text, "✓ D1: No git/armature divergence detected\n")
	assert.Contains(t, text, "✓ D14: No done issues under a merged parent\n")
	assert.Contains(t, text, "✓ D15: No done issues with an unmerged delivery tip\n")
	assert.NotContains(t, text, "Explanation:")

	_, rows, help, exit, skip, err = Command(
		false, false, true, false, false, true,
		now,
		issuesDir, filepath.Join(issuesDir, "state"), "", "",
		portfake.IO(),
		func() ([]string, func(string, []string) (string, []string), error) {
			return nil, nil, nil
		},
		nil, nil, nil,
	)
	require.NoError(t, err)
	assert.Nil(t, exit)
	assert.False(t, skip)
	assert.Equal(t, []string{"all doctor checks passed", checkCodesHelp}, help)
	body, mErr := json.Marshal(rows)
	require.NoError(t, mErr)
	assert.Contains(t, string(body), `"check":"D1"`)
	assert.NotContains(t, string(body), `"explanation"`)
}

func TestCommandExplainVerboseAndStrict_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	issuesDir := initIssuesDir(t)
	stateDir := filepath.Join(issuesDir, "state")
	logPath := filepath.Join(issuesDir, "ops", "worker-verbose.log")
	require.NoError(t, ops.AppendOp(portfake.IO(), logPath, ops.Op{
		Type: ops.OpNote, TargetID: "ghost-01", Timestamp: 1, WorkerID: "worker-verbose",
		Payload: ops.Payload{Msg: "orphaned note"},
	}))
	now := time.Unix(1_700_000_000, 0).UTC()
	guide := func(check string, items []string) (string, []string) {
		return "because " + check, []string{"do " + check}
	}
	tree := func() ([]string, func(string, []string) (string, []string), error) {
		return []string{"O under merged E (open)"}, guide, nil
	}

	text, _, _, exit, skip, err := Command(
		false, false, false, true, true, false,
		now, issuesDir, stateDir, "", "", portfake.IO(), tree, nil, nil, nil,
	)
	require.NoError(t, err)
	assert.True(t, skip)
	assert.Contains(t, exit.Error(), "error(s) found")
	assert.NotContains(t, exit.Error(), "--strict")
	assert.Contains(t, text, "✗ D3:")
	assert.Contains(t, text, "worker-verbose.log")
	assert.Contains(t, text, "    Explanation: because D3\n")
	assert.Contains(t, text, "    Suggested: do D3\n")
	assert.Contains(t, text, "⚠ D14: Done or open/claimed work under a merged ancestor\n")
	assert.Contains(t, text, "    - O under merged E (open)\n")
	assert.Equal(t, 1, strings.Count(text, "O under merged E (open)"))

	plain, _, _, plainExit, _, err := Command(
		false, false, false, false, false, false,
		now, issuesDir, stateDir, "", "", portfake.IO(),
		func() ([]string, func(string, []string) (string, []string), error) {
			return nil, func(string, []string) (string, []string) {
				t.Fatal("guide called without --explain")
				return "", nil
			}, nil
		},
		nil, nil, nil,
	)
	require.NoError(t, err)
	require.Error(t, plainExit)
	assert.NotContains(t, plain, "Explanation:")
	assert.NotContains(t, plain, "worker-verbose.log")
	assert.Contains(t, plain, "ghost-01")

	_, rows, help, rowExit, _, err := Command(
		false, false, false, false, true, true,
		now, issuesDir, stateDir, "", "", portfake.IO(), tree, nil, nil, nil,
	)
	require.NoError(t, err)
	require.Error(t, rowExit)
	assert.Equal(t, []string{checkCodesHelp}, help)
	body, mErr := json.Marshal(rows)
	require.NoError(t, mErr)
	assert.Contains(t, string(body), `"explanation":"because D3"`)
	assert.Contains(t, string(body), `"suggested":["do D3"]`)
	assert.Contains(t, string(body), "O under merged E (open)")
}

func TestCommandStrictPromotesWarnings_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	issuesDir := initIssuesDir(t)
	stateDir := filepath.Join(issuesDir, "state")
	require.NoError(t, ops.AppendOp(portfake.IO(), filepath.Join(issuesDir, "ops", "worker-01.log"), ops.Op{
		Type: ops.OpCreate, TargetID: "uncited-01", Timestamp: 1, WorkerID: "worker-01",
		Payload: ops.Payload{Title: "Needs a source", NodeType: "task"},
	}))
	now := time.Unix(1_700_000_000, 0).UTC()
	tree := func() ([]string, func(string, []string) (string, []string), error) {
		return nil, nil, nil
	}
	_, _, _, exit, skip, err := Command(
		false, false, false, false, false, false,
		now, issuesDir, stateDir, "", "", portfake.IO(), tree, nil, nil, nil,
	)
	require.NoError(t, err)
	assert.False(t, skip)
	assert.Nil(t, exit)

	_, _, _, exit, skip, err = Command(
		false, false, true, false, false, false,
		now, issuesDir, stateDir, "", "", portfake.IO(), tree, nil, nil, nil,
	)
	require.NoError(t, err)
	assert.True(t, skip)
	assert.EqualError(t, exit, "doctor --strict: 1 warning(s) promoted to errors")
}

func TestCommandReportErrorsStopBeforeTree_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	issuesDir := initIssuesDir(t)
	require.NoError(t, os.WriteFile(filepath.Join(issuesDir, "ops", "worker-clean.log"), []byte("not json\n"), 0o644))
	var treeCalls int
	text, rows, _, exit, skip, err := Command(
		false, false, false, false, false, false,
		time.Unix(1_700_000_000, 0).UTC(),
		issuesDir, filepath.Join(issuesDir, "state"), "", "",
		portfake.IO(),
		func() ([]string, func(string, []string) (string, []string), error) {
			treeCalls++
			return nil, nil, nil
		},
		nil, nil, nil,
	)
	require.Error(t, err)
	assert.Equal(t, 0, treeCalls)
	assert.Empty(t, text)
	assert.Nil(t, rows)
	assert.Nil(t, exit)
	assert.False(t, skip)

	issuesDir = initIssuesDir(t)
	require.NoError(t, os.WriteFile(filepath.Join(issuesDir, "ops", "w.log"), nil, 0o644))
	text, _, _, exit, _, err = Command(
		false, false, false, false, false, false,
		time.Unix(1_700_000_000, 0).UTC(),
		issuesDir, filepath.Join(issuesDir, "state"), "", "",
		portfake.IO(),
		func() ([]string, func(string, []string) (string, []string), error) {
			return nil, nil, errors.New("index broke")
		},
		nil, nil, nil,
	)
	require.EqualError(t, err, "index broke")
	assert.Nil(t, exit)
	assert.Empty(t, text)
}

func TestCommandFixDryRunApplyAndErrors_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	now := time.Unix(1_800_000_000, 0).UTC()

	t.Run("dry-run empty", func(t *testing.T) {
		t.Parallel()
		issuesDir, stateDir := fixRepo(t)
		published := false
		text, rows, _, exit, skip, err := Command(
			true, true, false, false, false, false,
			now, issuesDir, stateDir, "", "", portfake.IO(),
			boomTree(t),
			func() (string, error) { return "fixer-01", nil },
			func() error { published = true; return nil },
			func(ops.Op) error { t.Fatal("append"); return nil },
		)
		require.NoError(t, err)
		assert.False(t, published)
		assert.Nil(t, rows)
		assert.Nil(t, exit)
		assert.False(t, skip)
		assert.Equal(t, "No expired claims to fix.\n", text)
	})

	t.Run("dry-run json", func(t *testing.T) {
		t.Parallel()
		issuesDir, stateDir := fixRepo(t)
		text, _, _, exit, _, err := Command(
			true, true, false, false, false, true,
			now, issuesDir, stateDir, "", "", portfake.IO(),
			boomTree(t),
			func() (string, error) { return "fixer-01", nil },
			func() error { return nil },
			func(ops.Op) error { return nil },
		)
		require.NoError(t, err)
		assert.Nil(t, exit)
		assert.Equal(t, "null\n", text)
	})

	t.Run("apply empty publishes", func(t *testing.T) {
		t.Parallel()
		issuesDir, stateDir := fixRepo(t)
		published := false
		text, _, _, exit, _, err := Command(
			true, false, false, false, false, false,
			now, issuesDir, stateDir, "", "", portfake.IO(),
			boomTree(t),
			func() (string, error) { return "fixer-01", nil },
			func() error { published = true; return nil },
			func(ops.Op) error { t.Fatal("append"); return nil },
		)
		require.NoError(t, err)
		assert.Nil(t, exit)
		assert.True(t, published)
		assert.Equal(t, "No expired claims to fix.\n", text)
	})

	t.Run("publish error", func(t *testing.T) {
		t.Parallel()
		issuesDir, stateDir := fixRepo(t)
		text, _, _, exit, skip, err := Command(
			true, false, false, false, false, false,
			now, issuesDir, stateDir, "", "", portfake.IO(),
			boomTree(t),
			func() (string, error) { return "fixer-01", nil },
			func() error { return errors.New("push failed") },
			func(ops.Op) error { return nil },
		)
		require.EqualError(t, err, "push failed")
		assert.Nil(t, exit)
		assert.False(t, skip)
		assert.Empty(t, text)
	})

	t.Run("apply appends in order", func(t *testing.T) {
		t.Parallel()
		issuesDir, stateDir := staleClaimRepo(t, now)
		var got []ops.Op
		text, _, _, exit, _, err := Command(
			true, false, false, false, false, false,
			now, issuesDir, stateDir, "", "", portfake.IO(),
			boomTree(t),
			func() (string, error) { return "fixer-01", nil },
			func() error { t.Fatal("publish"); return nil },
			func(op ops.Op) error { got = append(got, op); return nil },
		)
		require.NoError(t, err)
		assert.Nil(t, exit)
		assert.Equal(t, "stale-claim-01: claimed + claim-expired: released stale claim, reset to open\n", text)
		require.Len(t, got, 2)
		assert.Equal(t, ops.OpTransition, got[0].Type)
		assert.Equal(t, ops.OpNote, got[1].Type)
		assert.Equal(t, "fixer-01", got[0].WorkerID)
		assert.Equal(t, now.Unix(), got[0].Timestamp)
	})

	t.Run("append error stops", func(t *testing.T) {
		t.Parallel()
		issuesDir, stateDir := staleClaimRepo(t, now)
		calls := 0
		text, _, _, exit, _, err := Command(
			true, false, false, false, false, false,
			now, issuesDir, stateDir, "", "", portfake.IO(),
			boomTree(t),
			func() (string, error) { return "fixer-01", nil },
			func() error { return nil },
			func(ops.Op) error {
				calls++
				return errors.New("append failed")
			},
		)
		require.EqualError(t, err, "append failed")
		assert.Nil(t, exit)
		assert.Equal(t, 1, calls)
		assert.Empty(t, text)
	})

	t.Run("dry-run lists without appending", func(t *testing.T) {
		t.Parallel()
		issuesDir, stateDir := staleClaimRepo(t, now)
		text, _, _, exit, _, err := Command(
			true, true, false, false, false, true,
			now, issuesDir, stateDir, "", "", portfake.IO(),
			boomTree(t),
			func() (string, error) { return "fixer-01", nil },
			func() error { t.Fatal("publish"); return nil },
			func(ops.Op) error { t.Fatal("append"); return nil },
		)
		require.NoError(t, err)
		assert.Nil(t, exit)
		assert.Contains(t, text, `"issue_id": "stale-claim-01"`)
		assert.Contains(t, text, "claim-expired")
		assert.True(t, strings.HasSuffix(text, "\n"))
	})

	t.Run("worker error", func(t *testing.T) {
		t.Parallel()
		issuesDir, stateDir := fixRepo(t)
		text, _, _, exit, skip, err := Command(
			true, true, false, false, false, false,
			now, issuesDir, stateDir, "", "", portfake.IO(),
			boomTree(t),
			func() (string, error) { return "", errors.New("worker not initialized") },
			func() error { t.Fatal("publish"); return nil },
			func(ops.Op) error { t.Fatal("append"); return nil },
		)
		require.EqualError(t, err, "worker not initialized")
		assert.Nil(t, exit)
		assert.False(t, skip)
		assert.Empty(t, text)
	})

	t.Run("unhealthy config", func(t *testing.T) {
		t.Parallel()
		issuesDir, stateDir := fixRepo(t)
		require.NoError(t, os.WriteFile(filepath.Join(issuesDir, "config.json"), []byte(`{
			"project_type": "go",
			"default_ttl": 60,
			"token_budget": -1,
			"low_stakes_push_threshold": 5,
			"hooks": []
		}`), 0o600))
		text, _, _, exit, skip, err := Command(
			true, true, false, false, false, false,
			now, issuesDir, stateDir, "", "", portfake.IO(),
			boomTree(t),
			func() (string, error) { t.Fatal("worker"); return "", nil },
			func() error { return nil },
			func(ops.Op) error { return nil },
		)
		require.NoError(t, err)
		assert.True(t, skip)
		assert.Contains(t, exit.Error(), "D10")
		assert.Contains(t, exit.Error(), "token_budget")
		assert.Empty(t, text)
	})

	t.Run("load error", func(t *testing.T) {
		t.Parallel()
		issuesDir, stateDir := fixRepo(t)
		require.NoError(t, os.WriteFile(filepath.Join(issuesDir, "ops", "bad.log"), []byte("not json\n"), 0o644))
		text, _, _, exit, skip, err := Command(
			true, false, false, false, false, false,
			now, issuesDir, stateDir, "", "", portfake.IO(),
			boomTree(t),
			func() (string, error) { t.Fatal("worker"); return "", nil },
			func() error { return nil },
			func(ops.Op) error { return nil },
		)
		require.Error(t, err)
		assert.Nil(t, exit)
		assert.False(t, skip)
		assert.Empty(t, text)
	})
}

func TestRenderFindingIcons_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	guide := func(string, []string) (string, []string) {
		return "why", []string{"arm doctor"}
	}
	ok := renderFinding(Finding{Check: "D1", Severity: SeverityOK, Message: "fine"}, false, true, guide)
	assert.Equal(t, "✓ D1: fine\n", ok)
	warn := renderFinding(Finding{
		Check: "D6", Severity: SeverityWarning, Message: "cite",
		Items: []string{"a"}, VerboseItems: []string{"file:1"},
	}, false, true, guide)
	assert.Equal(t, "⚠ D6: cite\n    Explanation: why\n    Suggested: arm doctor\n    - a\n", warn)
	verbose := renderFinding(Finding{
		Check: "D3", Severity: SeverityError, Message: "orphan",
		Items: []string{"id"}, VerboseItems: []string{"log:2"},
	}, true, false, guide)
	assert.Equal(t, "✗ D3: orphan\n    - log:2\n", verbose)
}

func TestMarshalIndent_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "null\n", marshalIndent(nil))
	assert.Equal(t, "\n", marshalIndent(make(chan int)))
	assert.Equal(t, "{\n  \"a\": 1\n}\n", marshalIndent(map[string]int{"a": 1}))
}

func TestFoldTree_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	FoldTree(nil, []string{"x"})

	unchanged := &Report{Checks: []Finding{{
		Check: "D14", Severity: SeverityWarning,
		Message: "Done work under a merged ancestor",
		Items:   []string{"T -> P"},
	}}}
	FoldTree(unchanged, nil)
	assert.Equal(t, "Done work under a merged ancestor", unchanged.Checks[0].Message)

	missing := &Report{Checks: []Finding{{Check: "D1", Severity: SeverityOK, Message: "ok"}}}
	FoldTree(missing, []string{"O under merged E (open)"})
	assert.Equal(t, "ok", missing.Checks[0].Message)

	openUnder := &Report{Checks: []Finding{{
		Check: "D14", Severity: SeverityOK,
		Message: "No done issues under a merged parent",
	}}}
	FoldTree(openUnder, []string{"b", "a", "b"})
	assert.Equal(t, SeverityWarning, openUnder.Checks[0].Severity)
	assert.Equal(t, "Done or open/claimed work under a merged ancestor", openUnder.Checks[0].Message)
	assert.Equal(t, []string{"a", "b"}, openUnder.Checks[0].Items)

	dup := &Report{Checks: []Finding{{
		Check: "D14", Severity: SeverityOK, Message: "kept until viol arrives",
		Items: []string{"a"},
	}}}
	FoldTree(dup, []string{"a"})
	assert.Equal(t, []string{"a"}, dup.Checks[0].Items)
	assert.Equal(t, "Done or open/claimed work under a merged ancestor", dup.Checks[0].Message)
}

func TestGuidance_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	expl, sug := Guidance("D4")
	assert.Equal(t, "arm reparent --issue <child-id> --parent <parent-id>", sug[0])
	assert.NotContains(t, expl, "validation codes reference")

	_, sug = Guidance("D7")
	assert.Equal(t, []string{"mv .armature/ops/<expected>.log .armature/ops/<got>.log"}, sug)
	assert.NotContains(t, sug[0], "worker-init --check")

	_, sug = Guidance("D9")
	assert.Equal(t, []string{"arm claim --issue <issue-id> --worktree <path>; or git worktree remove --force <path>"}, sug)
	_, sug = Guidance("D11")
	assert.Equal(t, []string{"arm push-ops"}, sug)
	_, sug = Guidance("D12")
	require.Len(t, sug, 1)
	assert.Contains(t, sug[0], "origin/_armature")
	_, sug = Guidance("D13")
	assert.Equal(t, []string{"arm show --issue <issue-id>"}, sug)

	for _, id := range LiveCheckIDs() {
		if id == "D14" {
			continue
		}
		text, lines := Guidance(id)
		assert.NotEmpty(t, text, id)
		assert.NotEmpty(t, lines, id)
		assert.NotContains(t, text, "validation codes reference")
	}
	text, lines := Guidance("D999")
	assert.Contains(t, text, "validation codes reference")
	assert.Equal(t, []string{"see docs/validation-codes.md"}, lines)
	_, lines = Guidance("D14")
	assert.Equal(t, []string{"see docs/validation-codes.md"}, lines)
}

func TestPreRun_REQ_THINCMD(t *testing.T) {
	t.Parallel()
	mode, ctx, stderr := PreRun(true, &config.Context{WorktreePath: "wt"}, false, true, "/repo", "/repo/.armature/ops")
	assert.Equal(t, "ok", mode)
	assert.Nil(t, ctx)
	assert.Empty(t, stderr)

	resolved := &config.Context{WorktreePath: "wt"}
	mode, ctx, stderr = PreRun(false, resolved, false, true, "/repo", "/repo/.armature/ops")
	assert.Equal(t, "layout", mode)
	assert.Same(t, resolved, ctx)
	assert.Empty(t, stderr)

	mode, ctx, _ = PreRun(false, resolved, true, false, "/repo", "/repo/.armature/ops")
	assert.Equal(t, "error", mode)
	assert.Nil(t, ctx)

	mode, _, _ = PreRun(false, &config.Context{}, false, false, "/repo", "/repo/.armature/ops")
	assert.Equal(t, "error", mode)
	mode, _, _ = PreRun(false, nil, false, false, "/repo", "/repo/.armature/ops")
	assert.Equal(t, "error", mode)

	mode, ctx, stderr = PreRun(false, nil, false, true, "/repo", "/repo/.armature/ops")
	assert.Equal(t, "legacy", mode)
	assert.Equal(t, "/repo", ctx.RepoPath)
	assert.Equal(t, "/repo/.armature", ctx.IssuesDir)
	assert.Equal(t, "/repo/.armature/state", ctx.StateDir)
	assert.Equal(t, "legacy single-branch layout detected at /repo/.armature/ops; run `arm bootstrap` to migrate to dual-branch.\n", stderr)

	mode, ctx, _ = PreRun(false, &config.Context{}, false, true, "/r", "/r/.armature/ops")
	assert.Equal(t, "legacy", mode)
	assert.Equal(t, "/r/.armature/state", ctx.StateDir)
}

func fixRepo(t *testing.T) (string, string) {
	t.Helper()
	issuesDir := initIssuesDir(t)
	require.NoError(t, os.WriteFile(filepath.Join(issuesDir, "ops", "w.log"), nil, 0o644))
	return issuesDir, filepath.Join(issuesDir, "state")
}

func staleClaimRepo(t *testing.T, now time.Time) (string, string) {
	t.Helper()
	issuesDir := initIssuesDir(t)
	stateDir := filepath.Join(issuesDir, "state")
	claimedAt := now.Add(-2 * time.Hour).Unix()
	require.NoError(t, ops.AppendOps(portfake.IO(), filepath.Join(issuesDir, "ops", "worker-01.log"), []ops.Op{
		{Type: ops.OpCreate, TargetID: "stale-claim-01", Timestamp: claimedAt, WorkerID: "worker-01",
			Payload: ops.Payload{Title: "Stale claim task", NodeType: "task"}},
		{Type: ops.OpClaim, TargetID: "stale-claim-01", Timestamp: claimedAt, WorkerID: "worker-01",
			Payload: ops.Payload{TTL: 60}},
	}))
	return issuesDir, stateDir
}

func boomTree(t *testing.T) func() ([]string, func(string, []string) (string, []string), error) {
	t.Helper()
	return func() ([]string, func(string, []string) (string, []string), error) {
		t.Fatal("tree called on fix path")
		return nil, nil, nil
	}
}
