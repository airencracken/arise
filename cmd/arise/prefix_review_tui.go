//go:build tui

package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/term"
)

// Keep detached-root reviews out of the dashboard's live-host navigation.
func prefixReview(ctx context.Context, cmd string, args []string) int {
	if *jsonOutput || *approvePlan != "" || *approvePlanSHA256 != "" || *savePlan != "" || !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		fmt.Fprintln(os.Stderr, "Use a terminal without JSON, approvals, or saved plans.")
		return 2
	}
	args = slices.DeleteFunc(slices.Clone(args), func(s string) bool { return s == "--tui" })
	var body string
	switch {
	case cmd == "rescue" && len(args) > 0 && args[0] == "plan":
		p, err := prefixRepair(ctx, args)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		body = prefixRepairText(p)
	case cmd == "doctor" && slices.Equal(args, []string{"rescue"}):
		r, err := diagnoseRescuePrefix(ctx, commandStatePath("/"), *vdbDir, targetPrefix())
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		body = rescueSummary(r, true)
	default:
		fmt.Fprintln(os.Stderr, "For Prefix review use doctor rescue --tui or rescue plan --tui.")
		return 2
	}
	_, err := tea.NewProgram(&prefixViewer{body: body, width: 80, height: 24}, tea.WithContext(ctx)).Run()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

type prefixViewer struct {
	body                  string
	width, height, offset int
}

func (m *prefixViewer) Init() tea.Cmd { return nil }
func (m *prefixViewer) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = v.Width, v.Height
	case tea.KeyPressMsg:
		switch v.String() {
		case "esc", "q", "ctrl+c":
			return m, tea.Quit
		case "j", "down":
			m.offset++
		case "k", "up":
			m.offset--
		case "pgdown":
			m.offset += max(1, m.height-3)
		case "pgup":
			m.offset -= max(1, m.height-3)
		case "g", "home":
			m.offset = 0
		case "G", "end":
			m.offset = len(m.body)
		}
	}
	return m, nil
}
func (m *prefixViewer) View() tea.View {
	w, h := max(1, m.width-1), max(1, m.height-3)
	lines := strings.Split(ansi.Wrap(strings.TrimSuffix(m.body, "\n"), w, "/"), "\n")
	m.offset = max(0, min(m.offset, len(lines)-h))
	head := ansi.Truncate("GENTOO PREFIX   /   READ ONLY", w, "")
	foot := ansi.Truncate(fmt.Sprintf("j/k scroll   g/G ends   q exit     %d/%d", min(len(lines), m.offset+h), len(lines)), w, "")
	v := tea.NewView(head + "\n\n" + strings.Join(lines[m.offset:min(len(lines), m.offset+h)], "\n") + "\n" + foot)
	v.AltScreen = true
	return v
}
