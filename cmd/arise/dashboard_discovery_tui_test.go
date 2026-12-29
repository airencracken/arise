//go:build tui

package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/airencracken/arise/internal/color"
	"github.com/airencracken/arise/internal/perlcleaner"
	"github.com/airencracken/arise/internal/pythoncleaner"
	"github.com/charmbracelet/x/ansi"
)

func TestDeskPalette(t *testing.T) {
	browseFixture(t)
	saved := color.UseColor
	t.Cleanup(func() { color.UseColor = saved })
	m := &dashboard{ctx: t.Context(), page: deskPage{request: screenRequest{name: "tui"}}}
	m.Update(m.Init()())
	for _, enabled := range []bool{true, false} {
		color.UseColor = enabled
		for _, wh := range [][2]int{{42, 13}, {80, 24}, {120, 32}} {
			m.width, m.height = wh[0], wh[1]
			want := "Theme: tide"
			if !enabled {
				want = "Theme: mono"
			}
			header, _, _ := strings.Cut(ansi.Strip(m.render()), "\n")
			if !strings.Contains(header, want) {
				t.Fatalf("dashboard header %q does not identify %q", header, want)
			}
			m.key("T")
			m.key("down")
			if m.terminalTheme != 1 {
				t.Fatal("no live preview")
			}
			view := m.render()
			if !strings.Contains(ansi.Strip(view), "Color schemes") || strings.Count(view, "\n") >= m.height || (!enabled && strings.Contains(view, "\x1b")) {
				t.Fatalf("%q", view)
			}
			for _, l := range strings.Split(view, "\n") {
				if ansi.StringWidth(l) > m.width {
					t.Fatal(wh, l)
				}
			}
			m.key("esc")
			if m.terminalTheme != 0 {
				t.Fatal("escape committed a preview")
			}
		}
	}
	m.key("T")
	m.key("down")
	m.key("enter")
	if m.terminalTheme != 1 || m.menu != nil {
		t.Fatal("theme choice lost")
	}
	m.key("ctrl+p")
	m.Update(tea.PasteMsg{Content: "libraries"})
	if m.menu == nil || !strings.Contains(ansi.Strip(m.render()), "Shared libraries") {
		t.Fatal(m.render())
	}
	m.Update(m.key("enter")())
	if m.page.title != "LIBRARIES" || m.page.current().name != "libtest.so" {
		t.Fatal(m.render())
	}
	m.Update(m.key("enter")())
	if len(m.page.rows) != 1 || m.page.request.flag != "x86" || !strings.Contains(m.page.current().text, "/usr/lib32/") {
		t.Fatal(m.render())
	}
	m.key("esc")
	m.key("down")
	m.Update(m.key("enter")())
	if len(m.page.rows) != 2 || m.page.current().tag != "provider" || m.page.rows[1].name != "cat/tool-1" || !strings.Contains(m.page.rows[1].text, "/usr/bin/a") {
		t.Fatal(m.render())
	}
	m.key("esc")
	m.key("esc")
	if m.page.title != "SYSTEM" {
		t.Fatal("no return path")
	}
	m.key("M")
	m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 2, Y: 5})
	if m.page.current().name != "Commands" || m.loading {
		t.Fatal(m.page.current())
	}
	m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown, X: 2, Y: 5})
	if m.page.cursor != 5 {
		t.Fatal(m.page.cursor)
	}
	m.key("M")
	m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: 2, Y: 3})
	if m.page.cursor != 5 {
		t.Fatal("mouse still active")
	}
}

func TestDeskCleanerReviews(t *testing.T) {
	p := deskRescue()
	for _, cmd := range []string{"python-cleaner", "perl-cleaner"} {
		if _, err := dashboardRequest(cmd, []string{"--tui", "--fix"}); err == nil {
			t.Fatal("accepted mutation", cmd)
		}
		found := false
		for _, r := range p.rows {
			if r.next.name == cmd && strings.Contains(r.text, cmd) {
				found = true
			}
		}
		if !found {
			t.Fatal(cmd)
		}
	}
	py := pythoncleaner.Report{Missing: []string{"python3_14"}, Consumers: []pythoncleaner.Consumer{{CPV: "cat/tool-1", Reasons: []pythoncleaner.Reason{{Kind: "shebang", Evidence: "/bin/tool"}}}}}
	p = pythonReview(py, pythoncleaner.Plan{Stages: []pythoncleaner.Stage{{Name: "unavailable-consumers", Targets: []string{"cat/tool-1"}}}})
	if len(p.rows) != 4 || !strings.Contains(p.rows[2].text, "/bin/tool") || p.rows[3].tag != "blocked" {
		t.Fatal(p.rows)
	}
	py.InventoryIssues = []string{"bad record"}
	p = pythonReview(py, pythoncleaner.Plan{})
	if len(p.rows) != 2 || !strings.Contains(p.summary, "withheld") {
		t.Fatal(p)
	}
	perl := perlcleaner.Report{ABI: perlcleaner.ABI{Version: "5.42"}, Actions: []perlcleaner.Action{{CPV: "cat/tool-1", Reasons: []perlcleaner.Reason{{Kind: "libperl", Evidence: "libperl.so.5.40"}}}}}
	p = perlReview(perl, []perlcleaner.Leftover{{Path: "/old"}})
	if !strings.Contains(p.rows[1].text, "libperl.so.5.40") || p.rows[2].tag != "unknown" {
		t.Fatal(p)
	}
}

func TestDeskPackageTools(t *testing.T) {
	browseFixture(t)
	p, err := deskPackages(t.Context(), "gentoo")
	if err != nil {
		t.Fatal(err)
	}
	m := &dashboard{ctx: t.Context(), page: p, width: 100, height: 24}
	m.page.request = screenRequest{name: "search"}
	m.page.filter = "cat/tool"
	m.page.refilter()
	m.Update(m.key("c")())
	if len(m.page.rows) != 2 || m.page.current().name != "alias" {
		t.Fatal(m.render())
	}
	m.key("esc")
	m.Update(m.key("l")())
	if len(m.page.rows) != 2 || m.page.current().name != "libtest.so" {
		t.Fatal(m.render())
	}
}
