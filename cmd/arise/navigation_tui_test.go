//go:build tui

package main

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/airencracken/arise/internal/mergehistory"
	"github.com/airencracken/arise/internal/portage"
)

func TestExploreDescriptionsAndNavigation(t *testing.T) {
	m := testExplorer(t)
	dir := t.TempDir()
	healthWrite(t, filepath.Join(dir, "profiles/use.desc"), "codec - Global meaning\nbroken - Audio with a missing library\n")
	healthWrite(t, filepath.Join(dir, "profiles/use.local.desc"), "cat/player:codec - Audio playback\x1b]2;untrusted\x07\n")
	keys := map[string][]useEdit{"missing": {{"cat/unavailable:1", "test"}}}
	for _, c := range m.groups[0] {
		keys[c.repo] = append(keys[c.repo], c.key)
	}
	m.Update(describeFlags([]portage.RepoEntry{{Name: "test", Location: dir}}, keys))
	typeKeys := func(keys string) {
		for _, r := range keys {
			m.key(string(r))
		}
	}
	typeKeys("/auDio")
	if !strings.Contains(m.render(), "1/2") {
		t.Fatal(m.render())
	}
	m.key("up")
	if m.row != 1 || !strings.Contains(m.render(), "2/2") {
		t.Fatal(m.render())
	}
	m.key("esc")
	if m.row != 0 || !strings.Contains(m.render(), "Audio with a missing library") {
		t.Fatal(m.render())
	}
	typeKeys("/audio")
	m.key("down")
	m.key("enter")
	if view := m.render(); !strings.Contains(view, "Audio playback") || strings.Contains(view, "Global meaning") || strings.Contains(view, "\x1b]") {
		t.Fatal(view)
	}
	m.key("n")
	if m.row != 0 {
		t.Fatal("next did not wrap")
	}
	m.key("N")
	m.key("tab")
	typeKeys("/no-such-flag")
	m.key("enter")
	m.key("space")
	if !strings.Contains(m.render(), "No match") || len(m.draft().use) != 0 {
		t.Fatal("no-match edited a flag")
	}
	m.key("esc")
	if !m.detail || m.row != 1 {
		t.Fatal("lost original pane or row")
	}
	m.key("tab")
	cmd := m.key("space")
	m.key("?")
	m.key("r")
	m.Update(cmd())
	if !strings.Contains(m.render(), "Keyboard shortcuts") || m.pending || m.next.Builds != 2 {
		t.Fatal("help blocked solve or reset the draft")
	}
	if m.key("esc") != nil || !strings.Contains(m.render(), "2 (+1)") || !strings.Contains(m.render(), "1 USE edit") {
		t.Fatal(m.render())
	}
	m.key("u")
	if strings.Contains(m.render(), "cat/codec-1") {
		t.Fatal("old plan visible after undo")
	}
}

func TestMonitorFindAndLiveSelection(t *testing.T) {
	now := time.Now()
	event := func(pkg string, age int) mergehistory.Event {
		end := now.Add(-time.Duration(age) * time.Hour)
		d := int64(age)
		return mergehistory.Event{Package: pkg, CPV: pkg + "-1", Repository: "test", Root: "/", Kind: "merge", Status: "completed", FinishedAt: &end, DurationSeconds: &d}
	}
	f := monitorFrame{at: now, recent: []mergehistory.Event{event("cat/a", 1), event("cat/b", 2), event("cat/b", 3)}}
	m := &mergeMonitor{source: &monitorSource{}, width: 100, height: 20}
	m.accept(f)
	typeKeys := func(keys string) {
		for _, r := range keys {
			m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
		}
	}
	key := func(code rune) { m.Update(tea.KeyPressMsg{Code: code}) }
	typeKeys("/b")
	key(tea.KeyDown)
	if view := m.render(); !strings.Contains(view, "2/2") || !strings.Contains(view, "3 of 3") || m.offset != 0 {
		t.Fatal(view)
	}
	key(tea.KeyEsc)
	if m.offset != 0 || m.history {
		t.Fatal("search cancellation moved the cursor")
	}
	typeKeys("/b")
	key(tea.KeyEnter)
	typeKeys("?b")
	f.recent = append([]mergehistory.Event{event("cat/c", 0)}, f.recent...)
	m.accept(f)
	if !strings.Contains(m.render(), "Keyboard shortcuts") || m.offset != 2 || m.budget != nil {
		t.Fatal("lost completion while help open")
	}
	key(tea.KeyEsc)
	key(tea.KeyEnter)
	if m.chart == nil || m.chart.pkg != "cat/b" {
		t.Fatal("wrong package chart")
	}
	key(tea.KeyEsc)
	typeKeys("b/cat/a")
	if !strings.Contains(m.render(), "1/1") {
		t.Fatal(m.render())
	}
	key(tea.KeyEnter)
	key(tea.KeyEnter)
	if m.chart == nil || m.chart.pkg != "cat/a" {
		t.Fatal("wrong dashboard result")
	}
	key(tea.KeyEsc)
	typeKeys("/z")
	key(tea.KeyEnter)
	if !strings.Contains(m.render(), "No match") {
		t.Fatal("committed failed search")
	}
	m.accept(monitorFrame{at: now})
	key(tea.KeyEsc)
	if !strings.Contains(m.render(), "No completions") {
		t.Fatal("stale after rotation")
	}
}

