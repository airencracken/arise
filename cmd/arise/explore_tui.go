//go:build tui

package main

import (
	"context"
	"fmt"
	"maps"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type experiment struct {
	use useDraft
	opt int
}

var optimizations = []string{"", "-O2", "-O3", "-Os", "-Og"}

type explorer struct {
	cost     costBrowser
	keywords *keywordPicker
	recipes  []keywordChoice
	fixes    *fixPicker
	embedded bool
	terminalTheme
	ctx                context.Context
	session            *exploreSession
	base, next         explorePlan
	groups             [][]useChoice
	group, row, scroll int
	width, height      int
	detail             bool
	flagSearch
	descriptions flagDescriptions
	help         bool
	wrapped      []planRow
	wrapWidth    int
	maxScroll    int
	edits        []experiment
	index        int
	cancel       context.CancelFunc
	serial       int
	pending      bool
	export       string
	details      []string
}

type previewReady struct {
	serial int
	plan   explorePlan
}

func newExplorer(ctx context.Context, s *exploreSession, groups [][]useChoice, base, next explorePlan, draft useDraft) *explorer {
	m := &explorer{recipes: s.keywordChoices(), terminalTheme: preferredTheme(), ctx: ctx, session: s, base: base, next: next, groups: groups, width: 80, height: 24, edits: []experiment{{use: useDraft{}}}}
	if len(draft) > 0 {
		m.edits = append(m.edits, experiment{use: draft})
		m.index++
	}
	m.refreshDetails()
	return m
}

func (m *explorer) draft() experiment { return m.edits[m.index] }

func (m *explorer) schedule() tea.Cmd {
	m.cost.stop()
	m.cost.labels = nil
	m.cost.last = nil
	if m.cancel != nil {
		m.cancel()
	}
	m.serial++
	m.scroll = 0
	draft := m.draft().use
	if len(draft) == 0 {
		m.pending = false
		m.next = m.base
		m.refreshDetails()
		return nil
	}
	m.pending = true
	serial := m.serial
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancel = cancel
	return func() tea.Msg {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(55 * time.Millisecond):
		}
		p := m.session.solve(ctx, draft)
		return previewReady{serial, p}
	}
}

func (m *explorer) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.scroll = 0
	case flagDescriptions:
		m.descriptions = msg
		if m.searching {
			hadHit := len(m.hits) > 0
			selected := flagPosition{m.group, m.row}
			m.findChoices()
			for i, p := range m.hits {
				if hadHit && p == selected {
					m.selectHit(i)
					break
				}
			}
		}
	case costReady:
		if m.cost.job == msg.job {
			m.cost.stop()
			if m.cost.labels == nil {
				m.cost.labels = map[useEdit]costLabel{}
			}
			m.cost.labels[msg.job.key] = msg.label
			m.cost.last = &msg
		}
	case keywordReady:
		m.receiveKeyword(msg)
	case fixesReady:
		if m.fixes == msg.job {
			m.fixes.cancel()
			m.fixes.report = &msg.report
		}
	case previewReady:
		if msg.serial == m.serial {
			m.pending = false
			m.next = msg.plan
			m.scroll = 0
			m.refreshDetails()
		}
	case tea.PasteMsg:
		if m.searching {
			appendQuery(&m.query, msg.Content)
			m.findChoices()
		}
	case tea.KeyPressMsg:
		if cmd := m.key(msg.String()); cmd != nil {
			m.cost.stop()
			return m, cmd
		}
	}
	return m, m.previewCost()
}

