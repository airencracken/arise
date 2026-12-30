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
	if m.mouse {
		v.MouseMode = tea.MouseModeCellMotion
	}
	return v
}
func (m *dashboard) render() string {
	w, h, p := m.width, m.height, &m.page
	if w < 42 || h < 13 {
		return ansi.Truncate("Resize to 42x13 or larger. q quits", max(0, w), "")
	}
	if m.help {
		return m.shortcuts(w, h, "DASHBOARD",
			"Ctrl+P", "Find tool or action",
			"+ / -", "Stage install / removal in Packages",
			"P", "Review pending changes or return",
			"U / Y", "Undo / redo staged requests",
			"x / A", "Unstage / apply reviewed step",
			"w / o / D", "Save / open / compare drafts in Pending",
			"d", "Compare without selected request",
			"T", "Preview color schemes",
			"s / S", "Sort list / reverse sort",
			"M", "Toggle mouse and wheel",
			"h/l", "Back / open or focus details",
			"Enter", "Open item or focus details",
			"Tab", "Switch list and details",
			"j/k  ↑/↓", "Move one row",
			"J/K", "Page down / up",
			"Ctrl+D/U", "Half a page down / up",
			"g/G", "First / last row",
			"/", "Search this list",
			"Ctrl+U", "Clear search text",
			"i", "Filter packages, binaries, repos, news",
			"f", "Fetch Gentoo overlay catalog",
			"B", "Search Gentoo bugs for a package",
			"r", "Refresh current view",
			"Esc", "Back or clear filter",
			"t", "Cycle theme",
		)
	}
	status, title := m.dashboardStatus(w), p.displayTitle(w)
	summary := p.summary
	if p.request.name == "tui" && m.health != nil {
		summary = m.health.summary
		if w >= 92 {
			summary += "   ·   " + p.summary
		}
	}
	lines := []string{m.terminalTitle(w, title, status), m.muted(" " + reportText(summary))}
	n := len(p.visible)
	left := w
	wide := w >= 84 && !(p.focus && p.showingDiff())
	if wide {
		left = min(54, w*2/5)
	}
	count := fmt.Sprintf("%d / %d", min(n, p.cursor+1), n)
	head := "Items   " + count
	if p.filter != "" {
		head = "Find   " + count + "  " + reportText(p.filter)
	}
	if p.order.key != "" {
		head = p.order.label() + "  " + count
		if p.filter != "" {
			head += "  " + reportText(p.filter)
		}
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
	header := m.listHeading(head, left)
	if wide {
		header += m.muted("│") + m.terminalSection(w-left-1, detail)
	} else if p.focus {
		header = m.terminalSection(w, detail)
	}
	lines = append(lines, header)
	room := m.pageRows()
	width := w - 2
	if wide {
		width -= left + 1
	}
	stacked := !wide && !p.focus && p.stacked()
	detailsRoom := room
	if stacked {
		detailsRoom = h - 7 - room
	}
	rows := m.notes(width, detailsRoom)
	start := max(0, min(p.cursor-room/2, n-room))
	for i := 0; i < room; i++ {
		line := ""
		if !p.focus || wide {
			line = m.listLine(start+i, left)
		}
		if wide {
			bar := m.muted("│")
			if n > room && i == p.cursor*(room-1)/max(1, n-1) {
				bar = m.accent("┃")
			}
			line = terminalCell(line, left) + bar
		}
		if (p.focus || wide) && i < len(rows) {
			line += " " + rows[i]
		}
		lines = append(lines, line)
	}
	if stacked {
		lines = append(lines, m.terminalSection(w, detail))
		for i := 0; i < detailsRoom; i++ {
			line := ""
			if i < len(rows) {
				line = " " + rows[i]
			}
			lines = append(lines, line)
		}
	}
	frame := terminalFrame(append(lines, m.footer()...), w, h)
	if m.menu != nil {
		return m.menuView(frame)
	}
	return frame
}

// Paging and pointer hit testing use the same viewport as the renderer.
func (m *dashboard) dashboardStatus(w int) string {
	mode := "browse"
	if !allowDashboardWrites() {
		mode = "read only"
	}
	if m.mouse && w >= 55 {
		mode += "  mouse"
	}
	status := m.muted(mode) + "   " + m.accent(m.themeLabel())
	if w < 55 {
		status = m.muted(mode) + " " + m.accent(m.themeLabel())
	}
	if n := len(m.queue.current()); n > 0 {
		if !allowPendingWrites() {
			mode = "review only"
		}
		status = m.accent(m.queue.label(n, w)) + "  " + m.muted(mode)
	}
	if m.loading {
		status = m.warning("Loading…   Esc cancel")
	}
	return status
}

func (p *deskPage) displayTitle(w int) string {
	title := p.title
	if p.request.name == "news" && !p.localOnly {
		title = "ALL / NEWS"
	}
	if p.localOnly {
		scope := strings.ToUpper(p.scopeLabel())
		title = scope + " / " + title
		if w < 55 {
			title = scope
		}
	}
	if title == "" {
		title = "DASHBOARD"
	}
	return title
}

func (m *dashboard) pageRows() int {
	room := m.height - 6
	if m.width < 84 && !m.page.focus && m.page.stacked() {
		room -= min(9, room/2) + 1
	}
	return max(1, room)
}

func (m *dashboard) listHeading(head string, width int) string {
	column := m.page.column
	if m.page.activeColumn() != nil {
		column = ""
	}
	space := width
	if column != "" {
		space -= ansi.StringWidth(column) + 2
	}
	label := m.terminalSection(space, ansi.Truncate(head, space-2, "…"))
	if column != "" {
		label += m.accent(" " + column + " ")
	}
	return label
}

func (m *dashboard) listLine(i, w int) string {
	p := &m.page
	if len(p.visible) == 0 && i == 0 && !m.loading {
		if p.localOnly && !p.search {
			return m.warning(" No " + p.scopeLabel() + " matches. i shows all.")
		}
		if p.filter != "" {
			return m.warning(" No matches. Esc clears the filter.")
		}
		return m.muted(" No entries.")
	}
	if i >= len(p.visible) {
		return ""
	}
	r := p.rows[p.visible[i]]
	value := r.tag
	if col := p.activeColumn(); col != nil && p.visible[i] >= p.pinned {
		value = col.values[p.visible[i]].label
		if value == "" {
			value = "unknown"
		}
		switch p.request.name {
		case "depclean", "news", "recover", "overlays", "versions":
			value = r.tag + " " + value
		}
	}
	tag := ansi.Truncate(reportText(value), w/3, "…")
	prefix := "  "
	if i == p.cursor {
		prefix = "> "
	}
	available := w - ansi.StringWidth(tag) - 2
	name := reportText(r.name)
	item, marked := m.queue.current()[r.name]
	if p.request.name == "versions" {
		item = m.queue.current()[p.request.arg]
		marked = item.target == r.id && r.id != ""
	} else if p.request.name != "search" {
		marked = false
	}
	if marked {
		if item.remove {
			name = "- " + name
		} else {
			name = "+ " + name
		}
	}
	if r.next.name == "profile-diff" {
		// The rightmost components distinguish variants of the same profile.
		if cut := ansi.StringWidth(name) + 3 - available; cut > 0 {
			name = ansi.TruncateLeft(name, cut, "…")
		}
	}
	if p.draft != nil && r.tag == "skip" {
		name = "[ ] " + name
	}
	if p.draft != nil && r.tag == "add" {
		name = "[x] " + name
	}
	label := terminalCell(prefix+name, available)
	if i == p.cursor {
		return m.selected(label + " " + tag + " ")
	}
	if p.draft != nil && r.tag == "add" {
		return m.positive(label + " " + tag)
	}
	return label + " " + m.statusTag(tag)
}
func (m *dashboard) notes(width, room int) []string {
	p := &m.page
	r := p.current()
	if r == nil {
		return nil
	}
	if r.diff != nil {
		return m.diffNotes(r.diff, width, room)
	}
	if p.body == nil || p.bodyWidth != width {
		p.body = nil
		p.bodyWidth = width
		body := p.sortDetail(r) + p.detailText(r)
		if p.retention != nil && len(p.retention.pins) > 0 {
			body += "\n\n# Recheck against current state\n$ " + p.retention.command()
		}
		if p.request.name == "tui" && m.health != nil && m.health.detail != "" {
			body += "\n\n# System health\n" + m.health.detail
		}
		for _, s := range strings.Split(body, "\n") {
			line := reportText(strings.ReplaceAll(s, "\t", "    "))
			p.body = append(p.body, strings.Split(ansi.Wrap(line, width, "/"), "\n")...)
		}
	}
	p.limit = max(0, len(p.body)-room)
	p.scroll = min(p.limit, p.scroll)
	var out []string
	for _, s := range p.body[p.scroll:min(len(p.body), p.scroll+room)] {
		switch {
		case p.request.name == "news" || (p.request.name == "dispatch-conf" && p.request.arg != "" && r.diff == nil):
			// Display the original file, including comment markers.
		case strings.HasPrefix(s, "$ "):
			s = m.positive(s)
		case strings.HasPrefix(s, "# "):
			switch p.request.name {
			case "binaries", "binary-check", "tui", "rescue", "python-cleaner", "perl-cleaner", "libraries", "library-members", "commands", "overlays":
				s = m.terminalSection(width, s[2:])
			default:
				s = m.accent(s[2:])
			}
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
	keys := []string{"P", "pending", "?", "help", "Esc", "back", "/", "find", "q", "quit"}
	if w >= 55 {
		keys = append(keys, "Ctrl+P", "tools")
	}
	if w >= 75 {
		keys = append(keys, "r", "refresh", "T", "themes")
	}
	shortcuts := m.keyLine("  ", keys...)
	if m.loading {
		return []string{line, " Reading system state…", " Esc cancel   q quit"}
	}
	if p.search {
		return []string{line, m.searchLine(w, p.filter, fmt.Sprintf("%d found", len(p.visible))), m.terminalKeys("↑/↓", "move", "Enter", "keep", "Esc", "cancel")}
	}
	if m.queue.applying {
		return []string{line, m.warning(" Applying reviewed changes…"), ""}
	}
	if m.prompt != nil {
		return m.draftFooter()
	}
	if m.confirm != nil {
		return m.confirmFooter(line)
	}
	if m.notice != "" {
		return m.noticeFooter(shortcuts)
	}
	if p.request.name == "pending" {
		return m.pendingFooter()
	}
	if p.fixes != nil {
		try := " Unverified trial · read only"
		if p.current() != nil && p.visible[p.cursor] < len(p.fixes.options) {
			try = " Enter try in Pending · U undoes there"
		}
		return []string{try, " j/k select   Tab details   / search", " Esc back   r compare again"}
	}
	if p.request.name == "decision" {
		return []string{line, " j/k select   Tab details   / search", " P return to Pending   r compare again"}
	}
	return []string{m.navigationLine(), m.actionKeys(), shortcuts}
}

func (m *dashboard) confirmFooter(line string) []string {
	switch m.confirm.name {
	case "bugs":
		return []string{m.warning(" Search bugs.gentoo.org online?"), " Send only " + m.confirm.flag, " y search   Any other key cancels"}
	case "draft":
		return []string{" Open draft " + m.confirm.arg + "?", m.warning(" Replace staged requests? U undoes this."), " y open   Any other key cancels"}
	case "pending":
		return []string{line, m.warning(" Apply " + m.confirm.arg + " only?"), " y confirm   Any other key cancels"}
	case "discard":
		return []string{line, m.warning(" Discard pending changes and quit?"), " y discard   Any other key cancels"}
	case "apply":
		return []string{line, m.warning(" Apply draft and consume this update?"), " y save with backup   Other keys cancel"}
	default:
		return []string{line, m.warning(" Mark this news item as read?"), " y confirm   Any other key cancels"}
	}
}

func (m *dashboard) noticeFooter(shortcuts string) []string {
	w := m.width
	text := strings.Split(ansi.Wrap(reportText(m.notice), w-2, "/"), "\n")
	a, b := text[0], ""
	if len(text) > 1 {
		b = strings.Join(text[1:], " ")
	}
	return []string{m.warning(" " + a), m.muted(" " + b), shortcuts}
}
func (m *dashboard) pendingFooter() []string {
	keys := m.keyLine("  ", "P", "back", "Tab", "details", "q", "quit")
	if m.page.filter != "" {
		keys = m.keyLine("  ", "Esc", "clear filter", "P", "back", "Tab", "details")
	} else if !allowPendingWrites() {
		keys += "  " + m.muted("Review only")
	} else if m.queue.result != nil && m.queue.result.problem == "" {
		keys += "  " + m.warning("A apply")
	}
	review := m.keyLine("  ", "/", "find", "e", "edit USE", "n/N", "warnings/removals")
	drafts := m.keyLine("  ", "w", "save", "o", "open", "d", "cost", "D", "compare")
	if m.width >= 75 {
		review += "  " + drafts
	} else {
		review = drafts + m.keyLine("  ", "e", "USE", "/", "find")
	}
	if m.queue.result.canSearch() && m.page.filter == "" {
		review = m.keyLine("  ", "f", "compare USE fixes", "e", "edit", "/", "find")
		if m.width >= 75 {
			review += "  " + drafts
		}
	}
	return []string{review, m.keyLine("  ", "x", "unstage", "U", "undo", "Y", "redo", "r", "refresh"), keys}
}

func (m *dashboard) actionKeys() string {
	p, w := &m.page, m.width
	actions := ""
	if p.retention != nil {
		actions = m.keyLine("  ", "Space", "keep/release", "u", "clear pins")
	}
	if label := p.scopeLabel(); label != "" {
		if p.localOnly {
			label = "all"
		}
		actions = m.terminalKeys("i", label)
	}
	if p.openBugs() {
		actions = m.terminalKeys("A", "include closed online")
	}
	// Keep the network action visible even when the rest of the package
	// shortcuts overflow the footer. The palette still lists every action.
	if row := p.current(); row != nil {
		for _, a := range row.extra {
			if a.target.name == "bugs" {
				actions += m.terminalKeys(a.key, a.label)
			}
		}
	}
	if p.request.name == "versions" {
		if row := p.current(); row != nil {
			if row.hasRecipe() {
				actions += m.terminalKeys("+", "install")
			}
			if row.local {
				actions += m.terminalKeys("-", "remove")
			}
		}
	}
	if p.request.name == "search" {
		actions += m.terminalKeys("+", "install", "-", "remove")
	}
	if p.request.name == "overlays" {
		actions += m.terminalKeys("f", "fetch")
	}
	if r := p.current(); r != nil {
		if r.next.name != "" {
			label := "open"
			switch r.next.name {
			case "search":
				label = "packages"
			case "versions":
				label = "versions"
			case "library-members", "set-members":
				label = "packages"
			case "explore":
				label = "preview"
			case "slots":
				label = "compare"
			case "profile-diff":
				label = "sources"
			}
			actions += m.terminalKeys("Enter", label)
		}
		for _, a := range r.extra {
			if a.target.name == "bugs" {
				continue
			}
			actions += m.terminalKeys(a.key, a.label)
		}
		if ansi.StringWidth(actions)+13 <= w {
			actions += m.terminalKeys("Tab", "details")
		}
		if p.limit > 0 {
			actions += m.muted(fmt.Sprintf("   %d/%d", p.scroll+1, p.limit+1))
		}
	}
	if p.showingDiff() {
		label := "expand"
		if p.focus {
			label = "list"
		}
		actions = m.terminalKeys("n/N", "changes", "Tab", label)
		if p.draft != nil && w >= 54 {
			actions += m.terminalKeys("u", "draft")
		}
	} else if p.draft != nil {
		actions = m.terminalKeys("Space", "pick", "Tab", "view")
		if !p.focus || p.current() == nil || p.visible[p.cursor] != p.draft.proposed {
			actions += m.terminalKeys("u", "draft")
		} else if allowDashboardWrites() {
			actions += m.terminalKeys("u", "apply")
		} else {
			actions += m.muted("  Review only")
		}
	}
	return actions
}

func (m *dashboard) navigationLine() string {
	p := &m.page
	var keys []string
	if p.sortable() {
		keys = append(keys, "s", "Sort")
		if p.order.key != "" {
			keys = append(keys, "S", "Reverse")
		}
	}
	keys = append(keys, "j/k", "row", "J/K", "page")
	left := m.keyLine("  ", keys...)
	right := m.keyLine("  ", "g/G", "ends", "h/l", "back/open")
	if ansi.StringWidth(left)+ansi.StringWidth(right)+4 > m.width {
		right = ""
	}
	space := m.width - ansi.StringWidth(left) - ansi.StringWidth(right) - 2
	return left + " " + m.muted(strings.Repeat("─", max(0, space))) + right + " "
}
