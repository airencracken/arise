//go:build tui

package main

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// Keyword trials have no route into Pending. A new selection invalidates
// both the old result and any solve still running against the same session.
type keywordPicker struct {
	rows                 []keywordChoice
	index, scroll, limit int
	job                  *keywordJob
	plan                 *explorePlan
	lines                []string
	wrapped              []planRow
	width, page          int
}
type keywordJob struct{ cancel context.CancelFunc }
type keywordReady struct {
	job  *keywordJob
	plan explorePlan
}

func (p *keywordPicker) reset() {
	if p.job != nil {
		p.job.cancel()
	}
	p.plan, p.job, p.lines, p.scroll = nil, nil, nil, 0
	p.wrapped, p.width, p.limit = nil, 0, 0
}

func (m *explorer) keywordKey(k string) tea.Cmd {
	p := m.keywords
	switch k {
	case "q", "esc", "v", "ctrl+c":
		p.reset()
		m.keywords = nil
		if k == "ctrl+c" {
			return tea.Quit
		}
	case "j", "k", "up", "down", "home", "end", "g", "G":
		next := movePosition(p.index, len(p.rows)-1, 1, navigationKey(k))
		if next != p.index {
			p.reset()
			p.index = next
		}
	case "space", " ", "enter":
		c := p.rows[p.index]
		if p.job != nil || p.plan != nil {
			p.reset()
			return nil
		}
		if c.Trial == "" {
			return nil
		}
		ctx, cancel := context.WithCancel(m.ctx)
		job := &keywordJob{cancel}
		p.job = job
		session, draft := m.session, m.draft().use
		return func() tea.Msg {
			plan := session.tryKeyword(ctx, draft, c)
			if ctx.Err() != nil {
				return nil
			}
			return keywordReady{job, plan}
		}
	default:
		p.scroll = movePosition(p.scroll, p.limit, p.page, navigationKey(k))
	}
	return nil
}

func (m *explorer) receiveKeyword(msg keywordReady) {
	p := m.keywords
	if p == nil || p.job != msg.job {
		return
	}
	p.reset()
	p.plan = &msg.plan
	if !msg.plan.Verified {
		p.lines = []string{"Blocked  " + msg.plan.Problem}
		return
	}
	p.lines = planChanges(m.next, msg.plan, true)
	for _, w := range msg.plan.Warnings {
		p.lines = append(p.lines, "Warning  "+w)
	}
	for _, a := range msg.plan.Uninstall {
		p.lines = append(p.lines, "- "+a.Action+" "+a.CPV)
	}
	for _, a := range msg.plan.Actions {
		p.lines = append(p.lines, "  "+a.Action+" "+a.CPV)
	}
}

func (m *explorer) renderKeywords() string {
	p, w, h := m.keywords, m.width, m.height
	c := p.rows[p.index]
	arch := reportText(m.session.cfg.PortageConfig.MakeConf["ARCH"])
	lines := []string{m.terminalTitle(w, "KEYWORDS", fmt.Sprintf("%s   %d/%d   read-only", arch, p.index+1, len(p.rows)))}
	count := min(len(p.rows), 5, max(1, h-15))
	first := max(0, min(p.index-count/2, len(p.rows)-count))
	for i := first; i < first+count; i++ {
		row := p.rows[i]
		label := reportText(row.Recipe)
		if w >= 70 {
			label = terminalCell(label, w-30) + "  " + reportText(row.Status)
		}
		if i == p.index {
			lines = append(lines, m.accent(" > "+label))
		} else {
			lines = append(lines, m.muted("   "+label))
		}
	}
	status := " Slot " + reportText(c.Slot)
	if w < 70 {
		status += "   " + reportText(c.Status)
	}
	if c.Trial != "" {
		status += "   Try " + reportText(c.Trial)
	}
	lines = append(lines, m.warning(status))
	if p.job != nil {
		lines = append(lines, m.warning(" Resolving trial…"))
	}
	if p.plan != nil {
		if w >= 72 {
			lines = append(lines, m.muted(m.columns("", "Builds", "Removals", "Download   known", "Serial time   known")))
		}
		lines = append(lines, m.planLine("Current", m.next, false), m.planLine("Trial", *p.plan, false))
	}
	if p.width != w {
		body := append(p.lines, c.differences(), "KEYWORDS  "+strings.Join(c.Keywords, " "))
		p.wrapped = wrapPlanRows(body, w-2)
		p.width = w
	}
	p.page = h - len(lines) - 2
	p.limit = max(0, len(p.wrapped)-p.page)
	p.scroll = min(p.scroll, p.limit)
	for _, row := range p.wrapped[p.scroll:min(len(p.wrapped), p.scroll+p.page)] {
		lines = append(lines, " "+m.styleDetail(row.source, row.text))
	}
	for len(lines) < h-2 {
		lines = append(lines, "")
	}
	info := " Keyword trial unavailable for this recipe."
	if c.Trial != "" {
		info = " Space tries " + c.Trial + " on this recipe only."
	}
	if p.job != nil || p.plan != nil {
		info = " Space restores the original preview."
	}
	lines = append(lines, m.muted(info), m.keyLine("  ", "j/k", "version", "J/K", "scroll", "Esc", "back"))
	return terminalFrame(lines, w, h)
}
