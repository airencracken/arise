//go:build tui

package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/airencracken/arise/internal/color"
	"github.com/airencracken/arise/internal/dispatchconf"
	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/journal"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/nameindex"
	"github.com/charmbracelet/x/ansi"
)

func TestDeskRoutes(t *testing.T) {
	for _, name := range []string{"clean", "doctor", "news", "depclean", "dispatch-conf", "profile", "recover", "search", "use", "alternatives", "overlays", "commands", "libraries", "rescue", "python-cleaner", "perl-cleaner"} {
		args := []string{"--tui"}
		if r, err := dashboardRequest(name, args); !terminalRoute(name, args) || err != nil || r.name != name {
			t.Fatalf("%s: %v %v", name, r, err)
		}
		if _, err := dashboardRequest(name, append(args, "--apply")); err == nil {
			t.Fatal("accepted mutation", name)
		}
	}
	if terminalRoute("clean", []string{"all", "--apply"}) || terminalRoute("history", []string{"--tui"}) {
		t.Fatal("intercepted existing handler")
	}
	if r, err := dashboardRequest("search", []string{"--tui", "cat/tool"}); r.arg != "cat/tool" || err != nil {
		t.Fatal(r, err)
	}
}

func TestDeskNavigation(t *testing.T) {
	m := &dashboard{ctx: t.Context(), width: 120, height: 24, page: deskPage{title: "Test"}}
	m.page.add("unrelated", "", "wayland in body")
	m.page.add("wayland-protocols", "", "prefix")
	m.page.add("dev-libs/wayland", "", "# Title\n"+strings.Repeat("abc\x1b[2J\n", 40))
	m.page.refilter()
	m.key("/")
	m.Update(tea.PasteMsg{Content: "Wayland"})
	if !slices.Equal(m.page.visible, []int{2, 1, 0}) {
		t.Fatal(m.page.visible)
	}
	m.key("enter")
	m.key("tab")
	for _, w := range []int{42, 83, 84, 120} {
		m.Update(tea.WindowSizeMsg{Width: w, Height: 13})
		view := ansi.Strip(m.render())
		if !strings.Contains(view, "Title") || !strings.Contains(view, "\\x1b") || strings.Count(view, "\n") > 13 {
			t.Fatal(view)
		}
		for _, l := range strings.Split(view, "\n") {
			if ansi.StringWidth(l) > w {
				t.Fatal(w, l)
			}
		}
	}
	m.key("end")
	if m.page.scroll == 0 {
		t.Fatal("details did not scroll")
	}
	m.key("esc")
	m.key("/")
	m.key("z")
	m.key("esc")
	if m.page.current().name != "dev-libs/wayland" {
		t.Fatal(m.page.current())
	}
	m.key("esc")
	if m.page.filter != "" || m.page.current().name != "unrelated" {
		t.Fatal(m.page.current())
	}
	m.loading = true
	id := m.id
	m.key("esc")
	m.accept(deskLoaded{id: id, page: deskPage{title: "Late"}})
	if m.page.title != "Test" || m.loading {
		t.Fatal("stale result accepted")
	}
	m.accept(deskLoaded{id: m.id, page: deskPage{title: "New", request: screenRequest{name: "news"}}})
	m.key("esc")
	if m.page.title != "Test" {
		t.Fatal("lost parent")
	}
	m.child = testExplorer(t)
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.child != nil {
		t.Fatal("stuck in child")
	}
}

