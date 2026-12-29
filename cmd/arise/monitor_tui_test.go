//go:build tui

package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/airencracken/arise/internal/mergehistory"
)

func TestMonitorFollowsProcessesAndStopsReportingCompletedBuild(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "emerge.log")
	proc := filepath.Join(dir, "proc")
	fd := filepath.Join(proc, "22/fd/4")
	healthWrite(t, log, `100: >>> emerge (1 of 1) cat/tool-1::gentoo to /
200: ::: completed emerge (1 of 1) cat/tool-1::gentoo to /
210: >>> emerge (1 of 1) cat/tool-1::gentoo to /
410: ::: completed emerge (1 of 1) cat/tool-1::gentoo to /
420: >>> emerge (143 of 226) cat/tool-1::gentoo to /
`)
	if err := os.MkdirAll(filepath.Dir(fd), 0755); err != nil {
		t.Fatal(err)
	}
	source := &monitorSource{logs: []string{log}, proc: proc, patterns: []string{"tool"}, opts: mergehistory.EstimateOptions{Details: true, WithinSeconds: 60}}
	sample := func(now int64) monitorFrame {
		f := source.sample(t.Context(), time.Unix(now, 0))
		if f.err != nil {
			t.Fatal(f.err)
		}
		return f
	}
	if f := sample(450); len(f.jobs) != 0 || len(f.recent) != 2 {
		t.Fatal("unconfirmed build", f)
	}
	if err := os.Symlink("/var/tmp/portage/cat/tool-1/temp/build.log", fd); err != nil {
		t.Fatal(err)
	}
	healthWrite(t, filepath.Join(proc, "22/fdinfo/4"), "flags:\t0100001\n")
	m := &mergeMonitor{source: source, width: 98, height: 24}
	m.accept(sample(470))
	view := m.render()
	for _, word := range []string{"143 of 226", "1m 40s left", "50s", "2 merges", "Recently completed"} {
		if !strings.Contains(view, word) {
			t.Fatalf("missing %q\n%s", word, view)
		}
	}
	m.accept(sample(590))
	if view := m.render(); !strings.Contains(view, "Past median") || !strings.Contains(view, "30s left in 1 longer run") {
		t.Fatal(view)
	}
	m.accept(sample(630))
	if view := m.render(); !strings.Contains(view, "ETA unknown") || strings.Contains(view, "finish near") {
		t.Fatal(view)
	}
	file, err := os.OpenFile(log, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = file.WriteString("640: ::: completed emerge (143 of 226) cat/tool-1::gentoo to /\n")
	if closeErr := file.Close(); err != nil || closeErr != nil {
		t.Fatal(err, closeErr)
	}
	m.accept(sample(641))
	if len(m.frame.jobs) != 0 || len(m.frame.recent) != 3 || *m.frame.recent[0].DurationSeconds != 220 {
		t.Fatal("stale activities", m.frame)
	}
	if err := os.Rename(log, log+".old"); err != nil {
		t.Fatal(err)
	}
	f := source.sample(t.Context(), time.Unix(642, 0))
	if f.err == nil || len(f.recent) != 0 {
		t.Fatal("unexpected stale data after rotation", f)
	}
	healthWrite(t, log, "650: >>> emerge (1 of 1) cat/other-1::gentoo to /\n")
	if f := sample(660); len(f.recent) != 0 || len(f.jobs) != 0 {
		t.Fatal("rotation did not recover", f)
	}
}

func TestMonitorResizeAndSelection(t *testing.T) {
	m := &mergeMonitor{source: &monitorSource{patterns: []string{"\x1b]2;input\x07"}}}
	a := mergehistory.Current{CPV: "cat/a-1"}
	b := mergehistory.Current{CPV: "cat/b-1"}
	f := monitorFrame{at: time.Now(), jobs: []mergehistory.Current{a, b}, limited: true}
	m.accept(f)
	m.Update(tea.KeyPressMsg{Code: 'j', Text: "j"})
	if m.selected != 1 {
		t.Fatal("cannot select second job")
	}
	f.jobs = []mergehistory.Current{b, a}
	m.accept(f)
	if m.selected != 0 {
		t.Fatal("selection lost on reorder")
	}
	for _, size := range []tea.WindowSizeMsg{{Width: 13, Height: 2}, {Width: 42, Height: 14}, {Width: 80, Height: 24}} {
		m.Update(size)
		view := m.render()
		if strings.Contains(view, "\x1b]") || strings.Count(view, "\n") >= size.Height {
			t.Fatal(view)
		}
		for _, row := range strings.Split(view, "\n") {
			if ansi.StringWidth(row) > size.Width {
				t.Fatal(row)
			}
		}
	}
	if view := m.render(); !strings.Contains(view, "Limited process") || !strings.Contains(view, "ETA unknown") {
		t.Fatal(view)
	}
}

func TestMonitorRejectsRedirectAndMixedJSON(t *testing.T) {
	for _, args := range [][]string{{"--tui"}, {"current", "--tui", "--json"}, {"-c", "--tui"}} {
		var out, diag bytes.Buffer
		if code := runHistoryWithWriters(t.Context(), args, &out, &diag, time.Now()); code != 2 || diag.Len() == 0 || out.Len() != 0 {
			t.Fatal(args, code, out.String(), diag.String())
		}
	}
}

func TestMonitorPermissionGuidance(t *testing.T) {
	lines := terminalTheme(0).monitorError(&os.PathError{Op: "open", Path: "/var/log/emerge.log", Err: os.ErrPermission}, 42)
	text := strings.Join(lines, " ")
	for _, phrase := range []string{"permission denied", "--log", "log access"} {
		if !strings.Contains(text, phrase) {
			t.Fatal(text)
		}
	}
}
