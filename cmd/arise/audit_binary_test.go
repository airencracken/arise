package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/vdb"
)

func TestAuditBinaryHosted(t *testing.T) {
	db := cleanupFixture(t)
	for k, v := range map[string]string{"CFLAGS": "-O3", "USE": "foo bar"} {
		if err := os.WriteFile(filepath.Join(db, "cat/client-1", k), []byte(v), 0644); err != nil {
			t.Fatal(err)
		}
	}
	var requests atomic.Int32
	host := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != "GET" || r.RequestURI != "/repo/Packages" {
			t.Errorf("unexpected request %v %v", r.Method, r.RequestURI)
			http.Error(w, "unexpected", 400)
			return
		}
		fmt.Fprintf(w, "VERSION: 0\nPACKAGES: 2\nCFLAGS: -O2\n\n")
		for _, id := range []string{"cat/client-2", "cat/new-2"} {
			fmt.Fprintf(w, "CPV: %s\nREPO: gentoo\nPATH: %s.gpkg.tar\nUSE: foo baz\nEAPI: 8\nSIZE: 100\nSHA512: %s\n\n", id, id, strings.Repeat("a", 128))
		}
	}))
	defer host.Close()
	old := http.DefaultTransport
	http.DefaultTransport = host.Client().Transport
	defer func() { http.DefaultTransport = old }()
	url := host.URL + "/repo"
	run := func(args ...string) string {
		t.Helper()
		var out, stderr bytes.Buffer
		if code := runBinaryAudit(t.Context(), args, &out, &stderr); code != 0 {
			t.Fatalf("code %d: %s", code, stderr.String())
		}
		return out.String()
	}
	out := run("--binhost", url, "--binhost", url+"/", "client", "new")
	for _, want := range []string{"cat/client-2", "cat/new-2", "+baz -bar", `CFLAGS (installed) "-O3" -> "-O2"`, "missing metadata"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %q", want, out)
		}
	}
	if requests.Load() != 1 || strings.Contains(out, "--getbinpkg") {
		t.Fatalf("unexpected lookup %d %s", requests.Load(), out)
	}
	if err := os.WriteFile(filepath.Join(*portageConfigRoot, "make.conf"), []byte("PORTAGE_BINHOST=\""+url+"\"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Schema string
		Rows   []struct{ Binaries []auditBinary }
	}
	out = run("--binhost", "configured", "--json", "client")
	if err := json.Unmarshal([]byte(out), &doc); err != nil || doc.Schema != "arise.audit-binary.v1" || len(doc.Rows) != 1 || len(doc.Rows[0].Binaries) != 1 || doc.Rows[0].Binaries[0].Preview != "" {
		t.Fatalf("bad document %s %v", out, err)
	}
	for _, bad := range []string{"http://example.invalid", "https://user:pass@example.org", "https://example.org?secret", "https://example.org#x"} {
		var out, stderr bytes.Buffer
		if runBinaryAudit(t.Context(), []string{"--binhost", bad, "client"}, &out, &stderr) == 0 || out.Len() != 0 || strings.Contains(stderr.String(), "secret") {
			t.Fatalf("bad host %s", stderr.String())
		}
	}
	if requests.Load() != 2 {
		t.Fatal(requests.Load())
	}
}

func TestAuditBinarySelection(t *testing.T) {
	p := vdb.Package{Category: "cat", Package: "demo", Version: "2", Slot: "0", Subslot: "0", Repository: "gentoo", Use: []string{"one"}}
	b := binpkg.BinPkgInfo{Category: "cat", Package: "demo", Version: "2", Slot: "0", Repository: "gentoo", EAPI: "8", Use: "one", CHOST: "target"}
	settings := []auditSetting{{Name: "CHOST", Local: "target"}}
	h := auditSource{name: "https://example.org", configured: true}
	wrong, old, other, changed, hook, arch := b, b, b, b, b, b
	wrong.Slot = "1"
	old.Version = "1"
	other.Package = "other"
	changed.Version = "3"
	changed.Use = "two"
	hook.DefinedPhases = "postinst"
	arch.CHOST = "other"
	if c := h.compare(p, settings, []*binpkg.BinPkgInfo{&wrong, &old, &other}); c.CPV != "" {
		t.Fatal(c)
	}
	for _, bad := range []*binpkg.BinPkgInfo{&hook, &arch} {
		c := h.compare(p, settings, []*binpkg.BinPkgInfo{bad})
		if c.Preview != "" || len(c.Blockers) == 0 {
			t.Fatal(c)
		}
	}
	c := h.compare(p, settings, []*binpkg.BinPkgInfo{&changed, &hook, &b})
	if c.CPV != "cat/demo-2" || !strings.Contains(c.Preview, "--pretend --getbinpkgonly --binpkg-respect-use =cat/demo-2") {
		t.Fatal(c)
	}
	c = h.compare(p, settings, []*binpkg.BinPkgInfo{&changed})
	if c.Preview != "" || !slices.Equal(c.USE, []string{"+two", "-one"}) {
		t.Fatal(c)
	}
}

func TestAuditWorldLocalBinary(t *testing.T) {
	db := cleanupFixture(t)
	cache := t.TempDir()
	previous := *binpkgDir
	*binpkgDir = cache
	t.Cleanup(func() { *binpkgDir = previous })
	meta := map[string][]byte{"CATEGORY": []byte("cat"), "PF": []byte("new-2"), "SLOT": []byte("0"), "EAPI": []byte("8"), "repository": []byte("gentoo"), "CFLAGS": []byte("-O2")}
	if err := binpkg.CreateGPKG(t.Context(), binpkg.GPKGCreateRequest{Path: filepath.Join(cache, "cat/new/new-2-1.gpkg.tar"), Basename: "new-2", ImageRoot: t.TempDir(), Metadata: meta}); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	if code := runWorldAudit(t.Context(), []string{"--binaries", "new"}, &out, &stderr, time.Now()); code != 0 || !strings.Contains(out.String(), "arise --pretend --usepkgonly --binpkg-respect-use =cat/new-2") {
		t.Fatalf("%d %s %s", code, out.String(), stderr.String())
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(db, "cat/new-2/CFLAGS")); err != nil {
		t.Fatal(err)
	}
	dir, err := os.OpenRoot(db)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if _, err := localSettings(dir, &portage.Config{}, vdb.Package{Category: "cat", Package: "new", Version: "2"}); err == nil {
		t.Fatal("followed symlink")
	}
}
