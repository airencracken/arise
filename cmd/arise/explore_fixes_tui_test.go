//go:build tui

package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestExploreInteractiveFixes(t *testing.T) {
	s := blockedPlayer()
	p := s.solve(t.Context(), nil)
	m := newExplorer(t.Context(), s, exploreChoices(p, s.target), p, p, nil)
	if !strings.Contains(m.render(), "compare USE fixes") {
		t.Fatal(m.render())
	}
	job := m.key("f")
	if !strings.Contains(m.render(), "Checking alternatives") {
		t.Fatal(m.render())
	}
	stale := job()
	m.key("esc")
	job = m.key("f")
	m.Update(stale)
	if m.fixes.report != nil {
		t.Fatal("accepted stale choices")
	}
	m.Update(job())
	if !strings.Contains(m.render(), "cat/codec:2 fast") {
		t.Fatal(m.render())
	}
	m.key("j")
	m.width, m.height = 42, 13
	if !strings.Contains(m.render(), "cat/player:0 -video") {
		t.Fatal(m.render())
	}
	for _, line := range strings.Split(m.render(), "\n") {
		if ansi.StringWidth(line) > m.width {
			t.Fatalf("overwide: %q", line)
		}
	}
	d := dashboard{child: m}
	d.childUpdate(tea.KeyPressMsg{Code: 'P', Text: "P"})
	if d.child == nil || len(d.queue.current()) > 0 {
		t.Fatal("staged from a picker")
	}
	cmd := m.key("enter")
	if m.fixes != nil || !m.pending {
		t.Fatal("failed to launch preview")
	}
	m.Update(cmd())
	if !m.next.Verified || m.next.Builds != 1 || len(m.draft().use) != 1 {
		t.Fatal(m.render())
	}
	m.key("u")
	if m.next.Verified || len(m.draft().use) != 0 {
		t.Fatal("undo didn't restore the conflict")
	}
	m.Update(m.key("y")())
	if !m.next.Verified {
		t.Fatal("redo didn't restore the fix")
	}
}

func TestExploreCancelFixes(t *testing.T) {
	s := blockedPlayer()
	p := s.solve(t.Context(), nil)
	m := newExplorer(t.Context(), s, exploreChoices(p, s.target), p, p, nil)
	d := dashboard{child: m}
	cmd := m.key("f")
	d.childUpdate(tea.KeyPressMsg{Code: tea.KeyEscape})
	if d.child == nil || m.fixes != nil || cmd() != nil || m.index != 0 {
		t.Fatal("cancel left the explorer or applied an edit")
	}
}

func TestExploreKeywordFixIsReadOnly(t *testing.T) {
	s := blockedRakudo()
	p := s.solve(t.Context(), nil)
	m := newExplorer(t.Context(), s, exploreChoices(p, s.target), p, p, nil)
	m.Update(m.key("f")())
	view := ansi.Strip(m.render())
	for _, text := range []string{"package.accept_keywords", "rakudo-2026.09", "nqp-2026.09", "moarvm-2026.09", "3 installs", "0 removals"} {
		if !strings.Contains(view, text) {
			t.Fatalf("missing %q in %s", text, view)
		}
	}
	m.key("enter")
	m.key("esc")
	if m.fixes != nil || m.index != 0 || m.pending || m.next.Verified || len(s.cfg.PortageConfig.PackageAcceptKeywordRules) != 0 {
		t.Fatal("keyword review changed the draft or policy")
	}
}
