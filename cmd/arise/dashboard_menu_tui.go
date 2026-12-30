//go:build tui

package main

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/airencracken/arise/internal/color"
)

// Shell hints are examples, never executable input.
var deskCLI = map[string]string{
	"sets": "arise sets", "slots": "arise slots", "binaries": "arise audit plan", "search": "arise search --installed", "overlays": "arise overlays", "commands": "arise commands emerge", "libraries": "arise libraries libssl.so.3",
	"use": "arise use --flag ssl", "explore": "arise explore @world --plain", "history": "arise history current --details",
	"insights": "arise history insights", "news": "arise news list", "dispatch-conf": "arise --pretend dispatch-conf", "profile": "arise profile list",
	"alternatives": "arise alternatives", "depclean": "arise --pretend depclean", "clean": "arise --pretend clean all",
	"doctor": "arise doctor health", "recover": "arise recover status", "rescue": "arise rescue plan",
	"python-cleaner": "arise python-cleaner --check", "perl-cleaner": "arise --pretend perl-cleaner --all",
}

type deskMenu struct {
	themes   bool
	sorting  bool
	original terminalTheme
	query    string
	cursor   int
}
type deskOption struct {
	name, hint, key string
	target          screenRequest
	order           deskOrder
}

func (m *dashboard) options() []deskOption {
	if m.menu.sorting {
		return m.page.sortOptions()
	}
	var items []deskOption
	if m.menu.themes {
		for _, c := range palettes {
			items = append(items, deskOption{name: c.name})
		}
		return items
	}
	var other []deskOption
	query := strings.ToLower(m.menu.query)
	add := func(o deskOption, keywords string) {
		if query == "" || strings.Contains(strings.ToLower(o.name), query) {
			items = append(items, o)
			return
		}
		haystack := strings.ToLower(o.name + " " + o.hint + " " + keywords)
		for _, part := range strings.Fields(query) {
			if !strings.Contains(haystack, part) {
				return
			}
		}
		other = append(other, o)
	}
	if row := m.page.current(); row != nil {
		for _, a := range row.extra {
			if a.target.name == "ack" {
				continue
			}
			add(deskOption{name: a.label + "  ·  " + row.name, hint: a.key, key: a.key}, a.target.name)
		}
	}
	add(deskOption{name: "Pending changes", hint: "P", key: "P"}, "staged queue undo redo")
	if m.page.sortable() {
		add(deskOption{name: "Sort this list", hint: "s", key: "s"}, "order rank")
	}
	if label := m.page.scopeLabel(); label != "" {
		name := "Toggle " + label + " only"
		if m.page.request.name == "news" {
			name = "Toggle current / all news"
		}
		add(deskOption{name: name, hint: "i", key: "i"}, "filter")
	}
	for _, v := range deskViews {
		req := screenRequest{name: v.name}
		if req.name == "explore" {
			req.arg = "@world"
		}
		add(deskOption{name: v.title, hint: deskCLI[v.name], target: req}, v.help+" "+v.group)
	}
	for _, name := range []string{"python-cleaner", "perl-cleaner"} {
		add(deskOption{name: name, hint: deskCLI[name], target: screenRequest{name: name}}, "rescue")
	}
	add(deskOption{name: "Color schemes", hint: "T", key: "T"}, "theme themes palettes")
	add(deskOption{name: "Toggle mouse", hint: "M", key: "M"}, "scroll wheel")
	return append(items, other...)
}

func (m *dashboard) menuKey(k string) tea.Cmd {
	d := m.menu
	options := m.options()
	if d.sorting || d.themes {
		k = navigationKey(k)
		switch k {
		case "h":
			k = "esc"
		case "l":
			k = "enter"
		}
	}
	switch k {
	case "S":
		if d.sorting {
			order := options[d.cursor].order
			if order.key != "" {
				m.menu = nil
				order.desc = !order.desc
				return m.sortPage(order)
			}
		} else if !d.themes {
			appendQuery(&d.query, k)
			d.cursor = 0
		}
	case "esc", "ctrl+p":
		if d.themes {
			m.terminalTheme = d.original
		}
		m.menu = nil
		return nil
	case "ctrl+k", "shift+tab":
		d.cursor = max(0, d.cursor-1)
	case "ctrl+j", "tab":
		d.cursor = max(0, min(d.cursor+1, len(options)-1))
	case "up", "down", "pgdown", "pgup", "home", "end":
		d.cursor = movePosition(d.cursor, len(options)-1, min(m.height-8, 10), k)
	case "ctrl+u", "ctrl+d":
		if d.themes || d.sorting {
			d.cursor = movePosition(d.cursor, len(options)-1, min(m.height-8, 10), k)
		} else if editQuery(&d.query, k) {
			d.cursor = 0
		}
	case "enter":
		if len(options) == 0 {
			return nil
		}
		m.menu = nil
		if d.themes {
			return nil
		}
		option := options[d.cursor]
		if d.sorting {
			return m.sortPage(option.order)
		}
		if option.key != "" {
			return m.key(option.key)
		}
		if m.page.request == option.target {
			return nil
		}
		return m.open(option.target)
	default:
		if !d.themes && !d.sorting && editQuery(&d.query, k) {
			d.cursor = 0
		}
	}
	if d.themes {
		m.terminalTheme = terminalTheme(d.cursor)
	}
	return nil
}

