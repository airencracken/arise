//go:build tui

package main

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/airencracken/arise/internal/color"
	"github.com/airencracken/arise/internal/mergehistory"
)

func TestTerminalPalettes(t *testing.T) {
	original := color.UseColor
	t.Cleanup(func() { color.UseColor = original })
	color.UseColor = true
	t.Setenv("ARISE_TUI_THEME", "Iris")
	m := testExplorer(t)
	if m.palette().name != "iris" {
		t.Fatal("theme preference ignored")
	}
	m.key("/")
	m.key("t")
	if m.query != "t" || m.palette().name != "iris" {
		t.Fatal("search intercepted a theme key")
	}
	m.key("esc")
	seen := map[string]bool{}
	for range palettes {
		view := m.render()
		if seen[view] || !strings.Contains(ansi.Strip(view), "Theme: "+m.palette().name) {
			t.Fatal("theme not identified or repeated")
		}
		if strings.Contains(view, "\x1b") == (m.palette().name == "mono") {
			t.Fatal("wrong escape mode", m.palette().name)
		}
		seen[view] = true
		if m.key("t") != nil || m.pending || m.index != 0 {
			t.Fatal("theme triggered edit")
		}
	}
	if m.palette().name != "iris" {
		t.Fatal("cycle did not wrap")
	}
	t.Setenv("ARISE_TUI_THEME", "unknown")
	if preferredTheme() != 0 {
		t.Fatal("unexpected fallback")
	}
	color.UseColor = false
	m.key("t")
	if strings.Contains(m.render(), "\x1b") {
		t.Fatal("color disabled")
	}
}

func TestMonitorCharts(t *testing.T) {
	makeEvent := func(cpv string, seconds int64) mergehistory.Event {
		end := time.Unix(seconds+5000, 0)
		return mergehistory.Event{Kind: "merge", Status: "completed", Package: "cat/compiler", CPV: cpv, Root: "/", Repository: "tree", FinishedAt: &end, DurationSeconds: &seconds}
	}
	latest := makeEvent("cat/compiler-3", 120)
	missing := makeEvent("cat/compiler-2", 90)
	missing.DurationSeconds = nil
	earlier := makeEvent("cat/compiler-1", 30)
	otherRoot := makeEvent("cat/compiler-4", 1000)
	otherRoot.Root = "/mnt"
	otherRepo := makeEvent("cat/compiler-4", 2000)
	otherRepo.Repository = "other"
	now := time.Now()
	f := monitorFrame{at: now, recent: []mergehistory.Event{latest, otherRoot, otherRepo, missing, earlier}}
	m := &mergeMonitor{width: 96, height: 22, source: &monitorSource{}}
	m.accept(f)
	if !strings.Contains(m.render(), "━") {
		t.Fatal("missing duration bars")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.chart == nil || len(m.chart.events) != 3 || m.chart.peak != 120 {
		t.Fatal("incorrect cohort", m.chart)
	}
	if trend := timingTrend(m.chart.events, m.chart.peak); trend != "▃ █" {
		t.Fatal("wrong trend", trend)
	}
	for _, word := range []string{"2 timed / 3 completed", "1m 15s", "oldest to newest", "unknown", "cat/compiler-3"} {
		if !strings.Contains(m.render(), word) {
			t.Fatal(word, m.render())
		}
	}
	m.Update(tea.KeyPressMsg{Code: 't', Text: "t"})
	if m.terminalTheme != 1 {
		t.Fatal("monitor theme did not advance")
	}
	for _, width := range []int{42, 64, 100} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 14})
		for _, line := range strings.Split(m.render(), "\n") {
			if ansi.StringWidth(line) > width {
				t.Fatal("row too wide")
			}
		}
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnd})
	if m.chart.offset != len(m.chart.events)-1 {
		t.Fatal("End did not select the last chart row")
	}
	m.accept(monitorFrame{at: now})
	if m.chart.offset != 0 || !strings.Contains(m.render(), "No matching") {
		t.Fatal("stale selection")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.chart != nil {
		t.Fatal("chart did not close")
	}
}

func TestDurationBarUnknownAndZero(t *testing.T) {
	theme := terminalTheme(len(palettes) - 1)
	var zero int64
	if theme.durationBar(nil, 0, 4) != "    " || theme.durationBar(&zero, 0, 4) != "····" {
		t.Fatal("unknown and zero must differ")
	}
}
