//go:build tui

package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestExploreBrowseCosts(t *testing.T) {
	m := testExplorer(t)
	key := func(k rune) tea.Cmd {
		_, cmd := m.Update(tea.KeyPressMsg{Code: k, Text: string(k)})
		return cmd
	}
	blocked := key('b')
	if blocked == nil || !strings.Contains(m.render(), "Checking cost") {
		t.Fatal(m.render())
	}
	stale := blocked()
	next := key('j')
	m.Update(stale)
	if len(m.cost.labels) > 0 || next == nil {
		t.Fatal("received stale cost")
	}
	m.Update(next())
	if !strings.Contains(m.render(), "+1 build") || !strings.Contains(m.render(), "cat/codec-1") || m.index != 0 || m.next.Builds != 1 {
		t.Fatal(m.render())
	}
	job := key('k')
	if key('j') != nil || job() != nil {
		t.Fatal("did not cancel stale lookup or reuse result")
	}
	m.Update(key('k')())
	if !strings.Contains(m.render(), "Blocked") || m.next.Problem != "" {
		t.Fatal(m.render())
	}
	key('j')
	// The most recent comparison was for the blocked flag. Applying a
	// different row must invalidate all labels and check the new draft.
	m.width, m.height = 42, 13
	for _, line := range strings.Split(m.render(), "\n") {
		if ansi.StringWidth(line) > m.width {
			t.Fatal(line)
		}
	}
	edit := key(' ')
	if edit == nil || len(m.cost.labels) != 0 {
		t.Fatal("stale draft costs")
	}
	_, reverse := m.Update(edit())
	if reverse == nil {
		t.Fatal("no reverse trial")
	}
	m.Update(reverse())
	if !strings.Contains(m.render(), "-1 build") || m.next.Builds != 2 {
		t.Fatal(m.render())
	}
	if key(' ') != nil || m.next.Builds != 1 || m.pending || !strings.Contains(m.render(), "+1 build") {
		t.Fatal("did not reuse exact comparison", m.render())
	}
	if key(' ') != nil || m.next.Builds != 2 || m.pending {
		t.Fatal("reverse toggle ran another solve")
	}
	key('u')
	if m.next.Builds != 1 || m.cost.last != nil {
		t.Fatal("undo reused stale comparison")
	}
	key('b')
	if m.cost.active || m.index != 2 {
		t.Fatal("cost browsing edited draft")
	}
}

func TestExploreCostLocked(t *testing.T) {
	m := testExplorer(t)
	m.groups[0][0].lock = "masked"
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'b', Text: "b"})
	if cmd != nil || !strings.Contains(m.render(), "masked") {
		t.Fatal(m.render())
	}
}

func TestExploreCostShowsChangesDespiteExistingWarnings(t *testing.T) {
	m := testExplorer(t)
	trial, err := m.session.flagTrial(t.Context(), m.next, nil, m.groups[0][1])
	if err != nil {
		t.Fatal(err)
	}
	m.next.Warnings = []string{"existing issue"}
	trial.Preview.Warnings = []string{"existing issue"}
	if l := trialLabel(m.next, trial); !strings.Contains(l.detail, "cat/codec-1") {
		t.Fatal(l)
	}
	trial.Preview.Warnings = append(trial.Preview.Warnings, "new issue")
	if l := trialLabel(m.next, trial); !strings.Contains(l.detail, "new issue") {
		t.Fatal(l)
	}
}