func (m *explorer) key(k string) tea.Cmd {
	if m.keywords != nil {
		return m.keywordKey(k)
	}
	if m.fixes != nil {
		return m.fixKey(k)
	}
	if m.searching && k != "ctrl+c" {
		m.searchKey(k)
		return nil
	}
	if k == "?" || (m.help && k == "esc") {
		m.help = !m.help
		return nil
	}
	if m.help && k != "t" && k != "q" && k != "ctrl+c" {
		return nil
	}
	switch k {
	case "b":
		if len(m.groups) > 0 {
			m.detail = false
			m.cost.active = !m.cost.active
		}
	case "v":
		if !m.pending && len(m.recipes) > 0 {
			m.keywords = &keywordPicker{rows: m.recipes}
			for i, recipe := range m.recipes {
				if recipe.Trial != "" {
					m.keywords.index = i
					break
				}
			}
		}
	case "f":
		return m.findFixes()
	case "t":
		m.cycle()
	case "ctrl+c", "q", "esc":
		if m.cancel != nil {
			m.cancel()
		}
		return tea.Quit
	case "D", "m":
		if !m.pending && m.next.Verified && m.next.Removals == 0 {
			m.export = map[string]string{"D": "dot", "m": "mermaid"}[k]
			return tea.Quit
		}
	case "u", "y", "r", "c", "space", " ":
		return m.editDraft(k)
	default:
		m.navigate(navigationKey(k))
	}
	return nil
}

func (m *explorer) navigate(k string) {
	switch k {
	case "/":
		m.flagSearch = flagSearch{searching: true, origin: flagPosition{m.group, m.row}, fromDetail: m.detail}
	case "n":
		m.selectHit(1)
	case "N":
		m.selectHit(-1)
	case "tab":
		m.detail = !m.detail
	case "left", "h", "right", "l":
		m.changePackage(k)
	case "up", "down", "pgup", "pgdown", "home", "end", "ctrl+d", "ctrl+u":
		m.moveCursor(k)
	}
}

func (m *explorer) editDraft(k string) tea.Cmd {
	prev := m.draft()
	edit := prev
	switch k {
	case "u":
		if m.index > 0 {
			m.index--
		}
	case "y":
		if m.index+1 < len(m.edits) {
			m.index++
		}
	case "r":
		edit = experiment{use: useDraft{}}
	case "c":
		edit.opt = (prev.opt + 1) % len(optimizations)
	case "space", " ":
		edit.use = m.toggleFlag(prev.use)
	}
	if edit.opt != prev.opt || !maps.Equal(edit.use, prev.use) {
		m.edits = append(m.edits[:m.index+1], edit)
		m.index++
	}
	if !maps.Equal(prev.use, m.draft().use) {
		if (k == "space" || k == " ") && m.swapCost() {
			return nil
		}
		return m.schedule()
	}
	return nil
}

func (m *explorer) refreshDetails() {
	p := m.next
	lines := []string{}
	if p.Problem != "" {
		lines = append(lines, "Blocked  "+conflictSummary(p.Problem))
	}
	for _, line := range m.draft().use.lines() {
		lines = append(lines, "package.use  "+line)
	}
	lines = append(lines, m.changes()...)
	for _, w := range p.Warnings {
		lines = append(lines, "Warning  "+w)
	}
	if p.Problem == "" {
		lines = append(lines, "Plan")
		for _, a := range p.Uninstall {
			lines = append(lines, "  "+a.Action+" "+a.CPV)
		}
		for _, a := range p.Actions {
			lines = append(lines, "  "+a.Action+" "+a.CPV+"  "+a.Reason)
		}
	}
	m.details = lines
	m.wrapWidth = 0
	m.wrapped = nil
}

type planRow struct{ source, text string }

func wrapPlanRows(lines []string, width int) []planRow {
	var rows []planRow
	for _, line := range lines {
		for _, part := range strings.Split(ansi.Wrap(reportText(line), width, "/"), "\n") {
			rows = append(rows, planRow{line, part})
		}
	}
	return rows
}

// Reflow only on a new solve or a resize. Theme and cursor changes
// need to style only the visible part of a large world plan.
func (m *explorer) detailRows(width, rows int) []string {
	if m.pending {
		return []string{m.warning("Resolving changes...")}
	}
	if m.wrapWidth != width {
		m.wrapped = wrapPlanRows(m.details, width)
		m.wrapWidth = width
	}
	m.maxScroll = max(0, len(m.wrapped)-rows)
	m.scroll = min(m.scroll, m.maxScroll)
	var lines []string
	for _, r := range m.wrapped[m.scroll:min(len(m.wrapped), m.scroll+rows)] {
		lines = append(lines, m.styleDetail(r.source, r.text))
	}
	return lines
}