func (m *dashboard) menuView(base string) string {
	d := m.menu
	w := min(74, m.width-6)
	items := m.options()
	n := min(m.height-8, 10)

	title := "Find a tool or action"
	prompt := "› " + d.query + "▏"
	if d.sorting {
		title = "Sort by"
		prompt = "S reverses order · Unknown last"
		n = min(n, len(items))

	}
	if d.themes {
		title = "Color schemes"
		prompt = "ARISE_TUI_THEME=" + palettes[d.cursor].name
		if !color.UseColor {
			prompt = "Color disabled by terminal settings"
		}
	}
	start := max(0, min(d.cursor-n/2, len(items)-n))
	lines := []string{m.terminalSection(w, title), m.accent(terminalCell(prompt, w))}
	for i := start; i < start+n; i++ {
		row := ""
		if i < len(items) {
			o := items[i]
			hint := m.muted(o.hint)
			if d.themes {
				t := terminalTheme(i)
				hint = t.accent("◆") + " " + t.positive("ready") + " " + t.warning("review") + " " + t.danger("blocked")
			}
			if ansi.StringWidth(hint) > w-18 {
				hint = ansi.Truncate(hint, w-18, "…")
			}
			width := w - ansi.StringWidth(hint) - 1
			prefix := "  "
			if i == d.cursor {
				prefix = "› "
			}
			label := terminalCell(prefix+reportText(o.name), width)
			if i == d.cursor {
				label = m.selected(label)
			}
			row = label + " " + hint
		} else if len(items) == 0 && i == start {
			row = m.warning("  No matching tools")
		}
		lines = append(lines, terminalCell(row, w))
	}
	move := "↑↓"
	if d.themes || d.sorting {
		move = "j/k"
	}
	lines = append(lines, m.keyLine("  ", move, "move", "Enter", "select", "Esc", "back"))
	style := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(0, 1).Width(w + 4)
	if m.palette().name != "mono" {
		style = style.BorderForeground(m.palette().accent.GetForeground())
	}
	box := style.Render(strings.Join(lines, "\n"))
	layer := lipgloss.NewLayer(box).X((m.width - lipgloss.Width(box)) / 2).Y((m.height - lipgloss.Height(box)) / 2).Z(1)
	return lipgloss.NewCompositor(lipgloss.NewLayer(base), layer).Render()
}

func (m *dashboard) statusTag(s string) string {
	switch s {
	case "binary", "selected", "clear", "installed", "on", "configured", "Review":
		return m.positive(s)
	case "no recipe", "broken", "blocked", "missing", "Rescue":
		return m.danger(s)
	case "USE diff", "index only", "indexed", "review", "attention", "former", "rebuild", "unknown", "orphan", "Watch":
		return m.warning(s)
	case "Explore", "proposed":
		return m.accent(s)
	}
	return m.muted(s)
}

func (p *deskPage) stacked() bool {
	if p.current() == nil {
		return false
	}
	switch p.request.name {
	case "bugs", "sets", "set-members", "retirement", "slots", "binaries", "binary-check", "overlay-plan", "pending", "pending-fixes", "decision", "tui", "rescue", "commands", "libraries", "library-members", "overlays", "python-cleaner", "perl-cleaner", "use", "flag", "alternatives":
		return true
	}
	return p.previewTarget().name != "" || p.showingDiff()
}

// Opt-in pointer navigation only changes focus and selection. It can never
// activate a row, mark news read, or confirm a configuration change.
func (m *dashboard) point(e tea.Mouse, wheel bool) {
	p := &m.page
	if !m.mouse || m.prompt != nil || m.menu != nil || m.confirm != nil || m.loading || m.help || p.search || m.width < 42 || m.height < 13 || e.Y < 3 || e.Y >= m.height-3 {
		return
	}
	room := m.pageRows()
	wide := m.width >= 84
	details := p.focus
	if wide {
		details = e.X >= min(54, m.width*2/5)
		if p.focus && p.showingDiff() {
			details = true
		}
	} else if !p.focus && p.stacked() {
		details = e.Y >= room+3
	}
	if wheel {
		if e.Button != tea.MouseWheelDown && e.Button != tea.MouseWheelUp {
			return
		}
		p.focus = details
		key := "down"
		if e.Button == tea.MouseWheelUp {
			key = "up"
		}
		for range 3 {
			p.move(key, room)
		}
	} else if e.Button == tea.MouseLeft {
		p.focus = details
		if details {
			return
		}
		start := max(0, min(p.cursor-room/2, len(p.visible)-room))
		if idx := start + e.Y - 3; idx < len(p.visible) {
			p.cursor = idx
			p.reset()
		}
	}
}
