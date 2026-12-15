package doctor

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/scullxbones/armature/internal/ops"
	"github.com/scullxbones/armature/internal/ports"
)

const checkCodesHelp = "see docs/validation-codes.md for doctor check codes"

// Command decides one arm doctor invocation. The shell parses flags, samples
// now, and supplies the effects. tree loads promotion facts this package
// cannot import and, when explain is set, returns the guidance callback.
// publish and appendOp run only for arm doctor --fix outside a dry run.
// text is human stdout, or the fix JSON document. rows is the structured
// check list for a report in json or agent format; it is nil otherwise.
// skip tells the shell to return exit without a second command-failure envelope.
func Command(
	fix, dryRun, strict, verbose, explain, structured bool,
	now time.Time,
	issuesDir, stateDir, repoPath, worktreePath string,
	pio ports.IO,
	tree func() (extra []string, guide func(check string, items []string) (string, []string), err error),
	worker func() (string, error),
	publish func() error,
	appendOp func(ops.Op) error,
) (text string, rows any, help []string, exit error, skip bool, err error) {
	if fix {
		return commandFix(dryRun, structured, now, issuesDir, stateDir, repoPath, pio, worker, publish, appendOp)
	}
	return commandReport(strict, verbose, explain, structured, now, issuesDir, stateDir, repoPath, worktreePath, pio, tree)
}

func commandReport(
	strict, verbose, explain, structured bool,
	now time.Time,
	issuesDir, stateDir, repoPath, worktreePath string,
	pio ports.IO,
	tree func() (extra []string, guide func(check string, items []string) (string, []string), err error),
) (text string, rows any, help []string, exit error, skip bool, err error) {
	report, err := Run(pio, issuesDir, stateDir, repoPath, worktreePath, verbose, now)
	if err != nil {
		return "", nil, nil, nil, false, err
	}
	extra, guide, err := tree()
	if err != nil {
		return "", nil, nil, nil, false, err
	}
	FoldTree(&report, extra)
	text, rows, help = present(report, verbose, explain, structured, guide)
	exit, skip = exitStatus(report, strict)
	return text, rows, help, exit, skip, nil
}

func commandFix(
	dryRun, structured bool,
	now time.Time,
	issuesDir, stateDir, repoPath string,
	pio ports.IO,
	worker func() (string, error),
	publish func() error,
	appendOp func(ops.Op) error,
) (text string, rows any, help []string, exit error, skip bool, err error) {
	if err = UnhealthyConfig(issuesDir); err != nil {
		return "", nil, nil, err, true, nil
	}
	_, issues, err := LoadState(pio, issuesDir, stateDir)
	if err != nil {
		return "", nil, nil, nil, false, err
	}
	workerID, err := worker()
	if err != nil {
		return "", nil, nil, nil, false, err
	}
	actions := PlanFixes(pio, issues, workerID, now, repoPath)
	if dryRun {
		return renderFix(actions, structured), nil, nil, nil, false, nil
	}
	if err = applyFixes(actions, publish, appendOp); err != nil {
		return "", nil, nil, nil, false, err
	}
	return renderFix(actions, structured), nil, nil, nil, false, nil
}

func applyFixes(actions []FixAction, publish func() error, appendOp func(ops.Op) error) error {
	if len(actions) == 0 {
		return publish()
	}
	for _, a := range actions {
		for _, op := range a.Ops {
			if err := appendOp(op); err != nil {
				return err
			}
		}
	}
	return nil
}

func present(
	report Report,
	verbose, explain, structured bool,
	guide func(check string, items []string) (string, []string),
) (text string, rows any, help []string) {
	if structured {
		return "", checkRows(report, explain, guide), helpLines(report)
	}
	return renderHuman(report, verbose, explain, guide), nil, nil
}

func exitStatus(report Report, strict bool) (error, bool) {
	if report.HasErrors() {
		return fmt.Errorf("doctor: %d error(s) found", countSeverity(report, SeverityError)), true
	}
	if strict && report.HasWarnings() {
		return fmt.Errorf("doctor --strict: %d warning(s) promoted to errors", countSeverity(report, SeverityWarning)), true
	}
	return nil, false
}

func helpLines(report Report) []string {
	if !report.HasErrors() && !report.HasWarnings() {
		return []string{"all doctor checks passed", checkCodesHelp}
	}
	return []string{checkCodesHelp}
}

func countSeverity(r Report, s Severity) int {
	n := 0
	for _, f := range r.Checks {
		if f.Severity == s {
			n++
		}
	}
	return n
}

type checkRow struct {
	Check        string   `json:"check"`
	Severity     Severity `json:"severity"`
	Message      string   `json:"message"`
	Items        []string `json:"items,omitempty"`
	VerboseItems []string `json:"verbose_items,omitempty"`
	Explanation  string   `json:"explanation,omitempty"`
	Suggested    []string `json:"suggested,omitempty"`
}

func checkRows(report Report, explain bool, guide func(check string, items []string) (string, []string)) []checkRow {
	rows := make([]checkRow, 0, len(report.Checks))
	for _, f := range report.Checks {
		row := checkRow{
			Check:        f.Check,
			Severity:     f.Severity,
			Message:      f.Message,
			Items:        f.Items,
			VerboseItems: f.VerboseItems,
		}
		if explain && f.Severity != SeverityOK {
			row.Explanation, row.Suggested = guide(f.Check, f.Items)
		}
		rows = append(rows, row)
	}
	return rows
}

func renderHuman(report Report, verbose, explain bool, guide func(check string, items []string) (string, []string)) string {
	var b strings.Builder
	for _, f := range report.Checks {
		b.WriteString(renderFinding(f, verbose, explain, guide))
	}
	return b.String()
}

func renderFinding(f Finding, verbose, explain bool, guide func(check string, items []string) (string, []string)) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s: %s\n", iconFor(f.Severity), f.Check, f.Message)
	if explain && f.Severity != SeverityOK {
		explanation, suggested := guide(f.Check, f.Items)
		fmt.Fprintf(&b, "    Explanation: %s\n", explanation)
		for _, s := range suggested {
			fmt.Fprintf(&b, "    Suggested: %s\n", s)
		}
	}
	items := f.Items
	if verbose && len(f.VerboseItems) > 0 {
		items = f.VerboseItems
	}
	for _, item := range items {
		fmt.Fprintf(&b, "    - %s\n", item)
	}
	return b.String()
}

func iconFor(s Severity) string {
	switch s {
	case SeverityWarning:
		return "⚠"
	case SeverityError:
		return "✗"
	default:
		return "✓"
	}
}

func renderFix(actions []FixAction, structured bool) string {
	if structured {
		return marshalIndent(actions)
	}
	if len(actions) == 0 {
		return "No expired claims to fix.\n"
	}
	var b strings.Builder
	for _, a := range actions {
		fmt.Fprintf(&b, "%s: %s\n", a.IssueID, a.Reason)
	}
	return b.String()
}

func marshalIndent(v any) string {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "\n"
	}
	return string(data) + "\n"
}
