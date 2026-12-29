//go:build tui

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/term"

	"github.com/airencracken/arise/internal/mergehistory"
)

func runMonitor(ctx context.Context, out, diag io.Writer, proc string, logs, patterns []string, opts mergehistory.EstimateOptions) int {
	if out != os.Stdout || !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
		fmt.Fprintln(diag, "history --tui needs a terminal. Use 'arise --json history current' for a single report.")
		return 2
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	source := &monitorSource{proc: proc, logs: logs, patterns: patterns, opts: opts}
	m := &mergeMonitor{terminalTheme: preferredTheme(), ctx: ctx, source: source, width: 80, height: 24}
	if _, err := tea.NewProgram(m, tea.WithContext(ctx)).Run(); err != nil {
		fmt.Fprintln(diag, "history:", err)
		return 1
	}
	return 0
}

// Only one refresh runs at a time. Never reuse evidence of live writers.
type monitorSource struct {
	proc           string
	logs, patterns []string
	opts           mergehistory.EstimateOptions
	files          []os.FileInfo
	events, recent []mergehistory.Event
}

func sameTimingLog(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

func (s *monitorSource) read(ctx context.Context) error {
	files := make([]os.FileInfo, len(s.logs))
	for i, path := range s.logs {
		info, err := os.Stat(path)
		if err != nil {
			return err
		}
		files[i] = info
	}
	if slices.EqualFunc(files, s.files, sameTimingLog) {
		return nil
	}
	r, err := mergehistory.Read(ctx, s.logs)
	if err != nil {
		return err
	}
	// Keep old slices immutable while Bubble Tea renders the previous frame.
	s.files, s.events = files, r.Events
	s.recent = recentMerges(r.Events, s.patterns)
	return nil
}

func recentMerges(events []mergehistory.Event, patterns []string) []mergehistory.Event {
	var done []mergehistory.Event
	for _, e := range events {
		if e.Kind == "merge" && e.Status == "completed" && e.FinishedAt != nil && historyMatches(e, patterns) {
			done = append(done, e)
		}
	}
	// Parallel builds can finish in a different order from their starts.
	slices.SortStableFunc(done, func(a, b mergehistory.Event) int { return b.FinishedAt.Compare(*a.FinishedAt) })
	return done
}

type monitorFrame struct {
	at      time.Time
	jobs    []mergehistory.Current
	recent  []mergehistory.Event
	load    string
	limited bool
	err     error
}

func (s *monitorSource) sample(ctx context.Context, at time.Time) monitorFrame {
	frame := monitorFrame{at: at, load: currentLoadAverages()}
	if err := s.read(ctx); err != nil {
		frame.err = err
		return frame
	}
	frame.recent = s.recent
	jobs, limited, err := mergehistory.CurrentMerges(ctx, s.proc, s.events, at, s.opts)
	frame.limited, frame.err = limited, err
	for _, job := range jobs {
		if historyMatches(mergehistory.Event{Package: job.Package, CPV: job.CPV}, s.patterns) {
			frame.jobs = append(frame.jobs, job)
		}
	}
	return frame
}

type mergeMonitor struct {
	terminalTheme
	ctx              context.Context
	source           *monitorSource
	width, height    int
	frame            monitorFrame
	selected, offset int
	history          bool
	chart            *timingChart
	budget           *mergeBudget
	help             bool
	find             *monitorFind
}

func (m *mergeMonitor) refresh(delay time.Duration) tea.Cmd {
	return func() tea.Msg {
		select {
		case <-m.ctx.Done():
			return nil
		case now := <-time.After(delay):
			return m.source.sample(m.ctx, now)
		}
	}
}
func (m *mergeMonitor) Init() tea.Cmd { return m.refresh(0) }

func (m *mergeMonitor) trackJob(f monitorFrame) {
	if m.selected < len(m.frame.jobs) {
		job := m.frame.jobs[m.selected]
		for i, next := range f.jobs {
			if next.CPV == job.CPV && next.Repository == job.Repository && next.Root == job.Root && next.Started.Equal(job.Started) {
				m.selected = i
				break
			}
		}
	}
}

func (m *mergeMonitor) accept(f monitorFrame) {
	m.trackJob(f)
	changed := !sameCompletions(m.frame.recent, f.recent) || (m.budget != nil && historyDay(f.at) != historyDay(m.frame.at))
	var restore func()
	if changed && m.find != nil {
		restore = m.findAnchor()
	}
	if changed && (m.history || m.offset > 0) && m.offset < len(m.frame.recent) {
		m.offset = max(0, completionIndex(f.recent, m.frame.recent[m.offset]))
	}
	if m.budget != nil && changed {
		m.budget.update(f)
	}
	m.frame = f
	m.move(0)
	if changed && m.find != nil {
		m.findRows()
		if restore != nil {
			restore()
		}
	}
	if changed && m.chart != nil {
		m.chart.update(m.chartEvents())
	}
}

func (m *mergeMonitor) move(step int) {
	if m.chart != nil && step != 0 {
		m.chart.scroll(step)
		return
	}
	if m.budget != nil && step != 0 {
		m.budget.cursor = max(0, min(len(m.budget.rows)-1, m.budget.cursor+step))
		return
	}
	if m.history || len(m.frame.jobs) == 0 {
		m.offset += step
	} else {
		m.selected += step
	}
	m.selected = max(0, min(m.selected, len(m.frame.jobs)-1))
	m.offset = max(0, min(m.offset, len(m.frame.recent)-1))
}

func (m *mergeMonitor) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = v.Width, v.Height
	case monitorFrame:
		m.accept(v)
		return m, m.refresh(2 * time.Second)
	case tea.PasteMsg:
		if m.find != nil {
			appendQuery(&m.find.query, v.Content)
			m.find.hit = 0
			m.findRows()
		}
	case tea.KeyPressMsg:
		k := v.String()
		switch {
		case k == "ctrl+c":
			return m, tea.Quit
		case m.find != nil:
			m.findKey(k)
			return m, nil
		case k == "?" || (m.help && k == "esc"):
			m.help = !m.help
			return m, nil
		case m.help && k != "q" && k != "t":
			return m, nil
		}
		switch k {
		case "/":
			if m.chart == nil && m.frame.err == nil {
				m.find = &monitorFind{}
			}
		case "b", "s", "h", "l", "left", "right", "[", "]":
			m.budgetKey(k)
		case "t":
			m.cycle()
		case "enter":
			m.toggleChart()
		case "esc":
			switch {
			case m.chart != nil:
				m.chart = nil
			case m.budget != nil:
				m.budget = nil
			default:
				return m, tea.Quit
			}
		case "q":
			return m, tea.Quit
		case "tab":
			m.budget = nil
			m.chart = nil
			m.history = !m.history
		case "j", "down":
			m.move(1)
		case "k", "up":
			m.move(-1)
		case "home":
			if m.chart != nil {
				m.chart.offset = 0
			} else if m.budget != nil {
				m.budget.cursor = 0
			} else {
				m.offset, m.selected = 0, 0
			}
		case "pgdown":
			m.move(max(1, m.height/2))
		case "pgup":
			m.move(-max(1, m.height/2))
		}
	}
	return m, nil
}

