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
	fields := strings.Fields(command)
	if len(fields) == 0 {
		return classClean
	}
	name := fields[0]
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	if (name == "sh" || name == "bash") && len(fields) >= 3 && fields[1] == "-c" {
		return commitCommand(trimMatchingQuotes(strings.Join(fields[2:], " ")), depth+1)
	}
	if name != "git" {
		return classClean
	}
	flagsTakingArg := map[string]bool{"-C": true, "-c": true, "-f": true}
	i := 1
	for i < len(fields) {
		f := fields[i]
		if !strings.HasPrefix(f, "-") {
			return boolClass(f == "commit")
		}
		if flagsTakingArg[f] {
			i += 2
		} else {
			i++
		}
	}
	return classClean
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
			if (c == '&' || c == '|') && rest != "" && rest[0] == c {
				rest = rest[1:]
			}
			flush()
			continue
		}
		b.WriteByte(c)
	}
	flush()
	return parts, quote == 0
}

func trimMatchingQuotes(s string) string {
	if len(s) >= 2 {
		a, b := s[0], s[len(s)-1]
		if (a == '\'' && b == '\'') || (a == '"' && b == '"') {
			return s[1 : len(s)-1]
		}
	}
	return s
}