func (m *explorer) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	return v
}

func (m *explorer) render() string {
	w, h := m.width, m.height
	if w < 42 || h < 13 {
		return ansi.Truncate("Resize to 42x13 or larger. q quits", max(0, w), "")
	}
	if m.keywords != nil {
		return m.renderKeywords()
	}
	if m.fixes != nil {
		return m.renderFixes()
	}
	if m.help {
		return m.shortcuts(w, h, "EXPLORE",
			"h/l  j/k", "Package and flag",
			"/  n/N", "Find, next/previous match",
			"Space", "Toggle flag (* edited)",
			"b  f", "Flag costs, conflict fixes",
			"v", "Compare recipe keywords",
			"Tab", "Switch USE and plan",
			"J/K  g/G", "Page down/up, first/last",
			"u/y/r", "Undo, redo, reset",
			"c", "Cycle CFLAGS draft only",
			"D/m", "Exit with DOT or Mermaid",
		)
	}
	lines := m.header()
	wide := w >= 78 && len(m.groups) > 0
	flags := !m.detail && len(m.groups) > 0
	left := w
	if wide {
		left = min(40, w*2/5)
	}
	footer := m.footer(flags)
	rows := h - len(lines) - len(footer) - 1
	var details []string
	if wide || !flags {
		width := w
		if wide {
			width -= left + 2
		}
		details = m.detailRows(width, rows)
	}
	lines = append(lines, m.paneTitle(flags, wide, left))
	for i := 0; i < rows; i++ {
		line := ""
		if flags || wide {
			line = m.flagRow(i, rows, flags, left)
			if wide {
				line = terminalCell(line, left) + m.muted("│ ")
			}
		}
		if i < len(details) {
			line += details[i]
		}
		lines = append(lines, line)
	}
	lines = append(lines, footer...)
	return terminalFrame(lines, w, h)
}

func (m *explorer) changePackage(k string) {
	if n := len(m.groups); n > 0 {
		dir := 1
		if k == "left" || k == "h" {
			dir = -1
		}
		m.group = (m.group + dir + n) % n
		m.row = 0
		m.detail = false
	}
}

func (m *explorer) moveCursor(k string) {
	// Four footer rows and one pane heading follow the responsive header.
	page := m.height - len(m.header()) - 5
	if m.detail || len(m.groups) == 0 {
		m.scroll = movePosition(m.scroll, m.maxScroll, page, k)
	} else {
		m.row = movePosition(m.row, len(m.groups[m.group])-1, page, k)
	}
}

func (m *explorer) toggleFlag(use useDraft) useDraft {
	if m.detail || len(m.groups) == 0 {
		return use
	}
	c := m.groups[m.group][m.row]
	if c.lock != "" {
		return use
	}
	return use.toggle(c)
}

func (m *explorer) compilerDraft() string {
	d := m.draft()
	cflags := strings.TrimSpace(m.session.cfg.PortageConfig.CFLAGS)
	// An appended option takes precedence while preserving the original text.
	if d.opt != 0 {
		cflags = fmt.Sprintf("append %s to  %s", optimizations[d.opt], cflags)
	}
	if cflags == "" {
		cflags = "(unset)"
	}
	return cflags
}

func (m *explorer) header() []string {
	state := m.positive(fmt.Sprintf("verified %d ms", m.next.ElapsedMS))
	if m.pending {
		state = m.warning("solving")
	} else if !m.next.Verified {
		state = m.danger("Blocked")
	}
	lines := []string{m.terminalTitle(m.width, "EXPLORE  "+reportText(m.session.target), state+"   read-only")}
	if m.width >= 72 {
		lines = append(lines, m.muted(m.columns("", "Builds", "Removals", "Download   known", "Serial time   known")))
	}
	lines = append(lines, m.muted(m.planLine("Original", m.base, false)))
	if m.pending {
		lines = append(lines, m.warning(" Preview    Resolving…"))
	} else {
		lines = append(lines, m.planLine("Preview", m.next, true))
	}
	lines = append(lines, m.muted(" CFLAGS draft only  ")+reportText(m.compilerDraft()))
	if m.showCosts() {
		lines = append(lines, m.costLines()...)
	}
	return lines
}

