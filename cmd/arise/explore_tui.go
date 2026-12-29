//go:build tui

package main

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/airencracken/arise/internal/color"
)

type experiment struct {
	use useDraft
	opt int
}

var optimizations = []string{"", "-O2", "-O3", "-Os", "-Og"}

type explorer struct {
	ctx                context.Context
	session            *exploreSession
	base, next         explorePlan
	groups             [][]useChoice
	group, row, scroll int
	width, height      int
	detail             bool
	searching          bool
	query              string
	missed             bool
	maxScroll          int
	edits              []experiment
	index              int
	cancel             context.CancelFunc
	serial             int
	pending            bool
	export             string
	details            []string
}

type previewReady struct {
	serial int
	plan   explorePlan
}

func newExplorer(ctx context.Context, s *exploreSession, groups [][]useChoice, base, next explorePlan, draft useDraft) *explorer {
	m := &explorer{ctx: ctx, session: s, base: base, next: next, groups: groups, width: 80, height: 24, edits: []experiment{{use: useDraft{}}}}
	if len(draft) > 0 {
		m.edits = append(m.edits, experiment{use: draft})
		m.index++
	}
	m.refreshDetails()
	return m
}

func (m *explorer) Init() tea.Cmd     { return nil }
func (m *explorer) draft() experiment { return m.edits[m.index] }

func (m *explorer) schedule() tea.Cmd {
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
	case previewReady:
		if msg.serial == m.serial {
			m.pending = false
			m.next = msg.plan
			m.scroll = 0
			m.refreshDetails()
		}
	case tea.KeyPressMsg:
		return m, m.key(msg.String())
	}
	return m, nil
}

func (m *explorer) key(k string) tea.Cmd {
	if m.searching && k != "ctrl+c" {
		m.searchKey(k)
		return nil
	}
	prev := m.draft()
	edit := prev
	switch k {
	case "ctrl+c", "q", "esc":
		if m.cancel != nil {
			m.cancel()
		}
		return tea.Quit
	case "g", "m":
		if !m.pending && m.next.Verified && m.next.Removals == 0 {
			m.export = map[string]string{"g": "dot", "m": "mermaid"}[k]
			return tea.Quit
		}
	case "/":
		m.searching = true
		m.query = ""
		m.missed = false
	case "tab":
		m.detail = !m.detail
	case "left", "h", "right", "l":
		m.changePackage(k)
	case "up", "k", "down", "j", "pgup", "pgdown":
		m.moveCursor(k)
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
		return m.schedule()
	}
	return nil
}

// A package match jumps to the first flag for that package. For a flag
// search, prefer an exact match and start in the current group.
func (m *explorer) findChoice() bool {
	if m.query == "" {
		return true
	}
	for _, exact := range []bool{true, false} {
		for i := range m.groups {
			index := (m.group + i) % len(m.groups)
			for row, c := range m.groups[index] {
				if c.key.flag == m.query || (!exact && strings.Contains(c.key.atom+" "+c.key.flag, m.query)) {
					m.group, m.row, m.detail = index, row, false
					return true
				}
			}
		}
	}
	return false
}