func (m *mergeMonitor) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	return v
}

func (m *mergeMonitor) render() string {
	w, h := m.width, m.height
	if w < 42 || h < 14 {
		return ansi.Truncate("Resize to 42x14 or larger. q quits", max(w, 0), "")
	}
	if m.help {
		return m.shortcuts(w, h, "HISTORY",
			"Tab", "Active or completed jobs",
			"/", "Find completion or package",
			"j/k", "Move through rows",
			"PgUp/PgDn", "Move half a screen",
			"Home", "Return to the top",
			"Enter", "Open or close timing chart",
			"b", "Merge time dashboard",
			"h/l", "Dashboard date range",
			"s", "Sort by total or median",
			"Esc", "Back one screen",
		)
	}
	if m.find != nil {
		return m.renderFind()
	}
	f := m.frame
	if m.chart != nil && f.err == nil {
		return m.renderChart()
	}
	if m.budget != nil && f.err == nil {
		return m.renderBudget()
	}
	header := "LIVE MERGES"
	if len(m.source.patterns) > 0 {
		header += "  " + reportText(strings.Join(m.source.patterns, " "))
	}
	lines := []string{m.terminalTitle(w, header, m.monitorClock(f))}
	if f.load != "" {
		lines = append(lines, m.muted(" Host load   "+f.load))
	}
	lines = append(lines, m.activeRows()...)
	if f.limited {
		lines = append(lines, m.warning(" Limited process access. Some jobs may be hidden."))
	}
	lines = append(lines, m.recentRows(h-len(lines)-1)...)
	for len(lines) < h-1 {
		lines = append(lines, "")
	}
	keys := []string{"?", "help", "/", "find", "b", "time", "q", "quit", "Enter", "chart"}
	if w >= 72 {
		keys = append(keys, "Tab", "pane", "t", m.themeLabel())
	}
	lines = append(lines[:min(len(lines), h-1)], m.keyLine("  ", keys...))
	return terminalFrame(lines, w, h)
}

func (m terminalTheme) monitorClock(f monitorFrame) string {
	if f.at.IsZero() {
		return "loading"
	}
	if f.err != nil {
		return m.danger("retrying")
	}
	return f.at.Local().Format("15:04:05") + "   read-only"
}

func (m terminalTheme) monitorError(err error, width int) []string {
	lines := []string{m.danger(" Could not refresh. Retrying in 2s.")}
	message := reportText(err.Error())
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		lines = append(lines, " "+reportText(pathErr.Op)+" failed. "+reportText(pathErr.Err.Error()))
		message = reportText(pathErr.Path)
	}
	text := strings.Split(ansi.Wrap(message, width-2, "/"), "\n")
	for _, line := range text[:min(4, len(text))] {
		lines = append(lines, " "+line)
	}
	if errors.Is(err, os.ErrPermission) {
		lines = append(lines, " Use an account with log access,", " or select a readable log with --log.")
	}
	return lines
}

