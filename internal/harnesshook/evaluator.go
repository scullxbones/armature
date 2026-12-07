package harnesshook

import (
	"context"
	"strings"

	"github.com/scullxbones/armature/internal/harnesspolicy"
)

type evaluatorConfig struct {
	policy harnesspolicy.IssuePolicy
	root   string
}

type defaultEvaluator struct {
	cfg evaluatorConfig
}

func newEvaluator(cfg evaluatorConfig) *defaultEvaluator {
	return &defaultEvaluator{cfg: cfg}
}

func (e *defaultEvaluator) Evaluate(_ context.Context, event Event) (Decision, error) {
	switch event.Kind {
	case EventPreToolUse:
		return e.evaluatePreToolUse(event), nil
	case EventStop:
		return e.evaluateStop(), nil
	default:
		return Decision{Action: decisionNone, Message: "event ignored"}, nil
	}
}

func (e *defaultEvaluator) evaluatePreToolUse(event Event) Decision {
	switch classifyCommit(event.Command) {
	case classCommits:
		return Decision{
			Action:  decisionBlock,
			Message: "Armature owns commits during harness execution; do not run git commit directly",
		}
	case classUnknown:
		return Decision{
			Action:  decisionBlock,
			Message: "command could not be classified",
		}
	}
	if len(event.Paths) == 0 {
		return Decision{Action: decisionAllow, Message: "no path policy applies"}
	}
	result := harnesspolicy.CheckScope(e.cfg.policy.Scope, e.cfg.root, event.Paths)
	if !result.Allowed {
		return Decision{Action: decisionBlock, Message: result.Message()}
	}
	return Decision{Action: decisionAllow, Message: "path is within task scope"}
}

func (e *defaultEvaluator) evaluateStop() Decision {
	results := e.cfg.policy.Verify()
	for _, result := range results {
		if !result.Passed {
			return Decision{Action: decisionBlock, Message: result.Message}
		}
	}
	return Decision{Action: decisionAllow, Message: "verification passed"}
}

// classClean is fully classified and is not a commit.
// classCommits is a git commit. classUnknown is input the checker gave up on
// (unterminated quote, or sh/bash -c nested past the depth limit).
type commitClass int

const (
	classClean commitClass = iota
	classCommits
	classUnknown
)

func classifyCommit(command string) commitClass {
	return commitCommand(command, 0)
}

func commitCommand(command string, depth int) commitClass {
	if depth > 3 {
		return classUnknown
	}
	parts, complete := splitShellCommands(command)
	sawUnknown := !complete
	for _, part := range parts {
		switch oneCommandCommits(part, depth) {
		case classCommits:
			return classCommits
		case classUnknown:
			sawUnknown = true
		}
	}
	if sawUnknown {
		return classUnknown
	}
	return classClean
}

func oneCommandCommits(command string, depth int) commitClass {
	words, subst := shellWords(command)
	if subst {
		return substitutionClass(words)
	}
	return wordsCommit(words, depth)
}

// wordsCommit classifies one simple command. Only a leading inert command
// (echo, grep, ...) is text. Any other leading word is treated as a wrapper
// (env, sudo, xargs, timeout, then, VAR=x, ...): its first git, shell, or
// eval word is classified as the command it runs.
func wordsCommit(words []string, depth int) commitClass {
	for i, w := range words {
		name := commandName(w)
		if name == "git" {
			return gitArgsCommit(words[i+1:])
		}
		if name == "eval" {
			return commitCommand(strings.Join(words[i+1:], " "), depth+1)
		}
		if isShell(name) {
			return shellCommit(words[i+1:], depth)
		}
		if i == 0 && isInert(name) {
			return classClean
		}
	}
	return classClean
}

// gitArgsCommit reads git's global options and then its subcommand. An
// option value that defines an alias could name commit, so it is unknown.
func gitArgsCommit(args []string) commitClass {
	optionValue := false
	for _, f := range args {
		if optionValue {
			if strings.HasPrefix(f, "alias.") {
				return classUnknown
			}
			optionValue = false
			continue
		}
		if !strings.HasPrefix(f, "-") {
			return boolClass(f == "commit")
		}
		optionValue = gitOptionTakesArg(f)
	}
	return classClean
}

// shellCommit finds the script after a -c flag (or a cluster such as -ec).
func shellCommit(args []string, depth int) commitClass {
	for i := 0; i+1 < len(args) && strings.HasPrefix(args[i], "-"); i++ {
		if !strings.HasPrefix(args[i], "--") && strings.ContainsRune(args[i], 'c') {
			return commitCommand(args[i+1], depth+1)
		}
	}
	return classClean
}

