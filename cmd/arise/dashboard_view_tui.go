//go:build tui

package main

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func (m *dashboard) View() tea.View {
	if m.child != nil {
		return m.child.View()
	}
	v := tea.NewView(m.render())
	v.AltScreen = true
	return v
}
func (m *dashboard) render() string {
	w, h, p := m.width, m.height, &m.page
	if w < 42 || h < 13 {
		return ansi.Truncate("Resize to 42x13 or larger. q quits", max(0, w), "")
	}
	if m.help {
		return m.shortcuts(w, h, "DASHBOARD",
			"Enter", "Open item or focus details",
			"Tab", "Switch list and details",
			"j/k  ↑/↓", "Move one row",
			"PgUp/PgDn", "Move by page",
			"Home/End", "First or last row",
			"/", "Search this list",
			"Ctrl+U", "Clear search text",
			"r", "Refresh from disk",
			"Esc", "Back or clear filter",
			"t", "Cycle palette",
		)
	}
	mode := "browse"
	if !allowDashboardWrites() {
		mode = "read only"
	}
	status := m.muted(mode) + "   " + m.accent(m.palette().name)
	if m.loading {
		status = m.warning("Loading…   Esc cancel")
	}
	title := p.title
	if title == "" {
		title = "DASHBOARD"
	}
	lines := []string{m.terminalTitle(w, title, status), m.muted(" " + reportText(p.summary))}
	n := len(p.visible)
	left := w
	wide := w >= 84
	if wide {
		left = min(54, w*2/5)
	}
	count := fmt.Sprintf("%d / %d", min(n, p.cursor+1), n)
	head := "Items   " + count
	if p.filter != "" {
		head = "Find   " + count + "  " + reportText(p.filter)
	}
	if !p.focus {
		head = "> " + head
	}
	detail := "Details"
	if p.focus {
		detail = "> " + detail
	}
	if r := p.current(); r != nil {
		detail += "   " + reportText(r.name)
	}
	if wide {
		lines = append(lines, m.terminalSection(left, ansi.Truncate(head, left-2, "…"))+m.muted("│")+m.terminalSection(w-left-1, detail))
	} else {
		if p.focus {
			head = detail
		}
		lines = append(lines, m.terminalSection(w, head))
	}
	room := h - len(lines) - 3
	width := w - 2
	if wide {
		width -= left + 1
	}
	rows := m.notes(width, room)
	start := max(0, min(p.cursor-room/2, n-room))
	for i := 0; i < room; i++ {
		line := ""
		if !p.focus || wide {
			line = m.listLine(start+i, left)
		}
		if wide {
			line = terminalCell(line, left) + m.muted("│")
		}
		if (p.focus || wide) && i < len(rows) {
			line += " " + rows[i]
		}
		lines = append(lines, line)
	}
	return terminalFrame(append(lines, m.footer()...), w, h)
}
func (m *dashboard) listLine(i, w int) string {
	p := &m.page
	if len(p.visible) == 0 && i == 0 && !m.loading {
		if p.filter != "" {
			return m.warning(" No matches. Esc clears the filter.")
		}
		return m.muted(" No entries.")
	}
	if i >= len(p.visible) {
		return ""
	}
	r := p.rows[p.visible[i]]
	tag := ansi.Truncate(reportText(r.tag), w/3, "…")
	prefix := "  "
	if i == p.cursor {
		prefix = "> "
	}
	label := terminalCell(prefix+reportText(r.name), w-ansi.StringWidth(tag)-2)
	if i == p.cursor {
		return m.selected(label + " " + tag + " ")
	}
	return label + " " + m.muted(tag)
}
func (m *dashboard) notes(width, room int) []string {
	p := &m.page
	r := p.current()
	if r == nil {
		return nil
	}
	if p.body == nil || p.bodyWidth != width {
		p.body = nil
		p.bodyWidth = width
		if r.diff != nil {
			p.body = configLines(r.diff, width)
		} else {
			for _, s := range strings.Split(r.text, "\n") {
				line := reportText(strings.ReplaceAll(s, "\t", "    "))
				p.body = append(p.body, strings.Split(ansi.Wrap(line, width, "/"), "\n")...)
			}
		}
	}
	p.limit = max(0, len(p.body)-room)
	p.scroll = min(p.limit, p.scroll)
	var out []string
	for _, s := range p.body[p.scroll:min(len(p.body), p.scroll+room)] {
		switch {
		case p.request.name == "news" || (p.request.name == "dispatch-conf" && p.request.arg != "" && r.diff == nil):
			// Display the original file, including comment markers.
		case strings.HasPrefix(s, "# "):
			s = m.accent(s[2:])
		case strings.HasPrefix(s, "! "):
			s = m.warning(s)
		case strings.HasPrefix(s, "+ "):
			s = m.positive(s)
		case strings.HasPrefix(s, "- "):
			s = m.danger(s)
		}
		out = append(out, s)
	}
	return out
}
func (m *dashboard) footer() []string {
	p, w := &m.page, m.width
	line := m.muted(strings.Repeat("─", w))
	keys := m.terminalKeys("?", "help", "Esc", "back", "/", "find", "q", "quit")
	if w >= 65 {
		keys += m.terminalKeys("r", "refresh", "t", "theme")
	}
	if m.loading {
		return []string{line, " Reading system state…", " Esc cancel   q quit"}
	}
	if p.search {
		return []string{line, m.searchLine(w, p.filter, fmt.Sprintf("%d found", len(p.visible))), m.terminalKeys("↑/↓", "move", "Enter", "keep", "Esc", "cancel")}
	}
	if m.confirm != nil && m.confirm.name == "apply" {
		return []string{line, m.warning(" Apply draft and consume this update?"), " y save with backup   Other keys cancel"}
	}
	if m.confirm != nil {
		return []string{line, m.warning(" Mark this news item as read?"), " y confirm   Any other key cancels"}
	}
	if m.notice != "" {
		text := strings.Split(ansi.Wrap(reportText(m.notice), w-2, "/"), "\n")
		a, b := text[0], ""
		if len(text) > 1 {
			b = strings.Join(text[1:], " ")
		}
		return []string{m.warning(" " + a), m.muted(" " + b), keys}
	}
	actions := ""
	if r := p.current(); r != nil {
		if r.next.name != "" {
			actions = m.terminalKeys("Enter", "open")
		}
		for _, a := range r.extra {
			actions += m.terminalKeys(a.key, a.label)
		}
		actions += m.terminalKeys("Tab", "details")
		if p.limit > 0 {
			actions += m.muted(fmt.Sprintf("   %d/%d", p.scroll+1, p.limit+1))
		}
	}
	if p.draft != nil {
		actions = m.terminalKeys("Space", "pick", "Tab", "view")
		if !p.focus || p.current() == nil || p.visible[p.cursor] != p.draft.proposed {
			actions += m.terminalKeys("u", "draft")
		} else if allowDashboardWrites() {
			actions += m.terminalKeys("u", "apply")
		} else {
			actions += m.muted("  Review only")
		}
	}
	return []string{line, actions, keys}
}
