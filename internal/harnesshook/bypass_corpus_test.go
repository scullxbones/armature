package harnesshook

import (
	"context"
	"testing"

	"github.com/scullxbones/armature/internal/harnesspolicy"
	"github.com/stretchr/testify/require"
)

// Every command that once got past the commit guard is a case here, with the
// change that found it. Add the next bypass to this table before fixing it.
func TestCommitBypassCorpus(t *testing.T) {
	t.Parallel()
	blocked := []struct{ origin, command string }{
		{"#557", "sh -c 'echo ok; git commit -m msg'"},
		{"#557", "bash -c 'git status | git commit -m msg'"},
		{"wrapper", "env git commit -m x"},
		{"wrapper", "env -i PATH=/usr/bin git commit -m x"},
		{"wrapper", "command git commit -m x"},
		{"wrapper", "exec git commit -m x"},
		{"wrapper", "sudo -u dev git commit -m x"},
		{"wrapper", "nohup git commit -m x"},
		{"wrapper", "timeout 5 git commit -m x"},
		{"wrapper", "xargs git commit -m"},
		{"wrapper", "timeout 5 sh -c 'git commit -m x'"},
		{"assignment", "GIT_AUTHOR_NAME=x git commit -m x"},
		{"reserved word", "if true; then git commit -m x; fi"},
		{"reserved word", "while true; do git commit -m x; done"},
		{"reserved word", "! git commit -m x"},
		{"reserved word", "time git commit -m x"},
		{"group", "{ git commit -m x; }"},
		{"subshell", "(git commit -m x)"},
		{"substitution", "$(git commit -m x)"},
		{"substitution", "echo $(git commit -m x)"},
		{"substitution", "echo \"`git commit -m x`\""},
		{"substitution", "cat <(git commit -m x)"},
		{"shell", "zsh -c 'git commit -m x'"},
		{"shell", "sh -ec 'git commit -m x'"},
		{"shell", "bash -lc 'git commit'"},
		{"eval", "eval 'git commit -m x'"},
		{"eval", "eval git commit -m x"},
		{"git option", "git --work-tree /x commit -m x"},
		{"git option", "git --git-dir .git commit"},
		{"git option", "git --namespace n commit"},
		{"quoting", "\"git\" commit -m x"},
		{"quoting", "'git' commit"},
		{"quoting", "git 'commit' -m x"},
		{"quoting", "git \"commit\" -m x"},
		{"escape", "g\\it commit -m x"},
		{"escape", "git com\\mit -m x"},
		{"path", "/usr/bin/git commit -m x"},
		{"path", "/git commit -m x"},
		{"whitespace", "git\tcommit -m x"},
		{"shell", "bash --norc -c 'git commit -m x'"},
	}
	unclassified := []struct{ origin, command string }{
		{"alias", "git -c alias.ci=commit ci -m x"},
		{"depth", "eval eval eval eval eval true"},
	}
	allowed := []string{
		"echo git commit",
		"sh -c 'echo git commit'",
		`echo a\; git commit -m m`,
		"git log --grep commit",
		"git status | grep commit",
		"gh pr create --title 'git commit hook'",
		"env FOO=1 go test ./...",
		"sudo -u dev git status",
		"echo $(git rev-parse HEAD)",
		"echo '$(git commit)'",
		"git -c user.name=x status",
		"timeout 5 sh",
		"sh -c",
		"echo $(echo commit)",
		"git --version",
		"git -C",
		"FOO=1",
		"if true; then echo ok; fi",
	}
	evaluator := newEvaluator(evaluatorConfig{
		policy: harnesspolicy.IssuePolicy{Scope: []string{"internal/orchestrate/"}},
	})
	decide := func(t *testing.T, command string) Decision {
		t.Helper()
		decision, err := evaluator.Evaluate(context.Background(), Event{Kind: EventPreToolUse, Tool: "Bash", Command: command})
		require.NoError(t, err)
		return decision
	}
	for _, tc := range blocked {
		t.Run(tc.origin+"/"+tc.command, func(t *testing.T) {
			t.Parallel()
			d := decide(t, tc.command)
			require.Equal(t, decisionBlock, d.Action, "%s bypass %q reached git commit", tc.origin, tc.command)
			require.Contains(t, d.Message, "Armature owns commits")
		})
	}
	for _, tc := range unclassified {
		t.Run(tc.origin+"/"+tc.command, func(t *testing.T) {
			t.Parallel()
			d := decide(t, tc.command)
			require.Equal(t, decisionBlock, d.Action, "%s bypass %q was allowed", tc.origin, tc.command)
			require.Contains(t, d.Message, "could not be classified")
		})
	}
	for _, command := range allowed {
		t.Run("allow/"+command, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, decisionAllow, decide(t, command).Action, "%q does not commit", command)
		})
	}
}
