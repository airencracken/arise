//go:build tui

package main

import (
	"os"
	"strings"
	"unicode"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/airencracken/arise/internal/color"
)

// The terminal owns the canvas. Only the badge and selection set a background.
type palette struct {
	name                                                       string
	brand, accent, selection, muted, positive, warning, danger lipgloss.Style
}

func newPalette(name, ink, accent, selection, muted, positive, warning, danger string) palette {
	fg := func(hex string) lipgloss.Style { return lipgloss.NewStyle().Foreground(lipgloss.Color(hex)) }
	return palette{
		name: name, brand: fg(ink).Bold(true).Background(lipgloss.Color(accent)),
		accent: fg(accent).Bold(true), selection: fg("#ffffff").Background(lipgloss.Color(selection)).Bold(true),
		muted: fg(muted), positive: fg(positive).Bold(true), warning: fg(warning).Bold(true), danger: fg(danger).Bold(true),
	}
}

var palettes = []palette{
	newPalette("tide", "#092224", "#68dfc8", "#23545c", "#98acc3", "#a6e3a1", "#f6c478", "#ff838c"),
	newPalette("ember", "#25140c", "#ffaf67", "#783922", "#bca99c", "#c2e88b", "#ffda87", "#ff808b"),
	newPalette("iris", "#1f1233", "#c9acff", "#513883", "#aaa4c9", "#73dfcf", "#ffd580", "#ff88b7"),
	newPalette("paper", "#ffffff", "#2f467e", "#315b93", "#48586e", "#006446", "#884500", "#ad193d"),
	newPalette("fjord", "#051d32", "#7dcfff", "#254875", "#a1b6d4", "#7deac7", "#ffd787", "#ff8f9b"),
	newPalette("grove", "#132613", "#b5df79", "#315b3d", "#a4bca9", "#81ead5", "#ffce75", "#ff907d"),
	newPalette("neon", "#28102b", "#ff94e2", "#722768", "#bdb3db", "#75f5d3", "#f6ea81", "#ff8d97"),
	newPalette("linen", "#ffffff", "#803e19", "#72462e", "#675849", "#176245", "#764f00", "#a31d44"),
	{name: "mono"},
}

// The zero value uses the default palette. Never override NO_COLOR with a theme.
type terminalTheme int

func preferredTheme() terminalTheme {
	name := strings.ToLower(os.Getenv("ARISE_TUI_THEME"))
	for i, p := range palettes {
		if p.name == name {
			return terminalTheme(i)
		}
	}
	return 0
}

func (t *terminalTheme) cycle() { *t = (*t + 1) % terminalTheme(len(palettes)) }
func (t terminalTheme) palette() palette {
	if !color.UseColor {
		return palettes[len(palettes)-1]
	}
	return palettes[t]
}

func (t terminalTheme) themeLabel() string { return "Theme: " + t.palette().name }

func (t terminalTheme) paint(style lipgloss.Style, text string) string {
	if t.palette().name == "mono" {
		return text
	}
	return style.Render(text)
}

func (t terminalTheme) accent(s string) string   { return t.paint(t.palette().accent, s) }
func (t terminalTheme) selected(s string) string { return t.paint(t.palette().selection, s) }
func (t terminalTheme) muted(s string) string    { return t.paint(t.palette().muted, s) }
func (t terminalTheme) positive(s string) string { return t.paint(t.palette().positive, s) }
func (t terminalTheme) warning(s string) string  { return t.paint(t.palette().warning, s) }
func (t terminalTheme) danger(s string) string   { return t.paint(t.palette().danger, s) }

func terminalCell(s string, width int) string {
	s = ansi.Truncate(s, width, "…")
	return s + strings.Repeat(" ", max(0, width-ansi.StringWidth(s)))
}

func (t terminalTheme) terminalTitle(width int, name, status string) string {
	logo := t.paint(t.palette().brand, " ARISE ") + "  " + t.accent(name)
	return terminalCell(logo, width-ansi.StringWidth(status)-1) + " " + status
}

func (t terminalTheme) terminalSection(width int, title string) string {
	label := " " + title + " "
	return t.accent(label) + t.muted(strings.Repeat("─", max(0, width-ansi.StringWidth(label))))
}

func (t terminalTheme) terminalKeys(bindings ...string) string {
	return t.keyLine("   ", bindings...)
}

func (t terminalTheme) keyLine(gap string, bindings ...string) string {
	var items []string
	for i := 0; i+1 < len(bindings); i += 2 {
		items = append(items, t.accent(bindings[i])+" "+bindings[i+1])
	}
	return " " + strings.Join(items, gap)
}

func terminalFrame(lines []string, width, height int) string {
	lines = lines[:min(len(lines), height)]
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, width, "…")
	}
	return strings.Join(lines, "\n")
}

// A bracketed paste is always text. Never dispatch its characters as
// commands, including newlines, quit keys, and graph export shortcuts.
func appendQuery(query *string, text string) {
	remaining := 100 - utf8.RuneCountInString(*query)
	var b strings.Builder
	for _, r := range text {
		if remaining <= 0 {
			break
		}
		if unicode.IsPrint(r) {
			b.WriteRune(r)
			remaining--
		}
	}
	*query += b.String()
}

func editQuery(query *string, k string) bool {
	switch {
	case k == "backspace":
		_, n := utf8.DecodeLastRuneInString(*query)
		*query = (*query)[:len(*query)-n]
	case k == "ctrl+u":
		*query = ""
	case k == "space":
		appendQuery(query, " ")
	case utf8.RuneCountInString(k) == 1:
		appendQuery(query, k)
	default:
		return false
	}
	return true
}

func (t terminalTheme) searchLine(width int, q string, count string) string {
	w := max(2, width-ansi.StringWidth(count)-6)
	if size := ansi.StringWidth(q); size > w {
		q = ansi.TruncateLeft(q, size-w+1, "…")
	}
	return t.accent(" / ") + terminalCell(q+"▏", w+1) + " " + t.warning(count)
}

func (t terminalTheme) shortcuts(w, h int, title string, keys ...string) string {
	lines := []string{t.terminalTitle(w, title, "read-only"), t.terminalSection(w, "Keyboard shortcuts")}
	for i := 0; i < len(keys); i += 2 {
		lines = append(lines, " "+t.accent(terminalCell(keys[i], 12))+keys[i+1])
	}
	for len(lines) < h-1 {
		lines = append(lines, "")
	}
	lines = append(lines, t.terminalKeys("Esc", "back", "t", t.themeLabel(), "q", "quit"))
	return terminalFrame(lines, w, h)
}

// Only normalize navigation after text-entry and confirmation handlers.
// In particular, Ctrl+U still clears a query and ordinary letters type it.
func navigationKey(k string) string {
	switch k {
	case "j":
		return "down"
	case "k":
		return "up"
	case "J", "ctrl+f":
		return "pgdown"
	case "K", "ctrl+b":
		return "pgup"
	case "g":
		return "home"
	case "G":
		return "end"
	}
	return k
}

func movePosition(pos, limit, page int, k string) int {
	switch k {
	case "down":
		pos++
	case "up":
		pos--
	case "home":
		pos = 0
	case "end":
		pos = limit
	case "pgup":
		pos -= max(1, page)
	case "pgdown":
		pos += max(1, page)
	case "ctrl+u":
		pos -= max(1, page/2)
	case "ctrl+d":
		pos += max(1, page/2)
	}
	return max(0, min(pos, limit))
}