// substitutionClass handles $(...), backticks, and <(...). Their text runs
// as a command wherever it sits, so git followed by commit is a commit.
func substitutionClass(words []string) commitClass {
	text := strings.Join(words, " ")
	for _, sep := range []string{"(", ")", "`", "$", "<", ">", "{", "}"} {
		text = strings.ReplaceAll(text, sep, " ")
	}
	sawGit := false
	for _, f := range strings.Fields(text) {
		if baseName(f) == "git" {
			sawGit = true
		}
		if sawGit && f == "commit" {
			return classCommits
		}
	}
	return classClean
}

func commandName(word string) string {
	return baseName(strings.Trim(word, "({!"))
}

func baseName(s string) string {
	if i := strings.LastIndex(s, "/"); i >= 0 {
		return s[i+1:]
	}
	return s
}

func isShell(name string) bool {
	switch name {
	case "sh", "bash", "zsh", "dash", "ksh", "ash":
		return true
	}
	return false
}

func gitOptionTakesArg(f string) bool {
	switch f {
	case "-C", "-c", "--git-dir", "--work-tree", "--namespace", "--super-prefix", "--config-env":
		return true
	}
	return false
}

// isInert lists commands that only print or read their arguments, so
// `echo git commit` is text, not a commit.
func isInert(name string) bool {
	switch name {
	case "echo", "printf", "grep", "egrep", "fgrep", "rg", "cat", "head", "tail", "wc", "sort", "uniq", "cut", "tr",
		"ls", "cd", "pwd", "test", "[", "true", "false", ":":
		return true
	}
	return false
}

// shellWords splits one simple command into words with quotes and escapes
// removed. subst is true when a backtick, $(, <(, or >( appears outside
// single quotes.
func shellWords(command string) (words []string, subst bool) {
	var b strings.Builder
	var quote, prev byte
	inWord, escaped := false, false
	for _, c := range []byte(command) {
		if quote != '\'' && (c == '`' || c == '(' && strings.IndexByte("$<>", prev) >= 0) {
			subst = true
		}
		prev = c
		if escaped {
			b.WriteByte(c)
			escaped = false
			continue
		}
		if quote == 0 && (c == ' ' || c == '\t') {
			if inWord {
				words = append(words, b.String())
			}
			b.Reset()
			inWord = false
			continue
		}
		inWord = true
		if c == '\\' && quote != '\'' {
			escaped = true
			continue
		}
		if quote == 0 && (c == '\'' || c == '"') {
			quote = c
			continue
		}
		if c == quote {
			quote = 0
			continue
		}
		b.WriteByte(c)
	}
	if inWord {
		words = append(words, b.String())
	}
	return words, subst
}

func boolClass(commits bool) commitClass {
	if commits {
		return classCommits
	}
	return classClean
}

// splitShellCommands splits on ;, &&, ||, |, and newlines outside quotes.
// A backslash outside quotes or inside double quotes escapes the next byte
// (both are kept; the escaped byte is not a quote or a separator). Single
// quotes have no escapes. complete is false when a quote is still open or a
// trailing backslash has no byte to escape.
// The input is consumed from the front so a missed escape cannot walk the
// index backwards and hang.
func splitShellCommands(s string) (parts []string, complete bool) {
	var b strings.Builder
	var quote byte
	flush := func() {
		if part := strings.TrimSpace(b.String()); part != "" {
			parts = append(parts, part)
		}
		b.Reset()
	}
	// rest is the input after the backslash. ok is false when nothing follows.
	takeEscape := func(rest string) (string, bool) {
		if rest == "" {
			b.WriteByte('\\')
			flush()
			return "", false
		}
		n, rest := rest[0], rest[1:]
		if n == '\n' {
			b.WriteByte(' ')
			return rest, true
		}
		b.WriteByte('\\')
		b.WriteByte(n)
		return rest, true
	}
	rest := s
	for rest != "" {
		c := rest[0]
		rest = rest[1:]
		if quote == '\'' {
			b.WriteByte(c)
			if c == '\'' {
				quote = 0
			}
			continue
		}
		if c == '\\' {
			var ok bool
			rest, ok = takeEscape(rest)
			if !ok {
				return parts, false
			}
			continue
		}
		if quote == '"' {
			b.WriteByte(c)
			if c == '"' {
				quote = 0
			}
			continue
		}
		if c == '\'' || c == '"' {
			quote = c
			b.WriteByte(c)
			continue
		}
		if c == '\n' || c == ';' || c == '|' || c == '&' {
			flush()
			continue
		}
		b.WriteByte(c)
	}
	flush()
	return parts, quote == 0
}
