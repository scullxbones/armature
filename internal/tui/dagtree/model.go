// Package dagtree implements the TUI dependency-tree view.
package dagtree

import (
	"fmt"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/scullxbones/armature/internal/materialize"
	"github.com/scullxbones/armature/internal/tui"
)

type visibleNode struct {
	issue  *materialize.Issue
	depth  int
	isLast bool
}

type model struct {
	state        *materialize.State
	visible      []visibleNode
	expanded     map[string]bool
	cursor       int
	scrollOffset int
	filter       string
	width        int
	height       int
	detail       issueDetail
}

func New() tui.Screen {
	return &model{
		expanded: make(map[string]bool),
	}
}

func (m *model) Init() tea.Cmd { return nil }

func (m *model) SetSize(width, height int) {
	m.width = width
	m.height = height
	m.detail = m.detail.setSize(width, height)
}

func (m *model) SetState(state *materialize.State) {
	m.state = state
	m.rebuild()
}

func (m *model) withFilter(q string) *model {
	m.filter = q
	m.rebuild()
	return m
}

func (m *model) HelpBar() string {
	return tui.Muted().Render("j/k move  h/l collapse/expand  enter detail  / filter  q quit  ? help")
}

func (m *model) Update(msg tea.Msg) (tui.Screen, tea.Cmd) {
	if m.detail.isOpen() {
		newDetail, cmd := m.detail.update(msg)
		m.detail = newDetail
		return m, cmd
	}

	if msg, ok := msg.(tea.KeyMsg); ok {
		switch msg.String() {
		case "j", "down":
			if m.cursor < len(m.visible)-1 {
				m.cursor++
				m.clampScroll()
			}
		case "k", "up":
			if m.cursor > 0 {
				m.cursor--
				m.clampScroll()
			}
		case "l", "right":
			if m.cursor < len(m.visible) {
				id := m.visible[m.cursor].issue.ID
				m.expanded[id] = true
				m.rebuild()
			}
		case "h", "left":
			if m.cursor < len(m.visible) {
				id := m.visible[m.cursor].issue.ID
				m.expanded[id] = false
				m.rebuild()
			}
		case "enter":
			if m.cursor < len(m.visible) {
				m.detail = m.detail.openIssue(m.visible[m.cursor].issue)
			}
		}
	}
	return m, nil
}

func (m *model) View() string {
	if m.state == nil {
		return "No state available."
	}

	var lines []string
	for i := range m.visible {
		lines = append(lines, m.renderNode(i))
	}

	if m.height > 0 && len(lines) > m.height {
		start := m.scrollOffset
		end := start + m.height
		if end > len(lines) {
			end = len(lines)
		}
		lines = lines[start:end]
	}

	tree := strings.Join(lines, "\n")

	if m.detail.isOpen() {
		return m.renderWithOverlay(tree)
	}
	return tree
}

func (m *model) clampScroll() {
	if m.height <= 0 {
		return
	}
	if m.cursor < m.scrollOffset {
		m.scrollOffset = m.cursor
	}
	if m.cursor >= m.scrollOffset+m.height {
		m.scrollOffset = m.cursor - m.height + 1
	}
}

func (m *model) renderNode(idx int) string {
	node := m.visible[idx]
	issue := node.issue

	prefix := strings.Repeat("│   ", node.depth)
	if node.depth > 0 {
		if node.isLast {
			prefix = strings.Repeat("│   ", node.depth-1) + "└── "
		} else {
			prefix = strings.Repeat("│   ", node.depth-1) + "├── "
		}
	}

	glyph := glyphFor(issue.Status)
	idStr := tui.Info().Render(issue.ID)
	title := issue.Title

	row := fmt.Sprintf("%s%s %s  %s", tui.Muted().Render(prefix), glyph, idStr, title)
	if idx == m.cursor {
		row = lipgloss.NewStyle().Background(lipgloss.Color("39")).
			Foreground(lipgloss.Color("0")).Width(m.width).Render(row)
	}
	return row
}

func (m *model) renderWithOverlay(tree string) string {
	overlay := m.detail.view()
	return tree + "\n" + overlay
}

func (m *model) rebuild() {
	if m.state == nil {
		m.visible = nil
		return
	}

	var roots []*materialize.Issue
	for _, issue := range m.state.Issues {
		if issue.Parent == "" || m.state.Issues[issue.Parent] == nil {
			roots = append(roots, issue)
		}
	}

	sort.Slice(roots, func(i, j int) bool {
		return roots[i].ID < roots[j].ID
	})

	m.visible = nil
	for i, root := range roots {
		m.walk(root, 0, i == len(roots)-1)
	}
}

func (m *model) walk(issue *materialize.Issue, depth int, isLast bool) {
	if m.filter != "" && !matchesFilter(issue, m.filter) && !m.hasMatchingDescendant(issue, m.filter) {
		return
	}

	m.visible = append(m.visible, visibleNode{issue: issue, depth: depth, isLast: isLast})

	if m.expanded[issue.ID] || depth == 0 {
		var children []*materialize.Issue
		for _, child := range m.state.Issues {
			if child.Parent == issue.ID {
				children = append(children, child)
			}
		}
		sort.Slice(children, func(i, j int) bool {
			return children[i].ID < children[j].ID
		})
		for i, child := range children {
			m.walk(child, depth+1, i == len(children)-1)
		}
	}
}

func (m *model) hasMatchingDescendant(issue *materialize.Issue, filter string) bool {
	for _, child := range m.state.Issues {
		if child.Parent == issue.ID {
			if matchesFilter(child, filter) || m.hasMatchingDescendant(child, filter) {
				return true
			}
		}
	}
	return false
}

func matchesFilter(issue *materialize.Issue, q string) bool {
	q = strings.ToLower(q)
	return strings.Contains(strings.ToLower(issue.ID), q) ||
		strings.Contains(strings.ToLower(issue.Title), q)
}

func glyphFor(status string) string {
	switch status {
	case "merged":
		return "✓"
	case "in-progress":
		return "▶"
	case "blocked":
		return "✗"
	case "cancelled":
		return "—"
	default:
		return "○"
	}
}
