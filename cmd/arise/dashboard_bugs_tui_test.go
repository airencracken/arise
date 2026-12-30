//go:build tui

package main

import (
	"strings"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/bugzilla"
	"github.com/charmbracelet/x/ansi"
)

func TestPackageBugsConfirmation(t *testing.T) {
	for _, name := range []string{"search", "versions"} {
		m := &dashboard{ctx: t.Context(), width: 42, height: 16, page: deskPage{title: "PACKAGES", request: screenRequest{name: name}}}
		r := m.page.add("cat/tool", "installed", "")
		r.action("p", "preview", screenRequest{name: "explore"})
		r.bugAction("cat/tool-1.2")
		m.page.refilter()
		if !strings.Contains(ansi.Strip(m.render()), "B bugs") {
			t.Fatal(m.render())
		}
		if m.key("B") != nil || m.confirm == nil || m.confirm.arg != "cat/tool-1.2" || !strings.Contains(ansi.Strip(m.render()), "Send only cat/tool\n") {
			t.Fatal(m.render())
		}
		if m.key("n") != nil || m.confirm != nil || m.loading {
			t.Fatal("cancel started lookup")
		}
		m.key("B")
		if m.key("y") == nil || !m.loading {
			t.Fatal("confirmed request did not start")
		}
		m.stop()
	}
}

func TestBugsDashboard(t *testing.T) {
	req, err := dashboardRequest("bugs", []string{"--tui", "--all", "--search", "changed-deps"})
	if err != nil || req.name != "bugs" || req.flag != "all" || !terminalRoute("bugs", []string{"--tui", "cat/pkg"}) {
		t.Fatal(req, err)
	}
	if _, err := dashboardRequest("bugs", []string{"--tui", "--json", "cat/pkg"}); err == nil {
		t.Fatal("allowed JSON with dashboard")
	}
	p := bugPage(bugzilla.Result{Query: bugzilla.Query{Kind: "package", Text: "cat/tool"}, Bugs: []bugzilla.Bug{
		{ID: 12, Summary: "cat/tool fails to build", Status: "NEW", Changed: time.Unix(12, 0)},
		{ID: 15, Summary: "cat/tool other issue", Status: "CONFIRMED", Changed: time.Unix(3600, 0)},
	}})
	p.request = req
	p.order = deskOrder{"Updated", true}
	p.applyOrder()
	p.refilter()
	if p.current() == nil || !strings.Contains(p.current().name, "#15") {
		t.Fatal(p.current())
	}
	p.filter = "fails"
	p.refilter()
	if len(p.visible) != 1 || !strings.Contains(p.current().name, "#12") {
		t.Fatal(p.current())
	}
}

func TestOpenBugsCanIncludeClosedEvenWithoutMatches(t *testing.T) {
	req, err := dashboardRequest("bugs", []string{"--tui", "--search", "no matches"})
	if err != nil {
		t.Fatal(err)
	}
	m := &dashboard{ctx: t.Context(), width: 60, height: 16, page: deskPage{title: "GENTOO BUGZILLA", request: req}}
	if !strings.Contains(ansi.Strip(m.render()), "include closed online") || m.key("A") == nil {
		t.Fatal(m.render())
	}
	m.stop()
}
