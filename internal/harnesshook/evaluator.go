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
	if isDirectCommitCommand(event.Command) {
		return Decision{
			Action:  decisionBlock,
			Message: "Armature owns commits during harness execution; do not run git commit directly",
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

func isDirectCommitCommand(command string) bool {
	return commitCommand(command, 0)
}

func commitCommand(command string, depth int) bool {
	if depth > 3 {
		return false
	}
	fields := strings.Fields(command)
	if len(fields) == 0 {
		return false
	}
	name := fields[0]
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	if (name == "sh" || name == "bash") && len(fields) >= 3 && fields[1] == "-c" {
		return commitCommand(trimMatchingQuotes(strings.Join(fields[2:], " ")), depth+1)
	}
	if name != "git" {
		return false
	}
	flagsTakingArg := map[string]bool{"-C": true, "-c": true, "-f": true}
	i := 1
	for i < len(fields) {
		f := fields[i]
		if !strings.HasPrefix(f, "-") {
			return f == "commit"
		}
		if flagsTakingArg[f] {
			i += 2
		} else {
			i++
		}
	}
	return false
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
