//go:build tui

package main

import (
	"context"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
)

func testExplorer(t *testing.T) *explorer {
	t.Helper()
	cfg := resolve.DefaultResolveConfig()
	cfg.PortageConfig = &portage.Config{MakeConf: map[string]string{"ARCH": "amd64"}, CFLAGS: "-pipe"}
	cfg.NewUse, cfg.Pretend = true, true
	g := resolve.NewDepGraph()
	app := g.AddVersionFromRepository("cat/player", "1", "0", "0", false, nil, "amd64", "test")
	app.EAPI, app.DependencyMetadataKnown = "8", true
	app.IUse, app.Rdepend = "broken codec", "codec? ( cat/codec ) broken? ( cat/missing )"
	lib := g.AddVersionFromRepository("cat/codec", "1", "0", "0", false, nil, "amd64", "test")
	lib.EAPI, lib.DependencyMetadataKnown = "8", true
	s := &exploreSession{cfg: cfg, target: "cat/player", graph: g}
	base := s.solve(t.Context(), nil)
	if base.Problem != "" || base.Builds != 1 {
		t.Fatalf("baseline: %v %v", base.Problem, base.Actions)
	}
	return newExplorer(t.Context(), s, exploreChoices(base, s.target), base, base, nil)
}

func TestExploreResolveAgainstFreshPreview(t *testing.T) {
	m := testExplorer(t)
	d := useDraft{}
	if err := setDraftFlag(m.groups, m.session.target, d, "codec"); err != nil {
		t.Fatal(err)
	}
	p := m.session.solve(t.Context(), d)
	if p.Problem != "" || p.Builds != 2 || p.Actions[0].CPV != "cat/codec-1" || len(p.Actions[1].Prerequisites) != 1 {
		t.Fatalf("preview: %s %+v", p.Problem, p.Actions)
	}
	fresh := testExplorer(t).session
	fresh.cfg.PortageConfig.PackageUseRules = []portage.PackageUseRule{{Atom: "cat/player:0", Flags: []string{"codec"}}}
	want, err := resolve.Resolve(fresh.graph, []string{fresh.target}, fresh.cfg)
	if err != nil || !reflect.DeepEqual(p.Actions, previewActions(want.Install)) {
		t.Fatalf("fresh resolver disagrees: %v", err)
	}
	if len(m.session.cfg.PortageConfig.PackageUseRules) != 0 || !reflect.DeepEqual(m.base.Actions, m.session.solve(t.Context(), nil).Actions) {
		t.Fatal("preview leaked into baseline")
	}
	for format, edge := range map[string]string{"dot": "n0 -> n1", "mermaid": "n0 --> n1"} {
		var b strings.Builder
		if err := exportOrder(&b, format, p); err != nil || !strings.Contains(b.String(), edge) {
			t.Fatalf("export %s: %v %s", format, err, b.String())
		}
	}
}

func TestExploreHistoryAndStaleResults(t *testing.T) {
	m := testExplorer(t)
	for _, k := range []string{"/", "c", "o", "d", "e", "c", "enter"} {
		m.key(k)
	}
	first := m.key("space")
	if !m.pending || m.key("D") != nil {
		t.Fatal("pending plan export")
	}
	m.key("u")
	if first() != nil {
		t.Fatal("canceled edit ran")
	}
	m.Update(previewReady{m.serial - 1, explorePlan{Problem: "stale"}})
	if m.next.Problem != "" || m.pending || len(m.draft().use) != 0 {
		t.Fatal("undo lost to stale edit")
	}
	cmd := m.key("y")
	m.Update(cmd())
	if !strings.Contains(m.render(), "cat/codec-1") || !strings.Contains(m.render(), "cat/player:0 codec") {
		t.Fatal(m.render())
	}
	if m.key("c") != nil || !strings.Contains(m.render(), "append -O2 to  -pipe") {
		t.Fatal("compiler draft triggered resolution or invisible")
	}
	m.key("r")
	if m.next.Builds != 1 || m.draft().opt != 0 {
		t.Fatal("reset lost baseline")
	}
	m.key("c")
	if m.key("y") != nil || len(m.draft().use) != 0 {
		t.Fatal("stale redo history")
	}
}

func TestExploreBlockedAndLocked(t *testing.T) {
	m := testExplorer(t)
	m.Update(m.key("space")())
	if m.next.Problem == "" || !strings.Contains(m.render(), "Blocked") {
		t.Fatal(m.render())
	}
	var b strings.Builder
	if err := exportOrder(&b, "dot", m.next); err == nil || b.Len() != 0 {
		t.Fatal("exported conflict")
	}
	if d, _ := exploreDiff(m.base, m.next); d != nil {
		t.Fatal("misleading removals from failed plan")
	}
	m.key("u")
	m.groups[0][0].lock = "masked"
	if m.key("space") != nil || m.pending || m.next.Problem != "" {
		t.Fatal("profile lock bypassed")
	}
	for _, raw := range []string{"broken", "-missing", "other/player:codec", "-codec extra", ""} {
		if err := setDraftFlag(m.groups, m.session.target, useDraft{}, raw); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if m.session.solve(ctx, nil).Problem == "" {
		t.Fatal("canceled solve succeeded")
	}
}

func TestExploreOutputBoundaries(t *testing.T) {
	m := testExplorer(t)
	m.session.cfg.PortageConfig.CFLAGS = "\x1b]2;untrusted\x07"
	for _, size := range []tea.WindowSizeMsg{{Width: 10, Height: 1}, {Width: 42, Height: 13}, {Width: 80, Height: 24}} {
		m.Update(size)
		lines := strings.Split(m.render(), "\n")
		if len(lines) > size.Height {
			t.Fatal("view exceeds height")
		}
		for _, line := range lines {
			if strings.Contains(line, "\x1b]") || ansi.StringWidth(line) > size.Width {
				t.Fatalf("unsafe or oversized line %q", line)
			}
		}
	}
	p := explorePlan{Verified: true, plan: planvalidate.Plan{Actions: []planvalidate.Action{{Package: planvalidate.Package{CPV: "cat/app\"]\n%%{inject}%%"}}}}}
	var b strings.Builder
	if err := exportOrder(&b, "mermaid", p); err != nil || strings.Contains(b.String(), "%%") {
		t.Fatal("unsafe label")
	}
}

func TestExploreBlockedSummary(t *testing.T) {
	m := testExplorer(t)
	m.width, m.height = 96, 22
	m.next.Problem = "Need decoder fast\nTo apply USE settings:\n  printf '...' >> package.use | Missing library\x1b[2J"
	m.refreshDetails()
	view := ansi.Strip(m.View().Content)
	if !strings.Contains(view, "Need decoder fast | Missing library") || strings.Contains(view, "printf") || strings.Contains(view, `\nTo apply`) {
		t.Fatalf("blocked preview should show the causes without shell instructions: %s", view)
	}
}
