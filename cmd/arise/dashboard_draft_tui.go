//go:build tui

package main

import (
	"context"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
)

type draftPrompt struct {
	compare bool
	save    bool
	name    string
	names   []string
	cursor  int
}

func (m *dashboard) promptDraft(save bool) {
	if save {
		if *pretend || len(m.queue.current()) == 0 {
			m.notice = "Saving requires staged requests and a session without --pretend."
			return
		}
		m.prompt = &draftPrompt{save: true}
		return
	}
	names, err := listDrafts()
	if err != nil {
		m.notice = err.Error()
		return
	}
	if len(names) == 0 {
		m.notice = "No drafts yet. Stage requests and press w to save."
		return
	}
	m.prompt = &draftPrompt{names: names}
}

func (p *draftPrompt) matches() []string {
	var matches []string
	for _, name := range p.names {
		if strings.HasPrefix(name, p.name) {
			matches = append(matches, name)
		}
	}
	return matches
}

func (m *dashboard) draftFooter() []string {
	p := m.prompt
	if p.save {
		return []string{" Save requests as a new draft", m.searchLine(m.width, p.name, ""), " Enter save   Esc cancel"}
	}
	matches := p.matches()
	selected := "No matches"
	if len(matches) > 0 {
		selected = fmt.Sprintf("%d/%d  %s", p.cursor+1, len(matches), matches[p.cursor])
	}
	if p.compare {
		return []string{m.accent(" Compare with   ") + selected, m.searchLine(m.width, p.name, ""), " ↑/↓ choose   Enter compare   Esc cancel"}
	}
	return []string{m.accent(" Open draft   ") + selected, m.searchLine(m.width, p.name, ""), " ↑/↓ choose   Enter open   Esc cancel"}
}

func (m *dashboard) draftKey(k string) tea.Cmd {
	p := m.prompt
	switch k {
	case "esc":
		m.prompt = nil
	case "down", "up":
		if n := len(p.matches()); n > 0 {
			step := 1
			if k == "up" {
				step = -1
			}
			p.cursor = (p.cursor + step + n) % n
		}
	case "enter":
		if p.save {
			m.prompt = nil
			if err := saveDraft(p.name, m.queue.current()); err != nil {
				m.notice = err.Error()
			} else {
				m.notice = "Saved draft " + p.name + ". Press o to reopen."
			}
			return nil
		}
		matches := p.matches()
		if len(matches) == 0 {
			return nil
		}
		m.prompt = nil
		name := matches[p.cursor]
		if p.compare {
			return m.open(screenRequest{name: "compare", arg: name})
		}
		if len(m.queue.current()) != 0 {
			m.confirm = &screenRequest{name: "draft", arg: name}
			return nil
		}
		return m.reopenDraft(name)
	default:
		if editQuery(&p.name, k) {
			p.cursor = 0
		}
	}
	return nil
}

func (m *dashboard) reopenDraft(name string) tea.Cmd {
	set, err := loadDraft(name)
	if err != nil {
		m.notice = err.Error()
		return nil
	}
	m.queue.record(set)
	return m.refreshPending()
}

func (m *dashboard) compareRequest() tea.Cmd {
	row := m.page.current()
	cp := ""
	if row != nil {
		cp = row.id
	}
	if cp == "" && len(m.queue.current()) == 1 {
		for key := range m.queue.current() {
			cp = key
		}
	}
	if cp == "" || m.queue.result == nil || m.queue.result.problem != "" {
		m.notice = "Wait for a verified review, then select an install or update request at the top."
		return nil
	}
	return m.open(screenRequest{name: "decision", arg: cp})
}

func decisionPage(ctx context.Context, set pendingSet, cp string) (deskPage, error) {
	diff, err := compareRequests(ctx, set, cp)
	if err != nil {
		return deskPage{}, err
	}
	p := deskPage{title: "WITHOUT " + diff.Without, summary: diff.summary()}
	p.add("Build comparison", "review", diff.text()+"\n\nEsc returns to the unchanged requests.")
	for i, builds := range [][]decisionBuild{diff.Dropped, diff.Added} {
		for _, b := range builds {
			tag := "dropped"
			if i == 1 {
				tag = "added"
			}
			a := b.Action
			p.add(a.CPV, tag, fmt.Sprintf("# %s:%s::%s  %s\n%s\n\nUSE enabled   %s\nUSE disabled   %s", a.CPV, a.Slot, a.Repository, a.Domain, a.Reason, strings.Join(a.UseEnabled, " "), strings.Join(a.UseDisabled, " ")))
		}
	}
	return p, nil
}

func comparePage(ctx context.Context, set pendingSet, req screenRequest) (deskPage, error) {
	c, err := compareDrafts(ctx, req.flag, req.arg, set)
	if err != nil {
		return deskPage{}, err
	}
	p := deskPage{title: "COMPARE DRAFTS", summary: c.Left.Name + " vs " + c.Right.Name}
	p.add("Side by side", "cost", c.table())
	for _, d := range []draftSide{c.Left, c.Right} {
		p.add(d.Name, reportCount(len(d.Only), "unique build"), d.text())
	}
	return p, nil
}