func (m *explorer) columns(label, builds, removals, size, duration string) string {
	cost := min(30, (m.width-29)/2)
	return " " + terminalCell(label, 10) + terminalCell(builds, 9) + terminalCell(removals, 10) + terminalCell(size, cost) + duration
}

func (m *explorer) planLine(label string, p explorePlan, preview bool) string {
	if p.Problem != "" {
		return m.danger(" " + label + "   Blocked")
	}
	if m.width < 72 {
		return fmt.Sprintf(" %-9s %s   %s", label, reportCount(p.Builds, "build"), reportCount(p.Removals, "removal"))
	}
	size, duration := "unknown", "unknown"
	if p.Sized > 0 || p.Builds == 0 {
		size = formatSize(p.DownloadBytes)
	}
	if p.Timed > 0 || p.Builds == 0 {
		duration = formatEstimate(time.Duration(p.MergeSeconds) * time.Second)
	}
	if p.Builds > 0 {
		size += fmt.Sprintf("  %d/%d", p.Sized, p.Builds)
		duration += fmt.Sprintf("  %d/%d", p.Timed, p.Builds)
	}
	count := func(n, old int) string {
		if preview && m.base.Verified && n != old {
			return m.warning(fmt.Sprintf("%d (%+d)", n, n-old))
		}
		return fmt.Sprint(n)
	}
	if preview {
		label = m.accent(label)
	}
	return m.columns(label, count(p.Builds, m.base.Builds), count(p.Removals, m.base.Removals), size, duration)
}

func (m *explorer) paneTitle(flags, wide bool, left int) string {
	plan := "Changes and plan"
	if !flags {
		plan = "> " + plan
	}
	if m.maxScroll > 0 && !m.pending {
		plan += fmt.Sprintf("  %d/%d", m.scroll+1, m.maxScroll+1)
	}
	if !wide && !flags {
		return m.terminalSection(m.width, plan)
	}
	title := fmt.Sprintf("USE %d/%d  %s", m.group+1, len(m.groups), reportText(m.groups[m.group][0].key.atom))
	if flags {
		title = "> " + title
	}
	if !wide {
		return m.terminalSection(left, title)
	}
	return m.terminalSection(left, ansi.Truncate(title, left-2, "…")) + m.muted("│") + m.terminalSection(m.width-left-1, plan)
}

func (m *explorer) flagRow(i, rows int, flags bool, width int) string {
	group := m.groups[m.group]
	idx := max(0, min(m.row-rows/2, len(group)-rows)) + i
	if idx >= len(group) {
		return ""
	}
	c := group[idx]
	on, changed := m.draft().use[c.key]
	if !changed {
		on = c.on
	}
	marker := "   "
	if changed {
		marker = " * "
	}
	state := "off  "
	if on {
		state = "on   "
	}
	text := reportText(c.key.flag)
	if c.lock != "" {
		text += "  " + c.lock
	}
	if l, ok := m.cost.labels[c.key]; ok && m.showCosts() && ansi.StringWidth(text)+len(l.badge)+10 <= width {
		text = terminalCell(text, width-8-len(l.badge)) + l.badge
	}
	if idx == m.row && flags {
		return m.selected(terminalCell(">"+marker[1:]+state+text, width))
	}
	if c.lock != "" {
		return m.muted(marker + state + text)
	}
	if on {
		state = m.positive(state)
	} else {
		state = m.muted(state)
	}
	if changed {
		marker = m.warning(marker)
	}
	return marker + state + text
}

