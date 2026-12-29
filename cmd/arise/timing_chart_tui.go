//go:build tui

package main

import (
	"fmt"
	"math"
	"strings"

	"github.com/airencracken/arise/internal/mergehistory"
)

// Keep source versions together, but never combine timings from different
// roots or repositories. The newest completion comes first in the table.
type timingChart struct {
	pkg, repository, root string
	events                []mergehistory.Event
	peak                  int64
	offset                int
}

func (m *mergeMonitor) chartEvents() []mergehistory.Event {
	if m.budget != nil {
		return m.budget.events
	}
	return m.frame.recent
}

func (m *mergeMonitor) toggleChart() {
	if m.chart != nil {
		m.chart = nil
		return
	}
	f := m.frame
	if f.err != nil {
		return
	}
	var c timingChart
	switch {
	case m.budget != nil:
		if len(m.budget.rows) == 0 {
			return
		}
		r := m.budget.rows[m.budget.cursor]
		c.pkg, c.repository, c.root = r.Package, r.Repository, r.Root
	case !m.history && len(f.jobs) > 0:
		j := f.jobs[m.selected]
		c.pkg, c.repository, c.root = j.Package, j.Repository, j.Root
	case len(f.recent) > 0:
		e := f.recent[m.offset]
		c.pkg, c.repository, c.root = e.Package, e.Repository, e.Root
	default:
		return
	}
	c.update(m.chartEvents())
	m.chart = &c
}

func (c *timingChart) update(entries []mergehistory.Event) {
	var anchor *mergehistory.Event
	if c.offset > 0 && c.offset < len(c.events) {
		e := c.events[c.offset]
		anchor = &e
	}
	c.events = c.events[:0]
	for _, e := range entries {
		if e.Package == c.pkg && e.Repository == c.repository && e.Root == c.root {
			c.events = append(c.events, e)
		}
	}
	if anchor != nil {
		c.offset = max(0, completionIndex(c.events, *anchor))
	}
	c.peak = maxTiming(c.events)
	c.scroll(0)
}

func (c *timingChart) scroll(step int) {
	c.offset = max(0, min(c.offset+step, len(c.events)-1))
}

func maxTiming(events []mergehistory.Event) int64 {
	var peak int64
	for _, e := range events {
		if e.DurationSeconds != nil {
			peak = max(peak, *e.DurationSeconds)
		}
	}
	return peak
}

func (t terminalTheme) durationBar(seconds *int64, peak int64, width int) string {
	if seconds == nil || *seconds < 0 {
		return strings.Repeat(" ", width)
	}
	n := 0
	if peak > 0 {
		n = min(width, int(math.Ceil(float64(*seconds)/float64(peak)*float64(width))))
	}
	return t.accent(strings.Repeat("━", n)) + t.muted(strings.Repeat("·", width-n))
}

func (t terminalTheme) completionRow(width int, e mergehistory.Event, peak int64, focus bool) string {
	marker := " "
	if focus {
		marker = t.accent(">")
	}
	stamp := e.FinishedAt.Local().Format("Jan 02 15:04")
	if width < 64 {
		stamp = e.FinishedAt.Local().Format("Jan 02")
	}
	duration := "unknown"
	if e.DurationSeconds != nil {
		duration = compactHistoryDuration(*e.DurationSeconds)
	}
	bar := ""
	if width >= 64 {
		length := min(36, width/4)
		bar = t.durationBar(e.DurationSeconds, peak, length) + "  "
		width -= length + 2
	}
	label := terminalCell(reportText(e.CPV), width-len(stamp)-17)
	if focus {
		label = t.selected(label)
	}
	return marker + t.muted(stamp+"  ") + label + bar + fmt.Sprintf("%13s", duration)
}

// Missing durations have a gap rather than a zero-height measurement.
func timingTrend(events []mergehistory.Event, peak int64) string {
	const heights = "▁▂▃▄▅▆▇█"
	runes := []rune(heights)
	var b strings.Builder
	for i := len(events) - 1; i >= 0; i-- {
		d := events[i].DurationSeconds
		if d == nil || *d < 0 {
			b.WriteByte(' ')
			continue
		}
		level := float64(*d) / float64(max(1, peak))
		b.WriteRune(runes[min(7, int(math.Round(level*7)))])
	}
	return b.String()
}

func (m *mergeMonitor) renderChart() string {
	c := m.chart
	w, h := m.width, m.height
	label := c.pkg
	if c.repository != "" {
		label += "::" + c.repository
	}
	root := c.root
	if root == "" {
		root = "unknown"
	}
	lines := []string{m.terminalTitle(w, "MERGE TIMES", m.monitorClock(m.frame)), m.accent(" "+reportText(label)) + "   " + m.muted("root "+reportText(root))}
	if len(c.events) == 0 {
		lines = append(lines, " No matching completed merges yet.")
	} else {
		s := mergehistory.Summarize(c.events)[0]
		lines = append(lines, fmt.Sprintf(" %d timed / %d completed", s.Samples, s.Completed))
		if s.Samples > 0 {
			lines = append(lines, " Median  "+m.positive(compactEstimate(s.MedianSeconds))+"    P90  "+compactHistoryDuration(s.P90Seconds))
			n := min(w-4, len(c.events))
			lines = append(lines, m.terminalSection(w, fmt.Sprintf("Last %d   oldest to newest", n)),
				"  "+m.accent(timingTrend(c.events[:n], c.peak)),
				m.muted(" Scale   0 to "+compactHistoryDuration(c.peak)))
		}
		lines = append(lines, m.terminalSection(w, fmt.Sprintf("By version   %d of %d", c.offset+1, len(c.events))))
		for _, e := range c.events[c.offset:min(len(c.events), c.offset+h-len(lines)-1)] {
			lines = append(lines, m.completionRow(w, e, c.peak, false))
		}
	}
	for len(lines) < h-1 {
		lines = append(lines, "")
	}
	lines = append(lines, m.terminalKeys("Esc", "back", "?", "help", "q", "quit", "t", m.palette().name, "j/k", "scroll"))
	return terminalFrame(lines, w, h)
}
