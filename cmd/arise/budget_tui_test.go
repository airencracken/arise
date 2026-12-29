//go:build tui

package main

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/airencracken/arise/internal/mergehistory"
)

func TestMonitorBudget(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.Local)
	e := func(pkg string, ago int, seconds int64) mergehistory.Event {
		end := now.AddDate(0, 0, -ago)
		return mergehistory.Event{Package: pkg, Root: "/", CPV: pkg + "-1", Kind: "merge", Status: "completed", FinishedAt: &end, DurationSeconds: &seconds}
	}
	unknown := e("app/a", 1, 0)
	unknown.DurationSeconds = nil
	f := monitorFrame{at: now, recent: []mergehistory.Event{e("app/a", 0, 80), unknown, e("app/b", 2, 100), e("app/a", 6, 80), e("app/c", 7, 500), e("app/b", 45, 1000)}}
	m := &mergeMonitor{source: &monitorSource{}, width: 96, height: 24, terminalTheme: 4}
	m.accept(f)
	press := func(key rune) { t.Helper(); m.Update(tea.KeyPressMsg{Code: key, Text: string(key)}) }
	press('b')
	if m.budget == nil || m.budget.total != 760 {
		t.Fatal("default month", m.budget)
	}
	press('h')
	b := m.budget
	if b.total != 260 || b.timed != 3 || len(b.rows) != 2 || b.rows[0].Package != "app/a" {
		t.Fatal(b)
	}
	if v, peak := b.histogram(100); peak != 100 || len(v) != 7 || v[0] != 80 || v[4] != 100 || v[6] != 80 {
		t.Fatal(v, peak)
	}
	if view := m.render(); !strings.Contains(view, "61.5%") || !strings.Contains(view, "3/4 timed") {
		t.Fatal(view)
	}
	press('s')
	if b.rows[0].Package != "app/b" {
		t.Fatal("sort by median")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.chart == nil || len(m.chart.events) != 1 || m.chart.pkg != "app/b" {
		t.Fatal(m.chart)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	press('j')
	if b.cursor != 1 {
		t.Fatal("lost cursor")
	}
	press('h')
	if b.total != 1760 {
		t.Fatal("all time", b.total)
	}
	for _, width := range []int{42, 64, 96, 150} {
		m.width, m.height = width, 14
		view := m.render()
		if strings.Count(view, "\n") != 13 || !strings.Contains(view, "quit") {
			t.Fatal(view)
		}
		for _, row := range strings.Split(view, "\n") {
			if ansi.StringWidth(row) > width {
				t.Fatal(row)
			}
		}
	}
	m.accept(monitorFrame{at: now})
	if !strings.Contains(m.render(), "No completions") {
		t.Fatal("stale data")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.budget != nil {
		t.Fatal("did not return to monitor")
	}
}