func TestDeskNews(t *testing.T) {
	f := gitTestFixture(t)
	prevWorld, prevDB := *worldFile, *dbPath
	*worldFile, *dbPath = filepath.Join(f.root, "world"), filepath.Join(f.root, "missing")
	t.Cleanup(func() { *worldFile, *dbPath = prevWorld, prevDB })
	healthWrite(t, *worldFile, "cat/tool\n")
	id := "2026-03-12-tool"
	article := filepath.Join(f.repo, "metadata/news", id, id+".en.txt")
	marker := filepath.Join(f.root, "var/lib/gentoo/news/news-gentoo.unread")
	healthWrite(t, marker, id+"\n")
	probe := filepath.Join(f.root, "executed")
	body := "Title: Upgrade\nRevision: 1\nNews-Item-Format: 2.0\nDisplay-If-Installed: cat/tool\n\nInspect your settings\nemerge cat/tool\n$(touch " + probe + ")\n"
	healthWrite(t, article, body)
	p, err := deskNews(t.Context())
	if err != nil || len(p.rows) != 1 || p.rows[0].tag != "unread" || len(p.rows[0].extra) != 1 {
		t.Fatalf("%+v %v", p.rows, err)
	}
	req := p.rows[0].extra[0].target
	impact, err := deskImpact(t.Context(), req)
	if err != nil || len(impact.rows) == 0 {
		t.Fatal(impact.summary, err)
	}
	if _, err := os.Stat(probe); !os.IsNotExist(err) {
		t.Fatal("ran news")
	}
	if err := acknowledge(t.Context(), req); err == nil {
		t.Fatal("acknowledged on mounted root")
	}
	if got, err := os.ReadFile(marker); err != nil || string(got) != id+"\n" {
		t.Fatal(string(got), err)
	}
	healthWrite(t, article, body+"updated\n")
	if _, err := checkArticle(t.Context(), req); err == nil {
		t.Fatal("stale article accepted")
	}
}

func TestDeskUse(t *testing.T) {
	f := gitTestFixture(t)
	pkg := filepath.Join(*vdbDir, "cat/tool-1")
	healthWrite(t, filepath.Join(pkg, "IUSE"), "audio codec\n")
	healthWrite(t, filepath.Join(f.repo, "profiles/use.local.desc"), "cat/tool:codec - Enable my codec\n")
	healthWrite(t, filepath.Join(*portageConfigRoot, "package.use"), "cat/tool -codec\n")
	p, err := deskUse(t.Context(), "codec")
	if err != nil || len(p.rows) != 1 || p.rows[0].tag != "unknown" {
		t.Fatalf("missing USE: %+v %v", p.rows, err)
	}
	healthWrite(t, filepath.Join(pkg, "USE"), "codec\n")
	p, err = deskUse(t.Context(), "codec")
	if err != nil || len(p.rows) != 1 || p.rows[0].tag != "on" || !strings.Contains(p.rows[0].text, "Enable my codec") || !strings.Contains(p.rows[0].text, "Package USE   -codec") {
		t.Fatalf("current vs installed: %+v %v", p.rows, err)
	}
	m := testExplorer(t)
	change, err := compareWorldFlag(t.Context(), m.session, screenRequest{arg: "codec", flag: "+"})
	if err != nil || !strings.Contains(change.summary, "1 → 2 builds") || m.session.solve(t.Context(), nil).Builds != 1 {
		t.Fatal(change.summary, err)
	}
	if _, err := compareWorldFlag(t.Context(), m.session, screenRequest{arg: "broken", flag: "+"}); err == nil {
		t.Fatal("accepted conflict")
	}
}

