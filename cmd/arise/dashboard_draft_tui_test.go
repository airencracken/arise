//go:build tui

package main

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

func TestPendingReopenReplacesRequestsOnly(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	m := &dashboard{ctx: t.Context(), width: 90, height: 22}
	defer m.queue.invalidate()
	m.stage(pendingItem{target: "cat/a"})
	m.pendingToggle()
	m.update(pendingReady{m.queue.serial, &pendingReview{stage: "install", digest: "old"}})
	m.key("w")
	m.update(tea.PasteMsg{Content: "first"})
	m.key("enter")
	if !strings.Contains(m.notice, "Saved draft") {
		t.Fatal(m.notice)
	}
	m.stage(pendingItem{target: "cat/b"})
	serial := m.queue.serial
	m.key("o")
	m.key("enter")
	if m.confirm == nil || m.confirm.name != "draft" {
		t.Fatal("missing replacement prompt")
	}
	m.key("n")
	if len(m.queue.current()) != 2 {
		t.Fatal("cancel changed requests")
	}
	m.key("o")
	m.key("enter")
	if m.key("y") == nil || m.queue.result != nil || len(m.queue.current()) != 1 {
		t.Fatal("missing fresh review")
	}
	m.update(pendingReady{serial, &pendingReview{digest: "stale"}})
	if m.queue.result != nil {
		t.Fatal("accepted superseded review")
	}
	m.key("U")
	if len(m.queue.current()) != 2 || m.queue.result != nil {
		t.Fatal("undo should restore requests only")
	}
	m.key("Y")
	if len(m.queue.current()) != 1 || m.queue.current()["cat/a"].target != "cat/a" {
		t.Fatal("redo failed")
	}
}

func TestPendingDecisionCannotApply(t *testing.T) {
	m := &dashboard{ctx: t.Context(), width: 100, height: 24}
	defer m.queue.invalidate()
	m.stage(pendingItem{target: "cat/a"})
	m.pendingToggle()
	r := &pendingReview{stage: "install", digest: "review"}
	m.update(pendingReady{m.queue.serial, r})
	if m.key("d") == nil || !m.loading {
		t.Fatal("comparison should run asynchronously")
	}
	stale := deskLoaded{id: m.id, page: deskPage{request: screenRequest{name: "decision"}, title: "WITHOUT cat/a"}}
	m.key("esc")
	m.update(stale)
	if m.page.request.name != "pending" {
		t.Fatal("accepted cancelled comparison")
	}
	m.key("d")
	stale.id = m.id
	m.update(stale)
	m.key("U")
	m.key("A")
	if m.confirm != nil || m.queue.result != r || len(m.queue.current()) != 1 {
		t.Fatal("comparison changed pending state")
	}
	m.key("P")
	if m.page.request.name != "pending" || m.queue.result != r {
		t.Fatal("did not return to original review")
	}
}

func TestDashboardBackgroundHealth(t *testing.T) {
	m := &dashboard{ctx: t.Context(), width: 120, height: 30}
	m.page = deskPage{title: "SYSTEM", request: screenRequest{name: "tui"}}
	m.page.add("Packages", "", "")
	m.page.add("Health", "", "")
	m.page.refilter()
	check := m.homeCheck()
	if check == nil || !strings.Contains(m.render(), "Health loading") {
		t.Fatal(m.render())
	}
	first := m.health
	m.key("j")
	if m.page.current().name != "Health" || m.loading {
		t.Fatal("navigation blocked")
	}
	m.key("P")
	m.homeCheck()
	if m.health != nil || check() != nil {
		t.Fatal("home work was not cancelled")
	}
	m.key("P")
	m.homeCheck()
	m.update(healthReady{job: first, err: errors.New("stale")})
	if !strings.Contains(m.render(), "Health loading") {
		t.Fatal(m.render())
	}
	for _, tc := range []struct {
		r    healthReport
		err  error
		want string
	}{
		{healthReport{}, nil, "Health unknown"},
		{healthReport{}, errors.New("unreadable"), "Health check failed"},
		{healthReport{Status: "clear", rescueReport: rescueReport{Records: 1}}, nil, "Health unknown"},
		{healthReport{Status: "clear", rescueReport: rescueReport{Records: 2, DependenciesChecked: true}}, nil, "Healthy · 2 installed records"},
		{healthReport{rescueReport: rescueReport{Findings: []rescueFinding{{Area: "journal", Problem: "incomplete", Next: "arise recover status"}}}}, nil, "1 finding"},
	} {
		m.update(healthReady{m.health, tc.r, tc.err})
		for _, width := range []int{42, 120} {
			m.width = width
			body := ansi.Strip(m.render())
			if !strings.Contains(body, tc.want) {
				t.Fatalf("%s missing: %s", tc.want, body)
			}
			if width == 120 && len(tc.r.Findings) > 0 && !strings.Contains(body, "arise recover status") {
				t.Fatal(body)
			}
		}
	}
}

func TestDashboardHealthDrillDown(t *testing.T) {
	m := &dashboard{ctx: t.Context(), width: 100, height: 24}
	m.page = deskPage{title: "SYSTEM", request: screenRequest{name: "tui"}}
	m.page.add("System health", "", "", screenRequest{name: "doctor"})
	m.page.refilter()
	m.homeCheck()
	free := uint64(10 << 30)
	r := healthReport{Status: "attention", WorkFree: &free, SerialOnly: true, Next: "arise recover status", rescueReport: rescueReport{Records: 77, Findings: []rescueFinding{{Area: "journal", Subject: "example", Problem: "interrupted", Next: "arise recover status"}}}}
	m.update(healthReady{job: m.health, report: r})
	if !strings.Contains(ansi.Strip(m.render()), "one build at a time") {
		t.Fatal(m.render())
	}
	open := m.key("enter")
	m.homeCheck()
	if m.health != nil {
		t.Fatal("health job left running")
	}
	m.update(open())
	if m.page.request.name != "doctor" || !strings.Contains(m.page.summary, "77 installed records") || len(m.page.rows) != 2 || m.page.rows[1].name != "example" {
		t.Fatal(m.render())
	}
}
