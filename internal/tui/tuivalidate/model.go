// Package tuivalidate implements the TUI view for arm validate/doctor findings.
package tuivalidate

import (
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/scullxbones/armature/internal/clock"
	"github.com/scullxbones/armature/internal/decompose"
	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/tui"
	"github.com/scullxbones/armature/internal/validate"
)

type model struct {
	state   *materialize.State
	results validate.Result
	width   int
	height  int
	now     clock.Clock
}

func New() tui.Screen {
	return NewWithClock(clock.System)
}

func NewWithClock(now clock.Clock) tui.Screen {
	if now == nil {
		now = clock.System
	}
	return &model{now: now}
}

func (m *model) Init() tea.Cmd { return nil }

func (m *model) SetSize(width, height int) {
	m.width = width
	m.height = height
}

func (m *model) SetState(state *materialize.State) {
	m.state = state
	if state != nil {
		m.results = validate.Validate(decompose.IssueFacts(state.Issues, m.now()), validate.Options{Now: m.now()})
	}
}

func (m *model) HelpBar() string {
	return tui.Muted().Render("q quit  ? help")
}

func (m *model) Update(msg tea.Msg) (tui.Screen, tea.Cmd) {
	return m, nil
}

func (m *model) View() string {
	if m.state == nil {
		return "No state available."
	}

	var b strings.Builder
	b.WriteString(tui.Info().Render("Validation Results") + "\n\n")

	if len(m.results.Errors) == 0 && len(m.results.Warnings) == 0 {
		b.WriteString(tui.OK().Render("✓ No issues found.") + "\n")
		return b.String()
	}

	for _, err := range m.results.Errors {
		b.WriteString(tui.Critical().Render("ERROR: ") + err + "\n")
	}
	for _, warn := range m.results.Warnings {
		b.WriteString(tui.Warning().Render("WARN:  ") + warn + "\n")
	}

	return b.String()
}
