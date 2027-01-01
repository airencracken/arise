//go:build tui

package main

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type fixPicker struct {
	cancel                  context.CancelFunc
	report                  *fixReport
	selected, scroll, limit int
}

type fixesReady struct {
	job    *fixPicker
	report fixReport
}

func (m *explorer) findFixes() tea.Cmd {
	if m.pending || m.next.Problem == "" {
		return nil
	}
	ctx, cancel := context.WithCancel(m.ctx)
	job := &fixPicker{cancel: cancel}
	m.fixes = job
	session, groups, current, draft := m.session, m.groups, m.next, m.draft().use
	return func() tea.Msg {
		report, err := session.checkFixes(ctx, groups, current, draft)
		if err != nil {
			return nil
		}
		return fixesReady{job, report}
	}
}

func (m *explorer) fixKey(k string) tea.Cmd {
	p := m.fixes
	if k == "esc" || k == "f" || k == "q" || k == "ctrl+c" {
		p.cancel()
		m.fixes = nil
		if k == "ctrl+c" {
			return tea.Quit
		}
		return nil
	}
	if p.report != nil && p.report.KeywordRepair != nil {
		p.scroll = movePosition(p.scroll, p.limit, max(1, m.height-6), navigationKey(k))
		return nil
	}
	if p.report == nil || len(p.report.Fixes) == 0 {
		return nil
	}
	switch k {
	case "enter":
		edit := m.draft()
		edit.use = p.report.Fixes[p.selected].draft
		p.cancel()
		m.fixes = nil
		m.edits = append(m.edits[:m.index+1], edit)
		m.index++
		m.detail = true
		return m.schedule()
	case "j", "down", "l", "right", "k", "up", "h", "left":
		step := 1
		if k == "k" || k == "up" || k == "h" || k == "left" {
			step = -1
		}
		n := len(p.report.Fixes)
		p.selected = (p.selected + n + step) % n
		p.scroll = 0
	default:
		p.scroll = movePosition(p.scroll, p.limit, max(1, m.height-6), navigationKey(k))
	}
	return nil
}

func (m *explorer) renderFixes() string {
	p, w, h := m.fixes, m.width, m.height
	lines := []string{m.terminalTitle(w, "CONFLICT FIXES", "read-only"), " " + reportText(m.session.target)}
	if p.report == nil {
		return terminalFrame(append(lines, m.warning(" Checking alternatives…"), m.terminalKeys("Esc", "cancel")), w, h)
	}
	lines = append(lines, m.muted(" "+p.report.status()))
	if p.report.KeywordRepair != nil {
		body := strings.Split(ansi.Wrap(p.report.keywordReview(), max(1, w-2), " "), "\n")
		rows := max(1, h-len(lines)-1)
		p.limit = max(0, len(body)-rows)
		p.scroll = min(p.scroll, p.limit)
		lines = append(lines, body[p.scroll:min(len(body), p.scroll+rows)]...)
		lines = append(lines, m.terminalKeys("J/K", "scroll", "Esc", "back without editing"))
		return terminalFrame(lines, w, h)
	}
	if len(p.report.Fixes) == 0 {
		lines = append(lines, m.warning(" No verified USE-only change found."), m.terminalKeys("Esc", "back to the blocked plan"))
		return terminalFrame(lines, w, h)
	}
	f := p.report.Fixes[p.selected]
	lines = append(lines, m.terminalSection(w, fmt.Sprintf("Option %d/%d   %s   0 removals", p.selected+1, len(p.report.Fixes), reportCount(f.Builds, "build"))))
	var body []string
	add := func(line string, style func(string) string) {
		for _, part := range strings.Split(ansi.Wrap(reportText(line), w-2, "/"), "\n") {
			body = append(body, " "+style(part))
		}
	}
	add(f.Summary, m.accent)
	for _, line := range f.Changes {
		add(line, m.positive)
	}
	for _, warning := range f.Warnings {
		add("Warning  "+warning, m.warning)
	}
	add("Blocked by", m.muted)
	for _, line := range strings.Split(p.report.Problem, "\n") {
		add(line, m.danger)
	}
	rows := h - len(lines) - 2
	p.limit = max(0, len(body)-rows)
	p.scroll = min(p.scroll, p.limit)
	lines = append(lines, body[p.scroll:min(len(body), p.scroll+rows)]...)
	for len(lines) < h-2 {
		lines = append(lines, "")
	}
	lines = append(lines, m.muted(" J/K scroll · u undoes a trial in Explore"), m.keyLine("  ", "j/k", "option", "Enter", "try", "Esc", "back"))
	return terminalFrame(lines, w, h)
}
