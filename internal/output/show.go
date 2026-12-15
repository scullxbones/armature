package output

import (
	"fmt"
	"io"
)

// Show writes one arm show result.
// flagID is the --issue value and is listed before args.
// load runs only after that id list is non-empty.
// spend runs only for the human summary. A spend error is a warning on
// stderr and the summary still prints. A nil spend omits the spend lines.
func Show(
	stdout io.Writer,
	stderr io.Writer,
	flagID string,
	args []string,
	field string,
	full bool,
	structured bool,
	load func() (map[string]IssueFacts, error),
	spend func([]string) ([]string, error),
) error {
	ids, err := showIDs(flagID, args)
	if err != nil {
		return err
	}
	issues, err := load()
	if err != nil {
		return err
	}
	if err := showMissing(issues, ids); err != nil {
		return err
	}
	if field != "" {
		showFields(stdout, issues, ids, field)
		return nil
	}
	if structured {
		return showStructured(stdout, issues, ids, full)
	}
	return showHuman(stdout, stderr, issues, ids, spend)
}

func showIDs(flagID string, args []string) ([]string, error) {
	var ids []string
	if flagID != "" {
		ids = append(ids, flagID)
	}
	ids = append(ids, args...)
	if len(ids) == 0 {
		return nil, fmt.Errorf("issue ID is required (via --issue flag or positional argument)")
	}
	return ids, nil
}

func showMissing(issues map[string]IssueFacts, ids []string) error {
	for _, id := range ids {
		if _, ok := issues[id]; !ok {
			return fmt.Errorf("issue %q not found", id)
		}
	}
	return nil
}

func showFields(w io.Writer, issues map[string]IssueFacts, ids []string, field string) {
	for _, id := range ids {
		writeIssueFields(w, issues[id], field)
	}
}

func showStructured(w io.Writer, issues map[string]IssueFacts, ids []string, full bool) error {
	rows := make([]IssueJSON, 0, len(ids))
	var trunc []ShowTruncation
	for _, id := range ids {
		row := MarshalIssue(issues[id])
		if !full {
			var hints []ShowTruncation
			row, hints = TruncateShowIssue(row)
			trunc = append(trunc, hints...)
		}
		rows = append(rows, row)
	}
	return WriteShowEnvelope(w, ids, rows, trunc)
}

func showHuman(stdout, stderr io.Writer, issues map[string]IssueFacts, ids []string, spend func([]string) ([]string, error)) error {
	lines := spendLines(stderr, ids, spend)
	for i, id := range ids {
		if i > 0 {
			_, _ = fmt.Fprintln(stdout, "---")
		}
		if err := RenderIssue(stdout, issues[id]); err != nil {
			return err
		}
		if i < len(lines) {
			_, _ = fmt.Fprintln(stdout, lines[i])
		}
	}
	return nil
}

func spendLines(stderr io.Writer, ids []string, spend func([]string) ([]string, error)) []string {
	if spend == nil {
		return nil
	}
	lines, err := spend(ids)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "warning: spend-to-date unavailable: %s\n", err)
		return nil
	}
	return lines
}
