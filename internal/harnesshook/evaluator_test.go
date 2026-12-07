package harnesshook

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/scullxbones/armature/internal/harnesspolicy"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEvaluatorBlocksOutOfScopeEdit(t *testing.T) {
	t.Parallel()
	evaluator := newEvaluator(evaluatorConfig{
		policy: harnesspolicy.IssuePolicy{Scope: []string{"internal/orchestrate/"}},
	})

	decision, err := evaluator.Evaluate(context.Background(), Event{
		Kind:  EventPreToolUse,
		Tool:  "Edit",
		Paths: []string{"cmd/armature/main.go"},
	})

	require.NoError(t, err)
	require.Equal(t, decisionBlock, decision.Action)
	assert.Contains(t, decision.Message, "outside task scope")
}

func TestEvaluatorAllowsInScopeEdit(t *testing.T) {
	t.Parallel()
	evaluator := newEvaluator(evaluatorConfig{
		policy: harnesspolicy.IssuePolicy{Scope: []string{"internal/orchestrate/"}},
	})

	decision, err := evaluator.Evaluate(context.Background(), Event{
		Kind:  EventPreToolUse,
		Tool:  "Edit",
		Paths: []string{"internal/orchestrate/engine.go"},
	})

	require.NoError(t, err)
	require.Equal(t, decisionAllow, decision.Action)
}

func TestEvaluatorBlocksGitCommit(t *testing.T) {
	t.Parallel()
	evaluator := newEvaluator(evaluatorConfig{
		policy: harnesspolicy.IssuePolicy{Scope: []string{"internal/orchestrate/"}},
	})

	decision, err := evaluator.Evaluate(context.Background(), Event{
		Kind:    EventPreToolUse,
		Tool:    "Bash",
		Command: "git commit -m 'agent commit'",
	})

	require.NoError(t, err)
	require.Equal(t, decisionBlock, decision.Action)
	assert.Contains(t, decision.Message, "Armature owns commits")
}

func TestEvaluatorBlocksGitCommitWithGlobalOptions(t *testing.T) {
	t.Parallel()
	evaluator := newEvaluator(evaluatorConfig{
		policy: harnesspolicy.IssuePolicy{Scope: []string{"internal/orchestrate/"}},
	})

	for _, cmd := range []string{
		"git -C /repo commit -m 'msg'",
		"git -c user.name=x commit -m 'msg'",
		"git --no-pager commit -m 'msg'",
		"sh -c 'git commit -m msg'",
		"bash -c \"git commit -m msg\"",
		"/usr/bin/git commit -m msg",
		"sh -c 'echo ok; git commit -m msg'",
		"sh -c 'echo ok && git commit -m msg'",
		"bash -c 'git status | git commit -m msg'",
	} {
		t.Run(cmd, func(t *testing.T) {
			t.Parallel()
			decision, err := evaluator.Evaluate(context.Background(), Event{
				Kind:    EventPreToolUse,
				Tool:    "Bash",
				Command: cmd,
			})
			require.NoError(t, err)
			require.Equal(t, decisionBlock, decision.Action, "should block: %s", cmd)
			assert.Contains(t, decision.Message, "Armature owns commits")
		})
	}
}