func (m *explorer) refreshDetails() {
	p := m.next
	lines := []string{}
	if p.Problem != "" {
		lines = append(lines, "Blocked  "+p.Problem)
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
}

func exploreCount(n int, word string) string {
	if n != 1 {
		word += "s"
	}
	return fmt.Sprintf("%d %s", n, word)
}

func exploreSummary(p explorePlan) string {
	if p.Problem != "" {
		return "blocked"
	}
	size, estimate := "unknown", "unknown"
	if p.Sized > 0 || p.Builds == 0 {
		size = formatSize(p.DownloadBytes)
	}
	if p.Timed > 0 || p.Builds == 0 {
		estimate = formatEstimate(time.Duration(p.MergeSeconds) * time.Second)
	}
	return fmt.Sprintf("%s  %s  %s (%d/%d)  %s (%d/%d)", exploreCount(p.Builds, "build"), exploreCount(p.Removals, "removal"), size, p.Sized, p.Builds, estimate, p.Timed, p.Builds)
}

func (m *explorer) detailRows(width, rows int) []string {
	if m.pending {
		return []string{color.Yellow("Resolving changes...")}
	}
	var lines []string
	for _, line := range m.details {
		for _, part := range strings.Split(ansi.Wrap(reportText(line), width, "/"), "\n") {
			part = styleDetail(line, part)
			lines = append(lines, part)
		}
	}
	m.maxScroll = max(0, len(lines)-rows)
	offset := min(m.scroll, m.maxScroll)
	return lines[offset:min(len(lines), offset+rows)]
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
	lines := m.header()
	wide := w >= 78 && len(m.groups) > 0
	flags := !m.detail && len(m.groups) > 0
	left := w
	if wide {
		left = min(40, w*2/5)
	}
	title := m.paneTitle(flags, wide, left)
	lines = append(lines, terminalSection(w, title))
	rows := h - 10
	var details []string
	if wide || !flags {
		width := w
		if wide {
			width -= left + 2
		}
		details = m.detailRows(width, rows)
	}
	for i := 0; i < rows; i++ {
		line := ""
		if flags || wide {
			line = m.flagRow(i, rows, flags)
			if wide {
				line = terminalCell(line, left) + paint(terminalMuted, "│ ")
			}
		}
		if i < len(details) {
			line += details[i]
		}
		lines = append(lines, line)
	}
	lines = append(lines, m.footer(flags)...)
	return terminalFrame(lines, w, h)
}

func (m *explorer) searchKey(k string) {
	switch k {
	case "enter", "esc":
		m.searching = false
	case "backspace":
		m.query = m.query[:max(0, len(m.query)-1)]
	default:
		if len(k) == 1 && k[0] >= 33 && k[0] <= 126 && len(m.query) < 100 {
			m.query += k
		}
	}
	if m.searching {
		m.missed = !m.findChoice()
	}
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
	step := 1
	if k == "pgup" || k == "pgdown" {
		step = max(1, m.height-12)
	}
	if k == "up" || k == "k" || k == "pgup" {
		step = -step
	}
	if m.detail || len(m.groups) == 0 {
		m.scroll = min(m.maxScroll, max(0, m.scroll+step))
	} else {
		m.row = max(0, min(m.row+step, len(m.groups[m.group])-1))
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
	edit := maps.Clone(use)
	if _, ok := edit[c.key]; ok {
		delete(edit, c.key)
	} else {
		edit[c.key] = !c.on
	}
	return edit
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
	state := color.BoldGreen(fmt.Sprintf("verified %d ms", m.next.ElapsedMS))
	summary := exploreSummary(m.next)
	if m.pending {
		state = color.Yellow("solving")
		summary = "..."
	} else if m.next.Problem != "" {
		state = color.BoldRed("blocked")
	}
	cflags := m.compilerDraft()
	lines := []string{
		terminalTitle(m.width, "EXPLORE  "+reportText(m.session.target), state+"   read-only"),
		paint(terminalMuted, "          Builds, removals, download, serial merge time (known/total)"),
		paint(terminalMuted, " Original  ") + exploreSummary(m.base),
		paint(terminalAccent, " Preview   ") + summary,
		paint(terminalMuted, " CFLAGS draft only  ") + reportText(cflags),
	}
	return lines
}

func (m *explorer) paneTitle(flags, wide bool, left int) string {
	title := "Changes and plan"
	if flags || wide {
		title = fmt.Sprintf("USE %d/%d  %s", m.group+1, len(m.groups), reportText(m.groups[m.group][0].key.atom))
		if wide {
			title = terminalCell(title, left) + "  Changes and plan"
		}
	}
	return title
}

func (m *explorer) flagRow(i, rows int, flags bool) string {
	line := ""
	d := m.draft()
	group := m.groups[m.group]
	idx := max(0, min(m.row-rows/2, len(group)-rows)) + i
	if idx < len(group) {
		c := group[idx]
		on, changed := d.use[c.key]
		if !changed {
			on = c.on
		}
		line = "  [ ] "
		if on {
			line = "  [x] "
		}
		if changed {
			line = " *" + line[2:]
		}
		line += reportText(c.key.flag) + " " + c.lock
		if idx == m.row && flags {
			line = paint(terminalSelection, ">"+line[1:])
		}
	}
	return line
}

func (m *explorer) footer(flags bool) []string {
	var lines []string
	status := "Tab  focus plan     * draft USE change"
	if !flags {
		status = "Tab  focus USE     j/k scroll plan"
	}
	if m.next.Problem != "" && !m.pending {
		status = "Blocked  " + reportText(m.next.Problem)
	}
	if len(m.groups) == 0 && m.next.Problem == "" {
		status = "No editable flags here. Try a single package."
	}
	if m.searching {
		status = "/" + m.query + "   Enter select   Esc close"
		if m.missed {
			status = "No match  /" + m.query
		}
	}
	exportHint := terminalKeys("g", "DOT", "m", "Mermaid") + paint(terminalMuted, "   Export ends the session")
	if !m.pending && m.next.Removals > 0 {
		exportHint = "Graph export unavailable for removals"
	}
	lines = append(lines, color.BoldYellow(status),
		terminalKeys("h/l", "package", "j/k", "move", "/", "find", "Space", "toggle", "Tab", "pane"),
		terminalKeys("q", "quit", "u", "undo", "y", "redo", "r", "reset", "c", "CFLAGS"),
		exportHint)
	return lines
}

func (m *explorer) changes() []string {
	p := m.next
	var lines []string
	diff, err := exploreDiff(m.base, p)
	if err != nil {
		lines = append(lines, err.Error())
	} else if diff != nil {
		for _, c := range diff.Changes {
			a := c.After
			if a == nil {
				a = c.Before
			}
			label := map[string]string{"added": "+ Added", "removed": "- Dropped", "changed": "~ Changed"}[c.Kind]
			subject := a.Package.CPV
			if a.Kind == "remove" {
				subject = "unmerge " + subject
			}
			lines = append(lines, strings.TrimSpace(label+"  "+subject+"  "+strings.Join(c.Fields, ", ")))
		}
		if len(diff.Changes) == 0 && len(m.draft().use) > 0 {
			lines = append(lines, "No action changes")
		}
	}
	return lines
}

func styleDetail(line, part string) string {
	switch {
	case strings.HasPrefix(line, "Blocked"), strings.HasPrefix(line, "- "):
		part = color.BoldRed(part)
	case strings.HasPrefix(line, "+ "):
		part = color.Green(part)
	case strings.HasPrefix(line, "Warning"), strings.HasPrefix(line, "~ "):
		part = color.Yellow(part)
	}
	return part
}
