//go:build tui

package main

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/airencracken/arise/internal/mergehistory"
)

var budgetDays = [...]int{7, 30, 90, 0}

type mergeBudget struct {
	period, cursor int
	byMedian       bool
	events         []mergehistory.Event
	rows           []mergehistory.Statistics
	total          int64
	timed          int
	first, last    time.Time
}

// Use local calendar dates so a daylight-saving change never splits a day.
// UTC here is only a label for the calendar date.
func historyDay(t time.Time) time.Time {
	y, m, d := t.Local().Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

func addTiming(a, b int64) int64 { return a + min(math.MaxInt64-a, max(b, 0)) }

func (b *mergeBudget) update(f monitorFrame) {
	var focus mergehistory.Statistics
	if b.cursor < len(b.rows) {
		focus = b.rows[b.cursor]
	}
	b.events = nil
	b.total, b.timed = 0, 0
	b.last = historyDay(f.at)
	days := budgetDays[b.period]
	b.first = b.last.AddDate(0, 0, 1-days)
	for _, e := range f.recent {
		date := historyDay(*e.FinishedAt)
		if date.After(b.last) {
			continue
		}
		if days > 0 && date.Before(b.first) {
			break
		}
		if days == 0 {
			if len(b.events) == 0 {
				b.last = date
			}
			b.first = date
		}
		b.events = append(b.events, e)
		if d := e.DurationSeconds; d != nil && *d >= 0 {
			b.total = addTiming(b.total, *d)
			b.timed++
		}
	}
	b.rows = mergehistory.Summarize(b.events)
	if b.byMedian {
		slices.SortStableFunc(b.rows, func(a, c mergehistory.Statistics) int {
			return cmp.Compare(c.MedianSeconds, a.MedianSeconds)
		})
	}
	b.cursor = 0
	for i, row := range b.rows {
		if row.Package == focus.Package && row.Root == focus.Root && row.Repository == focus.Repository {
			b.cursor = i
			break
		}
	}
}

func (m *mergeMonitor) budgetKey(key string) {
	if m.chart != nil || m.frame.err != nil || m.frame.at.IsZero() {
		return
	}
	if key == "b" {
		if m.budget != nil {
			m.budget = nil
			return
		}
		m.budget = &mergeBudget{period: 1}
		if len(m.frame.recent) > 0 && historyDay(*m.frame.recent[0].FinishedAt).Before(historyDay(m.frame.at).AddDate(0, 0, -29)) {
			m.budget.period = len(budgetDays) - 1
		}
	}
	b := m.budget
	if b == nil {
		return
	}
	switch key {
	case "s":
		b.byMedian = !b.byMedian
	case "left", "h", "[":
		b.period = (b.period + len(budgetDays) - 1) % len(budgetDays)
	case "right", "l", "]":
		b.period = (b.period + 1) % len(budgetDays)
	}
	b.rows = nil
	b.update(m.frame)
}

// Buckets represent the sum of whole merge durations by completion date.
// Never allocate an array proportional to the span of an untrusted log.
func (b *mergeBudget) histogram(width int) ([]int64, int64) {
	span := (b.last.Unix()-b.first.Unix())/86400 + 1
	values := make([]int64, min(int64(width), span))
	for _, e := range b.events {
		if d := e.DurationSeconds; d != nil {
			day := (historyDay(*e.FinishedAt).Unix() - b.first.Unix()) / 86400
			i := day * int64(len(values)) / span
			values[i] = addTiming(values[i], *d)
		}
	}
	return values, slices.Max(values)
}

func (m *mergeMonitor) activityRows(height int) []string {
	b, w := m.budget, m.width
	v, peak := b.histogram(w - 4)
	stride := min(8, (w-4)/len(v))
	const blocks = " ▁▂▃▄▅▆▇█"
	levels := []rune(blocks)
	var lines []string
	for y := height - 1; y >= 0; y-- {
		var row strings.Builder
		row.WriteString("  ")
		for _, s := range v {
			n := int(math.Ceil(float64(s) / float64(max(1, peak)) * float64(8*height)))
			bar := strings.Repeat(string(levels[min(8, max(0, n-8*y))]), max(1, stride-1))
			if s == peak && peak > 0 {
				bar = m.positive(bar)
			} else if s == 0 && y == 0 {
				bar = m.muted(strings.Repeat("·", max(1, stride-1)))
			} else {
				bar = m.accent(bar)
			}
			row.WriteString(bar)
			if stride > 1 {
				row.WriteByte(' ')
			}
		}
		lines = append(lines, row.String())
	}
	dates := b.first.Format("02 Jan 06") + "  →  " + b.last.Format("02 Jan 06")
	label := "Daily totals"
	if int64(len(v)) < (b.last.Unix()-b.first.Unix())/86400+1 {
		label = "Grouped days"
	}
	lines = append(lines, m.muted("  "+dates+"    "+label+"    Peak "+compactHistoryDuration(peak)))
	return lines
}

func (m *mergeMonitor) budgetRow(r mergehistory.Statistics, focus bool) string {
	b := m.budget
	label := r.Package
	if r.Repository != "" {
		label += "::" + r.Repository
	}
	if r.Root != "/" {
		label += "  " + r.Root
	}
	share := float64(r.TotalSeconds) / float64(max(1, b.total))
	metric := "unknown"
	if r.Samples > 0 {
		metric = compactHistoryDuration(r.TotalSeconds)
		if b.byMedian {
			metric = compactEstimate(r.MedianSeconds)
		}
	}
	tail := fmt.Sprintf("%5d %14s", r.Samples, metric)
	if m.width >= 64 {
		size := min(30, (m.width-40)/2)
		bar, percent := strings.Repeat(" ", size), "      —"
		if r.Samples > 0 && b.total > 0 {
			bar = m.durationBar(&r.TotalSeconds, b.total, size)
			percent = fmt.Sprintf(" %5.1f%%", 100*share)
		}
		tail = bar + percent + tail
	}
	prefix := "  "
	if focus {
		prefix = "> "
	}
	name := terminalCell(prefix+reportText(label), m.width-ansi.StringWidth(tail)-1)
	if focus {
		name = m.terminalTheme.selected(name)
	}
	return name + " " + tail
}

func (m *mergeMonitor) renderBudget() string {
	b, w, h := m.budget, m.width, m.height
	var ranges []string
	for i, label := range []string{"7d", "30d", "90d", "All"} {
		if i == b.period {
			label = m.terminalTheme.selected("[" + label + "]")
		}
		ranges = append(ranges, label)
	}
	lines := []string{m.terminalTitle(w, "MERGE TIME", strings.Join(ranges, "  ")),
		" " + m.positive(compactHistoryDuration(b.total)) + fmt.Sprintf("   %d/%d timed   %d packages", b.timed, len(b.events), len(b.rows)),
		m.muted(" Merge totals include overlapping jobs.")}
	if len(b.rows) == 0 {
		lines = append(lines, " No completions here. Use h/l to change range.")
	} else {
		lines = append(lines, m.activityRows(min(5, max(1, h/5-1)))...)
		order := "Total"
		if b.byMedian {
			order = "Median"
		}
		header := "Runs          " + order
		if w >= 64 {
			header = "Time share     " + header
		}
		lines = append(lines, m.accent(terminalCell(fmt.Sprintf(" Package   %d/%d", b.cursor+1, len(b.rows)), w-len(header)-1)+header))
		room := h - len(lines) - 2
		start := max(0, min(b.cursor-room/2, len(b.rows)-room))
		for i := start; i < min(start+room, len(b.rows)); i++ {
			lines = append(lines, m.budgetRow(b.rows[i], i == b.cursor))
		}
	}
	for len(lines) < h-2 {
		lines = append(lines, "")
	}
	lines = append(lines, m.terminalKeys("h/l", "range", "s", "sort", "j/k", "move", "Enter", "chart"), m.terminalKeys("Esc", "live", "t", m.palette().name, "q", "quit"))
	return terminalFrame(lines, w, h)
}
