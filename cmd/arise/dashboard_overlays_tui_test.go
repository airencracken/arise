//go:build tui

package main

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/charmbracelet/x/ansi"
)

func TestDeskInstalledOnly(t *testing.T) {
	gitTestFixture(t)
	m := &dashboard{ctx: t.Context(), width: 42, height: 15, page: deskPage{title: "PACKAGES", request: screenRequest{name: "search"}}}
	p := &m.page
	p.add("cat/other", "", "")
	p.add("cat/tool", "installed", "").local = true
	p.add("cat/vim", "installed", "").local = true
	p.refilter()
	m.key("end")
	m.key("i")
	if len(p.visible) != 2 || p.current().name != "cat/vim" || !strings.Contains(ansi.Strip(m.render()), "INSTALLED") {
		t.Fatal(m.render())
	}
	m.key("/")
	m.key("i")
	if p.filter != "i" || !p.localOnly || len(p.visible) != 1 {
		t.Fatal("i did not edit the query")
	}
	m.key("enter")
	m.key("i")
	if p.filter != "i" || p.localOnly {
		t.Fatal(m.render())
	}
	m.key("esc")
	m.key("/")
	for _, r := range "other" {
		m.key(string(r))
	}
	m.key("enter")
	m.key("i")
	if p.current() != nil || !strings.Contains(ansi.Strip(m.render()), "i shows all") {
		t.Fatal(m.render())
	}
	m.key("i")
	if p.current().name != "cat/other" || p.filter != "other" {
		t.Fatal(m.render())
	}
}

func TestDeskRepositoryPackages(t *testing.T) {
	f := gitTestFixture(t)
	original := *dbPath
	t.Cleanup(func() { *dbPath = original })
	*dbPath = filepath.Join(f.root, "db")
	db, err := ingest.OpenDB(*dbPath)
	if err != nil {
		t.Fatal(err)
	}
	records := make(chan *metadata.PackageMetadata, 3)
	for _, pkg := range []string{"extra", "tool"} {
		records <- &metadata.PackageMetadata{Repository: "overlay", Category: "cat", Package: pkg, Version: "2", EAPI: "8", SLOT: "0", DESCRIPTION: "Overlay recipe"}
	}
	records <- &metadata.PackageMetadata{Repository: "gentoo", Category: "cat", Package: "tool", Version: "3", EAPI: "8", SLOT: "0", DESCRIPTION: "Main recipe"}
	close(records)
	if _, err := ingest.Ingest(db, records); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, repo := range []string{"gentoo", "overlay"} {
		m := &dashboard{ctx: t.Context(), page: deskPage{request: screenRequest{name: "search", flag: repo, arg: "tool"}}}
		m.accept(m.Init()().(deskLoaded))
		row := m.page.current()
		if row == nil || row.name != "cat/tool" || row.extra[0].target.arg != "cat/tool::"+repo {
			t.Fatal(repo, m.notice, row)
		}
		versions, err := loadDesk(t.Context(), row.next)
		want := 1
		if repo == "gentoo" {
			want = 2
		}
		if err != nil || len(versions.rows) != want || !strings.HasSuffix(versions.rows[0].name, "::"+repo) {
			t.Fatal(repo, err, versions.summary)
		}
		m.key("i")
		m.accept(m.key("r")().(deskLoaded))
		if !m.page.localOnly || m.page.filter != "tool" || (m.page.current() != nil) != (repo == "gentoo") {
			t.Fatal(repo, m.page.summary)
		}
	}
	// Recipes can disappear entirely while an installed package remains.
	healthWrite(t, filepath.Join(*vdbDir, "cat/tool-1/repository"), "former\n")
	p, err := deskPackages(t.Context(), "former")
	if err != nil || len(p.rows) != 1 || !p.rows[0].local || p.rows[0].name != "cat/tool" {
		t.Fatal(err, p.summary)
	}
}

const overlayXML = `<repositories>
 <repo><name>former</name></repo>
 <repo><name>example</name><description lang="fr">Autre</description>
 <description lang="en">Window managers</description>
 <homepage>https://user:secret@example.org/home?secret</homepage></repo>
 <repo><name>gentoo</name></repo>
 <repo><name>../invalid</name></repo>
 </repositories>`

func TestDeskOverlays(t *testing.T) {
	f := gitTestFixture(t)
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	healthWrite(t, filepath.Join(*portageConfigRoot, "repos.conf"), "[DEFAULT]\n[gentoo]\nlocation = "+f.repo+"\nsync-uri = https://user:secret@example.org/repo?secret\n[private]\nlocation = /opt/local\n")
	healthWrite(t, filepath.Join(*vdbDir, "cat/tool-1/repository"), "former\n")
	m := &dashboard{ctx: t.Context(), width: 84, height: 20, page: deskPage{request: screenRequest{name: "overlays"}}}
	m.Update(m.Init()())
	p := &m.page
	if len(p.rows) != 3 || !strings.Contains(p.summary, "No catalog") {
		t.Fatal(p.summary, m.notice)
	}
	file := filepath.Join(cache, "eselect-repo/repositories.xml")
	healthWrite(t, file, overlayXML)
	m.Update(m.key("r")())
	if len(p.rows) != 4 || p.rows[0].name != "gentoo" || p.rows[1].name != "private" || p.rows[2].name != "former" || p.rows[3].name != "example" {
		t.Fatal(p.rows)
	}
	for _, r := range p.rows {
		if strings.Contains(r.text, "secret") {
			t.Fatal("URL credentials leaked")
		}
	}
	if !strings.Contains(p.rows[2].text, "cat/tool") || p.rows[2].next.flag != "former" || p.rows[3].next.name != "" {
		t.Fatal(p.rows)
	}
	p.filter = "window"
	p.refilter()
	if len(p.visible) != 1 || p.current().name != "example" {
		t.Fatal(m.render())
	}
	m.key("i")
	if p.current() != nil {
		t.Fatal("catalog-only entry in local list")
	}
	m.key("esc")
	if len(p.visible) != 3 {
		t.Fatal(p.summary)
	}
	healthWrite(t, file, "<bad/>")
	m.Update(m.key("r")())
	if !p.localOnly || len(p.visible) != 3 || !strings.Contains(p.summary, "Unreadable") {
		t.Fatal(m.render())
	}
}

