package harnesshook

import (
	"context"
	"strings"
	"testing"

	"github.com/scullxbones/armature/internal/harnesspolicy"
	"github.com/stretchr/testify/require"
)

// Guards fail closed: a command this checker cannot fully classify is a block,
// never an allow. #557 is the sh -c script that commits after the first command.
func TestFailClosedContract(t *testing.T) {
	t.Parallel()
	evaluator := newEvaluator(evaluatorConfig{
		policy: harnesspolicy.IssuePolicy{Scope: []string{"internal/orchestrate/"}},
	})
	// Five sh -c wrappers put the inner echo at depth 5, past the limit of 3.
	// Quoting matches the checker: one single-quote layer per wrap, which
	// strings.Fields rejoins before trimMatchingQuotes strips it.
	depth := nestShC("echo ok", 5)
	cases := []struct {
		name, command, message string
	}{
		{
			name:    "commit after another command",
			command: "sh -c 'echo ok; git commit -m msg'",
			message: "Armature owns commits during harness execution; do not run git commit directly",
		},
		{
			name:    "sh -c nested past the depth limit",
			command: depth,
			message: "command could not be classified",
		},
		{
			name:    "unterminated quote",
			command: "echo 'unterminated",
			message: "command could not be classified",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			decision, err := evaluator.Evaluate(context.Background(), Event{
				Kind:    EventPreToolUse,
				Tool:    "Bash",
				Command: tc.command,
			})
			require.NoError(t, err)
			if decision.Action != decisionBlock || !strings.Contains(decision.Message, tc.message) {
				t.Fatalf("guard %q allowed %s %q (action %v, message %q); guards must fail closed",
					"harnesshook-commit", tc.name, tc.command, decision.Action, decision.Message)
			}
		})
	}
}

// nestShC wraps inner in `sh -c '...'` times times. Each layer is one matching
// single-quote pair. The checker splits on whitespace and strips one pair, so
// an inner quote is preserved as text rather than shell-escaped with '\”.
func nestShC(inner string, times int) string {
	s := inner
	for i := 0; i < times; i++ {
		s = "sh -c '" + s + "'"
	}
	return s
}
