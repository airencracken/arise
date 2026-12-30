//go:build tui

package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type costJob struct {
	key    useEdit
	cancel context.CancelFunc
}

type costLabel struct {
	badge, summary, detail string
	blocked                bool
}

type costReady struct {
	job     *costJob
	label   costLabel
	preview explorePlan
}

// Cache labels and just one reversible trial. A full world plan per flag
// would make the cost of browsing proportional to flags times packages.
type costBrowser struct {
	active bool
	job    *costJob
	labels map[useEdit]costLabel
	last   *costReady
}

func (b *costBrowser) stop() {
	if b.job != nil {
		b.job.cancel()
		b.job = nil
	}
}

func (m *explorer) showCosts() bool {
	return m.cost.active && !m.searching && !m.detail && !m.help && m.fixes == nil && m.keywords == nil && len(m.groups) > 0
}

func (m *explorer) previewCost() tea.Cmd {
	b := &m.cost
	if !m.showCosts() || m.pending {
		b.stop()
		return nil
	}
	c := m.groups[m.group][m.row]
	if b.job != nil && b.job.key == c.key {
		return nil
	}
	b.stop()
	if _, ok := b.labels[c.key]; ok || c.lock != "" {
		return nil
	}
	ctx, cancel := context.WithCancel(m.ctx)
	job := &costJob{c.key, cancel}
	b.job = job
	s, before, draft := m.session, m.next, m.draft().use
	return func() tea.Msg {
		defer cancel()
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(110 * time.Millisecond):
		}
		t, err := s.flagTrial(ctx, before, draft, c)
		if err != nil {
			return nil
		}
		return costReady{job, trialLabel(before, t), t.Preview}
	}
}

func trialLabel(before explorePlan, t flagTrial) costLabel {
	l := costLabel{summary: t.summary(), blocked: !t.Preview.Verified, badge: "?"}
	if l.blocked {
		l.badge = "blocked"
		l.detail = "The current draft is unchanged."
		return l
	}
	if t.Delta != nil {
		l.badge = fmt.Sprintf("%+d", t.Delta.Builds)
	}
	// The current plan already shows existing warnings. Keep new risks
	// visible without hiding every dependency change on a damaged root.
	for _, warning := range t.Preview.Warnings {
		if !slices.Contains(before.Warnings, warning) {
			l.detail = "Warning  " + reportText(warning)
			return l
		}
	}
	var lines []string
	for _, change := range planChanges(before, t.Preview, true) {
		if strings.HasPrefix(change, "+ ") || strings.HasPrefix(change, "- ") {
			lines = append(lines, reportText(change))
		}
	}
	if len(lines) > 0 {
		l.detail = strings.Join(lines[:min(3, len(lines))], "   ")
	} else {
		l.detail = "Space toggles the flag. Estimates use package history."
	}
	return l
}

func (m *explorer) costLines() []string {
	c := m.groups[m.group][m.row]
	on, changed := m.draft().use[c.key]
	if !changed {
		on = c.on
	}
	label := " Enable " + reportText(c.key.flag)
	if on {
		label = " Disable " + reportText(c.key.flag)
	}
	if c.lock != "" {
		return []string{m.muted(" Profile " + c.lock + " this flag."), ""}
	}
	if m.pending {
		return []string{m.muted(" Waiting for draft…"), ""}
	}
	l, ok := m.cost.labels[c.key]
	if !ok {
		return []string{m.muted(label + "   Checking cost…"), ""}
	}
	if l.blocked {
		return []string{m.danger(label + "   " + l.summary), m.muted(" " + l.detail)}
	}
	summary := label + "   " + l.summary
	if ansi.StringWidth(summary) > m.width {
		summary = " " + l.summary
	}
	if ansi.StringWidth(summary) > m.width {
		a, b, found := strings.Cut(summary, "   Download ")
		if found {
			return []string{m.accent(a), m.muted(" Download " + b)}
		}
	}
	return []string{m.accent(summary), m.muted(" " + l.detail)}
}

// An exact, verified comparison can become the next preview instantly.
// All other edits use schedule, which invalidates this cache. Staging still
// goes through the independent Pending review against current system state.
func (m *explorer) swapCost() bool {
	b := &m.cost
	if !m.showCosts() || m.pending || b.last == nil || !b.last.preview.Verified || !m.next.Verified {
		return false
	}
	key := m.groups[m.group][m.row].key
	if key != b.last.job.key {
		return false
	}
	b.stop()
	m.serial++
	m.scroll = 0
	m.next, b.last.preview = b.last.preview, m.next
	m.refreshDetails()
	reverse := flagTrial{Preview: b.last.preview, Delta: planCostDelta(m.next, b.last.preview)}
	b.last.label = trialLabel(m.next, reverse)
	b.labels = map[useEdit]costLabel{key: b.last.label}
	return true
}
