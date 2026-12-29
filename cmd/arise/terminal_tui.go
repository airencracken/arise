//go:build tui

package main

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/airencracken/arise/internal/color"
)

// Keep selection, focus, and status legible on a monochrome rescue console.
var (
	terminalBrand     = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#092224")).Background(lipgloss.Color("#68dfc8"))
	terminalAccent    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("#63d4c5"))
	terminalSelection = lipgloss.NewStyle().Foreground(lipgloss.Color("#e2fff7")).Background(lipgloss.Color("#23545c")).Bold(true)
	terminalMuted     = lipgloss.NewStyle().Foreground(lipgloss.Color("#91a1b5"))
)

func paint(style lipgloss.Style, text string) string {
	if !color.UseColor {
		return text
	}
	return style.Render(text)
}

func terminalCell(s string, width int) string {
	s = ansi.Truncate(s, width, "…")
	return s + strings.Repeat(" ", max(0, width-ansi.StringWidth(s)))
}

func terminalTitle(width int, name, status string) string {
	logo := paint(terminalBrand, " ARISE ") + "  " + paint(terminalAccent, name)
	return terminalCell(logo, width-ansi.StringWidth(status)-1) + status
}

func terminalSection(width int, title string) string {
	label := " " + title + " "
	return paint(terminalAccent, label) + paint(terminalMuted, strings.Repeat("─", max(0, width-ansi.StringWidth(label))))
}

func terminalKeys(bindings ...string) string {
	var items []string
	for i := 0; i+1 < len(bindings); i += 2 {
		items = append(items, paint(terminalAccent, bindings[i])+" "+bindings[i+1])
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