func TestTerminalNavigationSizes(t *testing.T) {
	e := testExplorer(t)
	m := &mergeMonitor{source: &monitorSource{}, find: &monitorFind{query: strings.Repeat("x", 100)}}
	e.key("/")
	for range 100 {
		e.key("x")
	}
	for _, w := range []int{42, 64, 72, 78, 80, 93, 132} {
		e.width, e.height = w, 13
		m.width, m.height = w, 14
		for _, help := range []bool{false, true} {
			e.help, m.help = help, help
			for _, view := range []string{e.render(), m.render()} {
				for _, row := range strings.Split(view, "\n") {
					if ansi.StringWidth(row) > w {
						t.Fatal(row)
					}
				}
				if help && !strings.Contains(view, "back") {
					t.Fatal(view)
				}
			}
		}
	}
}

func TestExploreEditableFirstAndImpactCoverage(t *testing.T) {
	m := testExplorer(t)
	m.base.choices[0].MaskedUseFlags = map[string]bool{"broken": true}
	m.groups = exploreChoices(m.base, m.session.target)
	if m.groups[0][0].key.flag != "codec" {
		t.Fatal("profile lock took first position")
	}
	m.key("/")
	m.key("b")
	m.key("enter")
	if m.key("space") != nil || !strings.Contains(m.render(), "masked by profile") {
		t.Fatal("locked flag lost or editable")
	}
	m.width = 130
	m.base = explorePlan{Verified: true, Builds: 2, Sized: 2, Timed: 2, DownloadBytes: 1024, MergeSeconds: 120}
	m.next = explorePlan{Verified: true, Builds: 1, Sized: 1, Timed: 1, DownloadBytes: 512, MergeSeconds: 150}
	if impact := m.impact(); !strings.Contains(impact, "-512 B download") || !strings.Contains(impact, "+30s serial") {
		t.Fatal(impact)
	}
	m.next.Sized = 0
	m.base.Timed = 1
	if impact := m.impact(); strings.Contains(impact, "download") || strings.Contains(impact, "serial") {
		t.Fatal("misleading delta", impact)
	}
}

func TestMonitorWideDashboardAndIncomingMatch(t *testing.T) {
	now := time.Now()
	e := func(pkg, version string, age int, d int64) mergehistory.Event {
		end := now.Add(-time.Duration(age) * time.Hour)
		return mergehistory.Event{Package: pkg, CPV: pkg + "-" + version, Repository: "repo", Root: "/", Kind: "merge", Status: "completed", FinishedAt: &end, DurationSeconds: &d}
	}
	f := monitorFrame{at: now, recent: []mergehistory.Event{e("cat/pkg", "2", 1, 20), e("cat/pkg", "1", 2, 40), e("cat/test", "1", 3, 5)}}
	m := &mergeMonitor{source: &monitorSource{}, width: 123, height: 26}
	m.accept(f)
	m.find = &monitorFind{query: "pkg"}
	m.findRows()
	m.findKey("down")
	f.recent = append([]mergehistory.Event{e("cat/pkg", "3", 0, 60)}, f.recent...)
	m.accept(f)
	m.findKey("enter")
	if m.offset != 2 {
		t.Fatal("new result stole focus")
	}
	m.budgetKey("b")
	for _, v := range []string{"Selected package", "Mean", "40s", "P90", "1m", "Newest runs"} {
		if !strings.Contains(m.render(), v) {
			t.Fatal(v, m.render())
		}
	}
	m.find = &monitorFind{query: "cat/"}
	m.findRows()
	m.findKey("down")
	f.recent = append([]mergehistory.Event{e("cat/test", "2", 0, 500)}, f.recent...)
	m.accept(f)
	m.findKey("enter")
	if m.budget.rows[m.budget.cursor].Package != "cat/test" {
		t.Fatal("new ranking stole focus")
	}
	m.width = 80
	if strings.Contains(m.render(), "Selected package") {
		t.Fatal("detail pane crowded narrow ranking")
	}
}

func TestTerminalPasteOnlyEditsSearch(t *testing.T) {
	e := testExplorer(t)
	m := &mergeMonitor{source: &monitorSource{}}
	paste := tea.PasteMsg{Content: "mq\r\ng\x1b界"}
	for _, model := range []tea.Model{e, m} {
		if _, cmd := model.Update(paste); cmd != nil {
			t.Fatal("paste executed a command")
		}
		model.Update(tea.KeyPressMsg{Code: '/', Text: "/"})
		model.Update(paste)
		model.Update(tea.KeyPressMsg{Code: tea.KeyBackspace})
	}
	if e.query != "mqg" || m.find.query != "mqg" || e.export != "" || e.index != 0 {
		t.Fatal("paste was not plain text")
	}
	e.Update(tea.PasteMsg{Content: strings.Repeat("界", 200)})
	if len([]rune(e.query)) != 100 || strings.Contains(e.render(), "�") {
		t.Fatal("search split a rune or exceeded the limit")
	}
}