func TestDeskDepclean(t *testing.T) {
	db := cleanupFixture(t)
	p, err := deskDepclean(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range p.rows {
		if r.name == "cat/client-1" && strings.Contains(r.text, "→ cat/old-1") && r.next.arg == "=cat/client-1" {
			if _, err := os.Stat(filepath.Join(db, r.name)); err != nil {
				t.Fatal(err)
			}
			return
		}
	}
	t.Fatalf("expected dependency: %+v", p.rows)
}

func TestDeskReview(t *testing.T) {
	root := t.TempDir()
	t.Setenv("ROOT", root)
	opts := dispatchconf.DefaultOptions()
	opts.Root = root
	opts.ArchiveDir = filepath.Join(root, "archive")
	opts.Protect = []string{"/etc"}
	current := filepath.Join(root, "etc/test")
	healthWrite(t, current, "# keep\na=1\n")
	healthWrite(t, filepath.Join(root, "etc/._cfg0001_test"), "# keep\na=2\nb=3\n")
	found, err := dispatchconf.Discover(opts)
	if err != nil || len(found) != 1 {
		t.Fatal(found, err)
	}
	s, err := dispatchconf.ReviewOptions(opts, found[0])
	if err != nil {
		t.Fatal(err)
	}
	m := &dashboard{ctx: t.Context(), width: 130, height: 24, page: selectionPage(s, current, nil)}
	m.page.request = screenRequest{name: "dispatch-conf", arg: current}
	m.page.refilter()
	for _, w := range []int{130, 84, 60} {
		m.width = w
		m.page.focus = true
		view := ansi.Strip(m.render())
		for _, want := range []string{"# keep", "- a=1", "+ a=2", "+ b=3"} {
			if !strings.Contains(view, want) {
				t.Fatal(view)
			}
		}
	}
	m.page.focus = false
	m.key("end")
	m.key("space")
	m.key("u")
	if !m.page.focus || m.page.current().text != "# keep\na=1\nb=3\n" || m.confirm != nil || !strings.Contains(ansi.Strip(m.render()), "# keep") {
		t.Fatal(m.render())
	}
	m.key("u")
	if m.confirm != nil {
		t.Fatal("write allowed on alternate root")
	}
}

func TestDeskAlternatives(t *testing.T) {
	f := gitTestFixture(t)
	probe := filepath.Join(f.root, "sourced")
	healthWrite(t, filepath.Join(f.root, "etc/env.d/99editor"), "EDITOR=$(touch "+probe+")\n")
	p, err := deskAlternatives()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(probe); !os.IsNotExist(err) {
		t.Fatal("executed env.d")
	}
	for _, r := range p.rows {
		if r.name == "Editor" && strings.Contains(r.text, "EDITOR=$(touch") {
			return
		}
	}
	t.Fatal("missing stored editor")
}

func TestDeskRecoveryAndStorage(t *testing.T) {
	f := gitTestFixture(t)
	old := *journalDir
	*journalDir = filepath.Join(f.root, "var/tmp/arise/journal")
	t.Cleanup(func() { *journalDir = old })
	j, err := journal.Begin(*journalDir, f.root)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.root, "etc/probe")
	if err = j.Capture(path); err != nil {
		t.Fatal(err)
	}
	healthWrite(t, path, "mine")
	p, err := deskJournals(t.Context(), "")
	if err != nil || len(p.rows) != 1 || p.rows[0].tag != "active" {
		t.Fatalf("%+v %v", p.rows, err)
	}
	paths, err := loadDesk(t.Context(), p.rows[0].next)
	if err != nil || len(paths.rows) != 1 || paths.rows[0].name != "etc/probe" {
		t.Fatal(paths.rows, err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "mine" {
		t.Fatal("unexpected rollback", err)
	}
	if err := j.Commit(); err != nil {
		t.Fatal(err)
	}
	p, err = deskStorage(t.Context(), "journals")
	if err != nil || !strings.Contains(p.summary, "Preview only") {
		t.Fatal(p.summary, err)
	}
	if _, err := journal.Open(j.Dir()); err != nil {
		t.Fatal("removed journal", err)
	}
}

func TestDeskProfileComparison(t *testing.T) {
	f := gitTestFixture(t)
	healthWrite(t, filepath.Join(f.repo, "profiles/profiles.desc"), "amd64 other stable\namd64 local stable\n")
	healthWrite(t, filepath.Join(f.repo, "profiles/other/parent"), "../local\n")
	healthWrite(t, filepath.Join(f.repo, "profiles/other/eapi"), "8\n")
	healthWrite(t, filepath.Join(f.repo, "profiles/other/make.defaults"), "USE=\"codec\"\n")
	p, err := deskProfiles(t.Context())
	if err != nil || len(p.rows) != 2 || p.rows[0].tag != "active" {
		t.Fatal(p.rows, err)
	}
	p.refilter()
	m := &dashboard{ctx: t.Context(), page: p, width: 110, height: 24}
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if cmd == nil {
		t.Fatal("highlight did not request profile comparison")
	}
	m.Update(cmd())
	if view := ansi.Strip(m.render()); !strings.Contains(view, "codec") || !strings.Contains(view, "Local overrides excluded") {
		t.Fatal(view)
	}
	diff, err := loadDesk(t.Context(), p.rows[1].next)
	if err != nil || len(diff.rows) < 2 || !strings.Contains(diff.rows[len(diff.rows)-1].text, "local") || !strings.Contains(diff.rows[0].text, "codec") {
		t.Fatal(diff.rows, err)
	}
	for _, r := range diff.rows {
		if r.name == "USE" && strings.Contains(r.text, "codec") && strings.Contains(r.text, "make.defaults:1") {
			return
		}
	}
	t.Fatal(diff.rows)
}

func TestDeskHomeAndDoctor(t *testing.T) {
	f := gitTestFixture(t)
	healthWrite(t, filepath.Join(f.root, "var/db/pkg/cat/tool-1/RDEPEND"), "${DEPEND}\n")
	m := &dashboard{ctx: t.Context(), width: 120, height: 24, page: deskPage{request: screenRequest{name: "tui"}}}
	m.Update(m.Init()())
	if m.notice != "" || len(m.page.rows) != 20 {
		t.Fatal(m.notice, m.page.title)
	}
	for _, view := range []string{"sets", "slots", "binaries"} {
		found := false
		for _, row := range m.page.rows {
			if row.next.name == view {
				found = true
			}
		}
		if !found {
			t.Errorf("missing dashboard tool %s", view)
		}
	}
	m.page.filter = "system health"
	m.page.refilter()
	m.Update(m.key("enter")())
	if m.notice != "" || len(m.page.rows) == 0 || !strings.Contains(m.page.summary, "unchecked") {
		t.Fatal(m.notice, m.page.summary)
	}
	m.key("esc")
	if m.page.current().name != "System health" {
		t.Fatal("lost dashboard position")
	}
}

func TestDeskPackageHighlight(t *testing.T) {
	f := gitTestFixture(t)
	original := *dbPath
	t.Cleanup(func() { *dbPath = original })
	*dbPath = filepath.Join(f.root, "db")
	db, err := ingest.OpenDB(*dbPath)
	if err != nil {
		t.Fatal(err)
	}
	records := make(chan *metadata.PackageMetadata, 4)
	for _, v := range []string{"1.9", "9999", "1.10"} {
		records <- &metadata.PackageMetadata{Category: "cat", Package: "tool", Version: v, Repository: "gentoo", EAPI: "8", SLOT: "0", DESCRIPTION: "Utility version " + v, HOMEPAGE: "https://example.org"}
	}
	records <- &metadata.PackageMetadata{Category: "cat", Package: "other", Version: "2", Repository: "gentoo", EAPI: "8", SLOT: "0", DESCRIPTION: "Other package"}
	close(records)
	if _, err = ingest.Ingest(db, records); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	if err = nameindex.Write(nameindex.Path(*dbPath), []string{"cat/other", "cat/tool"}); err != nil {
		t.Fatal(err)
	}
	m := &dashboard{ctx: t.Context(), width: 120, height: 24, page: deskPage{request: screenRequest{name: "search"}}}
	_, first := m.Update(m.Init()())
	if first == nil {
		t.Fatal("no preview on initial load", m.notice)
	}
	stale := first()
	_, second := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if second == nil {
		t.Fatal("no preview on movement")
	}
	m.Update(stale)
	if strings.Contains(ansi.Strip(m.render()), "Other package") {
		t.Fatal("stale preview replaced selection")
	}
	m.Update(second())
	for _, width := range []int{42, 80, 120} {
		m.width = width
		view := ansi.Strip(m.render())
		for _, want := range []string{"Utility version 1.10", "Installed   1:0", "1.10::gentoo"} {
			if !strings.Contains(view, want) {
				t.Fatalf("%d missing %s\n%s", width, want, view)
			}
		}
	}
	if _, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter}); cmd != nil || m.page.current().name != "1.10::gentoo" || len(m.page.rows) != 4 || !m.page.rows[3].local || m.page.rows[3].name != "1::gentoo" {
		t.Fatal(m.page.title)
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	_, up := m.Update(tea.KeyPressMsg{Code: tea.KeyUp})
	if up == nil {
		t.Fatal("stale result cached")
	}
	_, down := m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if down != nil || up() != nil {
		t.Fatal("preview did not cancel or reuse cached result")
	}
	m.key("/")
	_, cmd := m.Update(tea.PasteMsg{Content: "other"})
	if cmd == nil {
		t.Fatal("no preview during filter")
	}
	m.Update(cmd())
	if !strings.Contains(ansi.Strip(m.render()), "Other package") {
		t.Fatal(m.render())
	}
}

func TestDeskUseHeadings(t *testing.T) {
	gitTestFixture(t)
	healthWrite(t, filepath.Join(*vdbDir, "cat/tool-1/IUSE"), "codec\n")
	for flag, want := range map[string]string{"": "Packages", "codec": "Built with flag"} {
		p, err := deskUse(t.Context(), flag)
		if err != nil {
			t.Fatal(err)
		}
		p.refilter()
		for _, width := range []int{42, 84, 120} {
			m := &dashboard{ctx: t.Context(), page: p, width: width, height: 15}
			if header := strings.Split(ansi.Strip(m.render()), "\n")[2]; !strings.Contains(header, want) {
				t.Fatal(header)
			}
		}
	}
}

func TestDeskVisualDiff(t *testing.T) {
	old := color.UseColor
	t.Cleanup(func() { color.UseColor = old })
	color.UseColor = true
	middle := strings.Repeat("shared=ok\n", 16)
	p := deskPage{title: "COMPARE"}
	r := p.add("Changes", "compare", "")
	r.diff = configDiff("port=9\n"+middle+"old=1\n", "port=10\n"+middle+"extra=2\n")
	p.refilter()
	m := &dashboard{ctx: t.Context(), width: 120, height: 17, page: p}
	view := m.render()
	if !strings.Contains(view, m.danger(terminalCell(" 1 - port=9", m.page.comparison.column))) || !strings.Contains(view, m.positive(" 1 + port=10")) {
		t.Fatal(view)
	}
	m.key("tab")
	m.key("n")
	m.key("n")
	view = ansi.Strip(m.render())
	if strings.Contains(view, "Items") || !strings.Contains(view, "18 - old=1") || !strings.Contains(view, "18 + extra=2") || !strings.Contains(view, "2/2") {
		t.Fatal(view)
	}
	m.width = 44
	color.UseColor = false
	view = m.render()
	if strings.Contains(view, "\x1b") || !strings.Contains(view, "18 + extra=2") {
		t.Fatal(view)
	}
	m.key("N")
	if !strings.Contains(m.render(), "1 - port=9") {
		t.Fatal(m.render())
	}
}

func TestDeskNewsCurrentAndArchive(t *testing.T) {
	f := gitTestFixture(t)
	for _, item := range []struct{ id, title, pkg string }{
		{"2026-01-01-local", "Current read", "cat/tool"},
		{"2026-01-02-old", "Archived read", "cat/gone"},
		{"2026-01-03-other", "Archived unread", "cat/gone"},
		{"2026-01-04-notice", "Current unread", "cat/tool"},
	} {
		healthWrite(t, filepath.Join(f.repo, "metadata/news", item.id, item.id+".en.txt"), "Title: "+item.title+"\nNews-Item-Format: 2.0\nRevision: 1\nDisplay-If-Installed: "+item.pkg+"\n\nText\n")
	}
	marker := filepath.Join(f.root, "var/lib/gentoo/news/news-gentoo.unread")
	const unread = "2026-01-04-notice\n2026-01-03-other\n"
	healthWrite(t, marker, unread)
	m := &dashboard{ctx: t.Context(), width: 80, height: 24, page: deskPage{request: screenRequest{name: "news"}}}
	m.update(m.Init()())
	p := &m.page
	if len(p.visible) != 2 || p.current().name != "Current unread" || !strings.Contains(ansi.Strip(m.render()), "i all") {
		t.Fatal(m.render())
	}
	m.key("j")
	m.key("i")
	if len(p.visible) != 4 || p.current().name != "Current read" || !strings.Contains(ansi.Strip(m.render()), "i current") {
		t.Fatal(m.render())
	}
	selectSort(t, m, "Name")
	m.update(m.key("r")())
	if len(p.visible) != 4 || p.current().name != "Archived read" {
		t.Fatal(m.render())
	}
	m.key("/")
	m.update(tea.PasteMsg{Content: "Archived"})
	m.key("enter")
	m.key("i")
	if len(p.visible) != 0 || !strings.Contains(ansi.Strip(m.render()), "i shows all") {
		t.Fatal(m.render())
	}
	m.key("i")
	if len(p.visible) != 2 || p.order.key != "Name" {
		t.Fatal(m.render())
	}
	if got, err := os.ReadFile(marker); err != nil || string(got) != unread {
		t.Fatal(string(got), err)
	}
}

func TestDeskWhyCycleReturnsToPriorSelection(t *testing.T) {
	a, b := screenRequest{name: "why", arg: "=cat/a-1"}, screenRequest{name: "why", arg: "=cat/b-1"}
	m := dashboard{ctx: t.Context(), page: deskPage{title: "DEPENDENCY PATHS", request: a}}
	m.page.add("cat/a-1", "path", "")
	m.page.add("cat/b-1", "needs", "", b)
	m.page.refilter()
	m.page.cursor = 1
	next := deskPage{title: "DEPENDENCY PATHS", request: b}
	next.add("cat/a-1", "needs", "", a)
	next.refilter()
	m.accept(deskLoaded{page: next})
	if m.page.summary != "cat/a-1 → cat/b-1" {
		t.Fatal(m.page.summary)
	}
	if cmd := m.activate("enter"); cmd != nil || m.page.request != a || m.page.cursor != 1 || len(m.stack) != 0 {
		t.Fatal("cycle did not restore earlier page")
	}
}

func TestDeskSetToRetirement(t *testing.T) {
	cleanupFixture(t)
	old := *dbPath
	t.Cleanup(func() { *dbPath = old })
	*dbPath = t.TempDir()
	healthWrite(t, filepath.Join(localSetDir(), "server"), "cat/old:0\n")
	req := screenRequest{name: "sets", arg: "@server"}
	for _, key := range []string{"m", "v", "d", ""} {
		page, err := loadDesk(t.Context(), req)
		if err != nil {
			t.Fatal(req, err)
		}
		page.request = req
		page.refilter()
		for _, width := range []int{42, 80, 120} {
			m := &dashboard{ctx: t.Context(), width: width, height: 18, page: page}
			view := m.render()
			for _, line := range strings.Split(view, "\n") {
				if ansi.StringWidth(line) > width {
					t.Fatalf("%s exceeds %d: %q", req.name, width, ansi.Strip(line))
				}
			}
			if !strings.Contains(ansi.Strip(view), "cat/old") {
				t.Errorf("%s %d: %s", req.name, width, ansi.Strip(view))
			}
		}
		r := page.current()
		if key == "" {
			if req.name != "retirement" || len(page.rows) != 2 || page.rows[1].next.arg != "=cat/client-1" {
				t.Fatalf("%+v", page.rows)
			}
			break
		}
		i := slices.IndexFunc(r.extra, func(a deskAction) bool { return a.key == key })
		if i < 0 {
			t.Fatalf("%s missing %s", req.name, key)
		}
		req = r.extra[i].target
	}
}

func TestReviewSetsRequireRecipeChoice(t *testing.T) {
	for _, name := range []string{"@downgrade", "@unavailable"} {
		page := memberPage(browseRow{Name: name, Data: map[string]any{"members": []string{"cat/old:0"}, "description": "Inspect installed slots"}})
		row := page.rows[0]
		if row.next.name != "versions" || row.next.arg != "cat/old" || slices.ContainsFunc(row.extra, func(a deskAction) bool { return a.target.name == "explore" }) {
			t.Errorf("%s offered a generic update: %+v", name, row)
		}
	}
}