func (m *explorer) footer(flags bool) []string {
	if m.searching {
		count := fmt.Sprintf("%d/%d", m.hit+1, len(m.hits))
		if m.query == "" {
			count = "Flag, package, or text"
		} else if len(m.hits) == 0 {
			count = "No match"
		}
		return append(m.flagInfo(), m.searchLine(m.width, m.query, count), m.terminalKeys("↑/↓", "match", "Enter", "select", "Esc", "cancel"))
	}
	lines := m.flagInfo()
	if len(m.groups) == 0 {
		lines[1] = m.muted(" j/k scroll   J/K page")
	} else if !flags {
		lines = []string{m.muted(" Plan   j/k scroll   J/K page   Tab back to USE"), m.muted(" Estimates cover known builds only. Times assume a serial build.")}
	}
	if !m.pending && m.next.Problem != "" {
		lines[0] = m.danger(" Blocked  " + reportText(conflictSummary(m.next.Problem)))
		lines[1] = m.terminalKeys("f", "compare USE fixes or keyword exceptions", "u", "undo")
	}
	keys := []string{"?", "help", "/", "find", "q", "quit", "t", m.themeLabel(), "Tab", "pane"}
	if len(m.recipes) > 0 {
		keys = append([]string{"v", "keywords"}, keys...)
	}
	if flags {
		costLabel := "costs"
		if m.cost.active {
			costLabel = "hide costs"
		}
		keys = append([]string{"b", costLabel}, keys...)
	}
	if m.width >= 79 {
		keys = append(keys, "Space", "toggle", "u", "undo", "y", "redo")
	}
	if m.width >= 102 {
		keys = append(keys, "c", "CFLAGS", "r", "reset")
	}
	export := m.terminalKeys("D", "DOT", "m", "Mermaid") + m.muted("   Export and exit")
	switch {
	case m.pending:
		export = m.warning(" Resolving changes…")
	case !m.next.Verified:
		export = m.warning(" Resolve conflicts to export.")
	case m.next.Removals > 0:
		export = m.warning(" Graph export unavailable for removals")
	}
	if m.embedded {
		if m.draft().opt != 0 {
			export = m.warning(" CFLAGS are preview only. Cycle c to reset before staging.")
		} else {
			export = m.terminalKeys("P", "stage") + "  " + export
		}
	}
	if m.width >= 72 {
		impact := m.impact()
		export = terminalCell(export, m.width-ansi.StringWidth(impact)-1) + impact
	}
	return append(lines, m.keyLine("  ", keys...), export)
}

// A partial sum can change just because coverage changed. Compare only
// complete estimates from the same session.
func (m *explorer) impact() string {
	before, after := m.base, m.next
	edits := m.accent(reportCount(len(m.draft().use), "USE edit"))
	if m.pending || !before.Verified || !after.Verified {
		return edits
	}
	var parts []string
	delta := func(n int64, format func(int64) string, unit string) {
		if n > 0 {
			parts = append(parts, "+"+format(n)+" "+unit)
		}
		if n < 0 {
			parts = append(parts, "-"+format(-n)+" "+unit)
		}
	}
	if before.Sized == before.Builds && after.Sized == after.Builds {
		delta(after.DownloadBytes-before.DownloadBytes, formatSize, "download")
	}
	if before.Timed == before.Builds && after.Timed == after.Builds {
		delta(after.MergeSeconds-before.MergeSeconds, compactHistoryDuration, "serial")
	}
	for _, part := range parts {
		if ansi.StringWidth(edits)+len(part)+3 <= m.width-39 {
			edits += "   " + part
		}
	}
	return edits
}

func (m *explorer) changes() []string {
	return planChanges(m.base, m.next, len(m.draft().use) > 0)
}

func (m terminalTheme) styleDetail(line, part string) string {
	switch {
	case line == "Plan", strings.HasPrefix(line, "package.use"):
		part = m.accent(part)
	case strings.HasPrefix(line, "Blocked"), strings.HasPrefix(line, "- "):
		part = m.danger(part)
	case strings.HasPrefix(line, "+ "):
		part = m.positive(part)
	case strings.HasPrefix(line, "Warning"), strings.HasPrefix(line, "~ "):
		part = m.warning(part)
	}
	return part
}
func launchExplorer(ctx context.Context, session *exploreSession, groups [][]useChoice, base, next explorePlan, draft useDraft) error {
	m := newExplorer(ctx, session, groups, base, next, draft)
	_, err := tea.NewProgram(m, tea.WithContext(m.ctx)).Run()
	if err != nil {
		return err
	}
	if m.export != "" {
		return exportOrder(os.Stdout, m.export, m.next)
	}
	return nil
}