func (m *mergeMonitor) activeRows() []string {
	f := m.frame
	switch {
	case f.err != nil:
		return m.monitorError(f.err, m.width)
	case f.at.IsZero():
		return []string{" Reading merge history and active build logs…"}
	case len(f.jobs) == 0:
		return []string{" No active merges confirmed. Watching for new builds."}
	}
	title := fmt.Sprintf("Active   %d of %d", m.selected+1, len(f.jobs))
	if !m.history {
		title = "> " + title
	}
	job := f.jobs[m.selected]
	lines := []string{m.terminalSection(m.width, title)}
	// Always leave space for timing details and the quit binding.
	count := min(len(f.jobs), max(1, (m.height-12)/2))
	start := max(0, min(m.selected-count/2, len(f.jobs)-count))
	for i := start; i < start+count; i++ {
		lines = append(lines, m.jobRow(f.jobs[i], m.width, i == m.selected))
	}
	lines = append(lines, m.jobTiming(job, f.at, m.width)...)
	return lines
}

func (m terminalTheme) jobRow(job mergehistory.Current, width int, selected bool) string {
	label := job.CPV
	if job.Repository != "" {
		label += "::" + job.Repository
	}
	if job.Root != "" && job.Root != "/" {
		label += "   " + job.Root
	}
	position := ""
	if job.Total > 0 {
		position = fmt.Sprintf("%d of %d ", job.Position, job.Total)
	}
	marker := "  "
	if selected {
		marker = "> "
	}
	row := terminalCell(marker+reportText(label), max(1, width-len(position))) + position
	if selected {
		return m.selected(row)
	}
	return row
}

func (m terminalTheme) jobTiming(j mergehistory.Current, at time.Time, width int) []string {
	elapsed := " Elapsed  " + compactHistoryDuration(j.Elapsed)
	if j.Prediction == nil {
		return []string{elapsed, " No previous successful timing. ETA unknown."}
	}
	p := j.Prediction
	eta := m.jobETA(j, at)
	lines := []string{elapsed + "    " + eta}
	if ansi.StringWidth(lines[0]) > width {
		lines = []string{elapsed, " " + eta}
	}
	median := " Median  " + compactEstimate(p.Seconds)
	if width >= 72 {
		median += "   " + reportCount(p.Samples, "merge") + " for the " + reportText(p.Basis)
	} else {
		median += "   " + reportCount(p.Samples, "merge")
	}
	lines = append(lines, median)
	if !j.Overdue && p.Seconds > 0 {
		lines = append(lines, " "+m.timingBar(width-20, float64(j.Elapsed)/p.Seconds)+"  elapsed / median")
	}
	if d := j.Details; d != nil {
		lines = append(lines, " Mean  "+compactEstimate(d.MeanSeconds)+"    P90  "+compactHistoryDuration(d.P90Seconds))
		if d.FinishedWithin != nil {
			lines = append(lines, fmt.Sprintf(" %d/%d longer runs ended within %s", *d.FinishedWithin, d.LongerRuns, compactHistoryDuration(d.WithinSeconds)))
		}
	}
	return lines
}

func (m terminalTheme) jobETA(j mergehistory.Current, at time.Time) string {
	if j.Remaining != nil {
		end := at.Add(time.Duration(*j.Remaining) * time.Second).Local()
		return m.positive("~"+compactHistoryDuration(*j.Remaining)+" left") + "   finish near " + end.Format("15:04:05")
	}
	if d := j.Details; d != nil && d.MedianLeft != nil {
		return m.warning("Past median") + "   " + compactEstimate(*d.MedianLeft) + " left in " + reportCount(d.LongerRuns, "longer run") + " (median)"
	}
	return m.warning("Past median. ETA unknown.")
}

func (m terminalTheme) timingBar(width int, fraction float64) string {
	full := min(width, max(0, int(fraction*float64(width))))
	return m.accent(strings.Repeat("━", full)) + m.muted(strings.Repeat("─", width-full))
}

func (m *mergeMonitor) recentRows(room int) []string {
	if room < 2 {
		return nil
	}
	entries := m.frame.recent
	title := "Recently completed"
	if m.history || len(m.frame.jobs) == 0 {
		title = "> " + title
	}
	if len(entries) == 0 && m.frame.err != nil {
		return nil
	}
	if len(entries) > 0 {
		title += fmt.Sprintf("   %d of %d", m.offset+1, len(entries))
	}
	lines := []string{m.terminalSection(m.width, title)}
	if len(entries) == 0 {
		return append(lines, " No matching completions.")
	}
	visible := entries[m.offset:min(len(entries), m.offset+room-1)]
	peak := maxTiming(visible)
	for i, e := range visible {
		focus := i == 0 && (m.history || len(m.frame.jobs) == 0)
		lines = append(lines, m.completionRow(m.width, e, peak, focus))
	}
	return lines
}