type catalogTransport func(*http.Request) (*http.Response, error)

func (rt catalogTransport) RoundTrip(r *http.Request) (*http.Response, error) { return rt(r) }

func TestDeskCatalogFetch(t *testing.T) {
	gitTestFixture(t)
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	calls, status := 0, 200
	http.DefaultTransport = catalogTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != overlayCatalogURL || r.Method != "GET" {
			t.Fatalf("unexpected request %v", r.URL)
		}
		return &http.Response{StatusCode: status, Header: http.Header{"Location": {"https://example.org/"}}, Body: io.NopCloser(strings.NewReader(overlayXML))}, nil
	})
	m := &dashboard{ctx: t.Context(), page: deskPage{request: screenRequest{name: "overlays", arg: "example"}}}
	m.Update(m.Init()())
	if calls != 0 {
		t.Fatal("automatic network request")
	}
	m.Update(m.key("f")())
	if calls != 1 || m.page.current() == nil || m.page.current().name != "example" || len(m.stack) != 0 {
		t.Fatal(calls, m.notice, m.page.summary)
	}
	status = 302
	m.Update(m.key("f")())
	if calls != 2 || !strings.Contains(m.notice, "302") || m.page.current().name != "example" {
		t.Fatal(calls, m.notice)
	}
	m.Update(m.key("r")())
	if calls != 2 || m.page.current().name != "example" {
		t.Fatal(calls, m.notice)
	}
	if entries, err := os.ReadDir(cache); err != nil || len(entries) != 0 {
		t.Fatal("cache changed", entries, err)
	}
	for _, bad := range []string{"<repositories>", "<repositories/>", strings.Repeat(" ", maxOverlayCatalog+1) + overlayXML} {
		if _, err := readOverlayCatalog(strings.NewReader(bad), ""); err == nil {
			t.Fatal("invalid catalog accepted")
		}
	}
}

func TestDeskSelectInstalledVersion(t *testing.T) {
	f := gitTestFixture(t)
	old := *dbPath
	t.Cleanup(func() { *dbPath = old })
	*dbPath = filepath.Join(f.root, "db")
	for field, value := range map[string]string{"EAPI": "8", "repository": "former", "SLOT": "2", "CONTENTS": "dir /opt", "USE": "jpeg png"} {
		healthWrite(t, filepath.Join(*vdbDir, "cat/tool-2", field), value+"\n")
	}
	db, err := ingest.OpenDB(*dbPath)
	if err != nil {
		t.Fatal(err)
	}
	records := make(chan *metadata.PackageMetadata, 2)
	for _, repo := range []string{"gentoo", "overlay"} {
		records <- &metadata.PackageMetadata{Repository: repo, Category: "cat", Package: "tool", Version: "1", EAPI: "8", SLOT: "0", DESCRIPTION: "recipe"}
	}
	close(records)
	if _, err := ingest.Ingest(db, records); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	m := &dashboard{ctx: t.Context(), width: 100, height: 25, page: deskPage{request: screenRequest{name: "search", arg: "cat/tool"}}}
	defer m.queue.invalidate()
	m.accept(m.Init()().(deskLoaded))
	m.key("-")
	if len(m.queue.current()) != 0 || !strings.Contains(m.notice, "version") {
		t.Fatal("multi-slot removal staged without choosing a version", m.notice)
	}
	m.accept(m.key("enter")().(deskLoaded))
	if len(m.page.rows) != 3 {
		t.Fatalf("expected two recipes and one installed-only row, got %d", len(m.page.rows))
	}
	for _, row := range m.page.rows {
		if row.name == "1::overlay" {
			if row.local || row.extra[0].target.arg != "=cat/tool-1::overlay" {
				t.Fatal(row)
			}
		}
	}
	m.key("i")
	if len(m.page.visible) != 2 {
		t.Fatal("installed scope includes another repository")
	}
	m.key("G")
	if row := m.page.current(); row.name != "2::former" || !strings.Contains(row.text, "jpeg png") {
		t.Fatal(row)
	}
	m.key("+")
	if len(m.queue.current()) != 0 {
		t.Fatal("staged missing recipe")
	}
	m.key("-")
	if item := m.queue.current()["cat/tool"]; !item.remove || item.target != "=cat/tool-2::former" {
		t.Fatal(item)
	}
	m.key("g")
	m.key("+")
	if item := m.queue.current()["cat/tool"]; item.remove || item.target != "=cat/tool-1::gentoo" {
		t.Fatal(item)
	}
}
