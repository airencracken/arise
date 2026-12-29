//go:build tui

package main

import (
	"os"
	"strings"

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
	return terminalCell(logo, width-ansi.StringWidth(status)-1) + status
}

func (t terminalTheme) terminalSection(width int, title string) string {
	label := " " + title + " "
	return t.accent(label) + t.muted(strings.Repeat("─", max(0, width-ansi.StringWidth(label))))
}

func (t terminalTheme) terminalKeys(bindings ...string) string {
	var items []string
	for i := 0; i+1 < len(bindings); i += 2 {
		items = append(items, t.accent(bindings[i])+" "+bindings[i+1])
	}
	return " " + strings.Join(items, "   ")
}

func terminalFrame(lines []string, width, height int) string {
	lines = lines[:min(len(lines), height)]
	for i, line := range lines {
		lines[i] = ansi.Truncate(line, width, "…")
	}
	return strings.Join(lines, "\n")
}