func TestSplitShellCommands(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		in       string
		parts    []string
		complete bool
	}{
		{name: "escaped quotes stay one part", in: `echo \"hello\"`, parts: []string{`echo \"hello\"`}, complete: true},
		{name: "escaped semicolon is not a separator", in: `echo a\;b`, parts: []string{`echo a\;b`}, complete: true},
		{name: "escaped semicolon before git stays one part", in: `echo a\; git commit -m m`, parts: []string{`echo a\; git commit -m m`}, complete: true},
		{name: "real semicolon still splits", in: `echo \"x\"; git commit -m m`, parts: []string{`echo \"x\"`, "git commit -m m"}, complete: true},
		{name: "line continuation joins", in: "git \\\ncommit -m m", parts: []string{"git  commit -m m"}, complete: true},
		{name: "trailing backslash is incomplete", in: `echo \`, parts: []string{`echo \`}, complete: false},
		{name: "unterminated quote is incomplete", in: "echo 'unterminated", parts: []string{"echo 'unterminated"}, complete: false},
		{name: "and-and splits", in: "echo a && echo b", parts: []string{"echo a", "echo b"}, complete: true},
		{name: "or-or splits", in: "echo a || echo b", parts: []string{"echo a", "echo b"}, complete: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			parts, complete := splitShellCommands(tc.in)
			require.Equal(t, tc.parts, parts)
			require.Equal(t, tc.complete, complete)
		})
	}
}

func TestEvaluatorAllowsEscapedQuotes(t *testing.T) {
	t.Parallel()
	evaluator := newEvaluator(evaluatorConfig{
		policy: harnesspolicy.IssuePolicy{Scope: []string{"internal/orchestrate/"}},
	})
	for _, cmd := range []string{
		`echo \"hello\"`,
		`echo "a\\"`,
		`echo "say \"hi\""`,
		`printf 'it'\''s'`,
		`echo a\;b`,
		`echo a\; git commit -m m`,
		`echo ok && echo done`,
		`echo ok || echo done`,
	} {
		t.Run(cmd, func(t *testing.T) {
			t.Parallel()
			decision, err := evaluator.Evaluate(context.Background(), Event{
				Kind:    EventPreToolUse,
				Tool:    "Bash",
				Command: cmd,
			})
			require.NoError(t, err)
			require.Equal(t, decisionAllow, decision.Action, "should allow: %s", cmd)
		})
	}
}

func TestEvaluatorBlocksCommitAfterEscapedQuote(t *testing.T) {
	t.Parallel()
	evaluator := newEvaluator(evaluatorConfig{
		policy: harnesspolicy.IssuePolicy{Scope: []string{"internal/orchestrate/"}},
	})
	for _, cmd := range []string{
		`echo \"x\"; git commit -m m`,
		`sh -c "echo \"ok\"; git commit -m m"`,
		"echo 'unterminated",
		"git \\\ncommit -m m",
		`echo \`,
		`echo ok && git commit -m m`,
		`echo ok || git commit -m m`,
		`echo ok &git commit -m m`,
	} {
		t.Run(cmd, func(t *testing.T) {
			t.Parallel()
			decision, err := evaluator.Evaluate(context.Background(), Event{
				Kind:    EventPreToolUse,
				Tool:    "Bash",
				Command: cmd,
			})
			require.NoError(t, err)
			require.Equal(t, decisionBlock, decision.Action, "should block: %s", cmd)
		})
	}
}

func TestEvaluatorAllowsShellThatDoesNotCommit(t *testing.T) {
	t.Parallel()
	evaluator := newEvaluator(evaluatorConfig{
		policy: harnesspolicy.IssuePolicy{Scope: []string{"internal/orchestrate/"}},
	})
	for _, cmd := range []string{
		"sh -c 'git status'",
		"sh -c 'echo git commit'",
		"sh -c 'git status | head'",
		"echo git commit",
	} {
		decision, err := evaluator.Evaluate(context.Background(), Event{
			Kind:    EventPreToolUse,
			Tool:    "Bash",
			Command: cmd,
		})
		require.NoError(t, err)
		require.Equal(t, decisionAllow, decision.Action, "should allow: %s", cmd)
	}
}

func TestEvaluatorRunsStopVerification(t *testing.T) {
	t.Parallel()
	evaluator := newEvaluator(evaluatorConfig{
		policy: harnesspolicy.IssuePolicy{
			Scope:      []string{"internal/orchestrate/"},
			Acceptance: json.RawMessage(`["go test ./... passes"]`),
			Citations: []harnesspolicy.CitationCheck{
				{SourceEntryID: "SRC-1", Accepted: true},
			},
		},
	})

	decision, err := evaluator.Evaluate(context.Background(), Event{Kind: EventStop})

	require.NoError(t, err)
	require.Equal(t, decisionAllow, decision.Action)
	assert.Contains(t, decision.Message, "verification passed")
}

func TestEvaluatorBlocksStopWhenVerificationFails(t *testing.T) {
	t.Parallel()
	evaluator := newEvaluator(evaluatorConfig{
		policy: harnesspolicy.IssuePolicy{
			Acceptance: json.RawMessage(`["human review only"]`),
		},
	})

	decision, err := evaluator.Evaluate(context.Background(), Event{Kind: EventStop})

	require.NoError(t, err)
	require.Equal(t, decisionBlock, decision.Action)
	assert.Contains(t, decision.Message, "unverifiable")
}
