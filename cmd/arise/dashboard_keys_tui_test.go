//go:build tui

package main

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/airencracken/arise/internal/mergehistory"
)

func TestDeskVisibleSortAndVimKeys(t *testing.T) {
	for _, w := range []int{42, 80, 84, 120} {
		m := &dashboard{ctx: t.Context(), width: w, height: 24, page: deskPage{title: "SYSTEM", request: screenRequest{name: "tui"}}}
		p := &m.page
		for i := 0; i < 60; i++ {
			p.add(fmt.Sprintf("tool %02d", i), "Explore", strings.Repeat("review\n", 60))
		}
		p.refilter()
		view := ansi.Strip(m.render())
		if !strings.Contains(view, "s Sort") || !strings.Contains(view, "J/K") {
			t.Fatal(view)
		}
		m.key("s")
		if m.menu == nil || !strings.Contains(ansi.Strip(m.render()), "Area") {
			t.Fatal(m.render())
		}
		m.key("G")
		m.key("k")
		m.key("l")
		if m.menu != nil || p.order.key != "Name" || !strings.Contains(ansi.Strip(m.render()), "S Reverse") {
			t.Fatal(m.render())
		}
		page := 18
		if w < 84 {
			page = 8
		}
		for _, step := range []struct {
			key string
			pos int
		}{{"j", 1}, {"J", page + 1}, {"K", 1}, {"k", 0}, {"ctrl+d", page / 2}, {"ctrl+u", 0}, {"G", 59}, {"J", 59}, {"g", 0}} {
			m.key(step.key)
			if p.cursor != step.pos {
				t.Fatalf("width %d, %s: got %d, want %d", w, step.key, p.cursor, step.pos)
			}
		}
		m.key("l")
		m.render()
		m.key("J")
		if !p.focus || p.scroll != 18 || p.cursor != 0 {
			t.Fatalf("detail scroll %d, focus %v", p.scroll, p.focus)
		}
		m.key("h")
		if p.focus || m.key("h") != nil {
			t.Fatal("back should stop at home")
		}
		m.key("T")
		m.key("j")
		if m.terminalTheme != 1 {
			t.Fatal("theme menu ignored j")
		}
		m.key("h")
		if m.terminalTheme != 0 || m.menu != nil {
			t.Fatal("theme preview not canceled")
		}
	}
}

func TestDeskVimKeysRespectText(t *testing.T) {
	m := &dashboard{ctx: t.Context(), width: 80, height: 24}
	const query = "hjklJKgG"
	m.key("/")
	for _, k := range query {
		m.key(string(k))
	}
	if m.page.filter != query {
		t.Fatal(m.page.filter)
	}
	m.key("esc")
	m.key("ctrl+p")
	for _, k := range query {
		m.key(string(k))
	}
	if m.menu == nil || m.menu.query != query {
		t.Fatal(m.menu)
	}
}

func TestExploreVimKeys(t *testing.T) {
	m := testExplorer(t)
	m.height, m.width = 20, 80
	m.detail, m.maxScroll = true, 100
	m.key("J")
	if m.scroll <= 1 {
		t.Fatal(m.scroll)
	}
	m.key("K")
	if m.scroll != 0 {
		t.Fatal(m.scroll)
	}
	m.key("G")
	if m.scroll != 100 {
		t.Fatal(m.scroll)
	}
	if m.key("g") != nil || m.scroll != 0 || m.export != "" {
		t.Fatal("g should return to the top without exiting")
	}
	if m.key("D") == nil || m.export != "dot" {
		t.Fatal("DOT export unavailable")
	}
}

func TestMonitorVimKeys(t *testing.T) {
	m := &mergeMonitor{width: 80, height: 24, frame: monitorFrame{recent: make([]mergehistory.Event, 50)}}
	for _, step := range []struct {
		key rune
		pos int
	}{{'j', 1}, {'J', 13}, {'K', 1}, {'G', 49}, {'g', 0}} {
		m.Update(tea.KeyPressMsg{Code: step.key, Text: string(step.key)})
		if m.offset != step.pos {
			t.Fatalf("%c: got %d, want %d", step.key, m.offset, step.pos)
		}
	}
}
