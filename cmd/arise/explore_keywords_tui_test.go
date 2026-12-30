//go:build tui

package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestExploreInteractiveKeywords(t *testing.T) {
	s := keywordPlayer()
	base := s.solve(t.Context(), nil)
	m := newExplorer(t.Context(), s, exploreChoices(base, s.target), base, base, nil)
	m.key("v")
	if !strings.Contains(m.render(), "Added ~amd64 arm64") {
		t.Fatal(m.render())
	}
	stale := m.key("space")()
	m.key("j")
	m.Update(stale)
	if m.keywords.plan != nil || m.key("enter") != nil || !strings.Contains(m.render(), "stable") {
		t.Fatal("accepted a stale result or tried an already stable recipe", m.render())
	}
	m.key("k")
	m.Update(m.key("space")())
	if !strings.Contains(m.render(), "cat/codec-1") || !strings.Contains(m.render(), "cat/player-2") {
		t.Fatal(m.render())
	}
	m.width, m.height = 42, 13
	for _, line := range strings.Split(m.render(), "\n") {
		if ansi.StringWidth(line) > m.width {
			t.Fatalf("overwide: %q", line)
		}
	}
	d := dashboard{child: m}
	d.childUpdate(tea.KeyPressMsg{Code: 'P', Text: "P"})
	if d.child == nil || len(d.queue.current()) > 0 {
		t.Fatal("keyword trial reached Pending")
	}
	m.key("space")
	if m.keywords.plan != nil {
		t.Fatal("trial survived reset")
	}
	cmd := m.key("enter")
	d.childUpdate(tea.KeyPressMsg{Code: tea.KeyEscape})
	if cmd() != nil || m.keywords != nil || d.child == nil || m.next.Actions[0].CPV != "cat/player-1" || m.index != 0 {
		t.Fatal("cancel changed the preview")
	}
}

func TestExploreInteractiveKeywordWithdrawal(t *testing.T) {
	s := keywordPlayer()
	for _, v := range s.graph.Packages["cat/player"].Versions {
		if v.Version.Raw == "2" {
			v.Keywords = "amd64 -amd64 ~amd64"
		}
	}
	base := s.solve(t.Context(), nil)
	m := newExplorer(t.Context(), s, exploreChoices(base, s.target), base, base, nil)
	m.key("v")
	if !strings.Contains(m.render(), "Try ~amd64") {
		t.Fatal(m.render())
	}
	cmd := m.key("space")
	if cmd == nil {
		t.Fatal("testing trial unavailable")
	}
	m.Update(cmd())
	if m.keywords.plan == nil || !m.keywords.plan.Verified || !strings.Contains(m.render(), "cat/player-2") {
		t.Fatal(m.render())
	}
}
