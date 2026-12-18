package support

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/nameindex"
)

func TestReleasedCLIPreferences(t *testing.T) {
	base := t.TempDir()
	binary := filepath.Join(base, "arise")
	if out, err := exec.Command("go", "build", "-buildvcs=false", "-o", binary, "../cmd/arise").CombinedOutput(); err != nil {
		t.Fatalf("build: %v, %s", err, out)
	}
	user := filepath.Join(base, "xdg", "arise/arise.conf")
	prefix := filepath.Join(base, "prefix")
	system := filepath.Join(prefix, "etc/arise/arise.conf")
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(prefix, "var/db/repos/gentoo/cat/demo/demo-1.ebuild"), "EAPI=8\n")
	write(filepath.Join(prefix, "etc/portage/make.conf"), "ARCH=amd64\nACCEPT_KEYWORDS=amd64\n")
	write(system, "history.stats.format = <median>\nhistory.format = <bad>\n")
	write(user, "# local\nhistory.format = compact\nsearch.format = <category>/<name>\nprivate.key = must-not-leak\n")
	t.Setenv("EPREFIX", prefix)
	t.Setenv("ROOT", "/")
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(base, "xdg"))
	vdb := filepath.Join(base, "absent-vdb")
	db := filepath.Join(base, "db")
	run := func(status int, args ...string) string {
		t.Helper()
		command := exec.Command(binary, append([]string{"--db", db, "--vdb-dir", vdb}, args...)...)
		var stderr bytes.Buffer
		command.Stderr = &stderr
		out, err := command.Output()
		if command.ProcessState == nil || command.ProcessState.ExitCode() != status || status == 0 && stderr.Len() > 0 || status != 0 && len(out) > 0 {
			t.Fatalf("%v: %v, out %q, stderr %q", args, err, out, &stderr)
		}
		if status != 0 {
			return stderr.String()
		}
		return string(out)
	}
	show := run(0, "config", "show")
	for _, want := range []string{"history.format", "compact", user + ":2", system + ":1", "history.incomplete.format", "builtin", "search.format"} {
		if !strings.Contains(show, want) {
			t.Errorf("missing %q in %s", want, show)
		}
	}
	if strings.Contains(show, "must-not-leak") {
		t.Error("unregistered setting leaked")
	}
	var doc struct {
		Schema        int
		Command, Mode string
		Results       []struct {
			Key, Value, Source, Path string
			Line                     int
		}
	}
	out := run(0, "--json", "config", "show", "history.format")
	if err := json.Unmarshal([]byte(out), &doc); err != nil || doc.Schema != 1 || doc.Command != "config" || doc.Mode != "show" || len(doc.Results) != 1 {
		t.Fatalf("bad JSON: %v %s", err, out)
	}
	if r := doc.Results[0]; r.Key != "history.format" || r.Value != "compact" || r.Source != "user" || r.Path != user || r.Line != 2 {
		t.Fatalf("wrong source: %+v", r)
	}
	if run(0, "config", "show", "--json", "history.format") != out {
		t.Fatal("JSON flags disagree")
	}
	run(2, "config", "show", "private.key")
	run(2, "config", "show", "--bad")
	run(2, "config", "show", "search.format", "history.format")
	t.Setenv("EPREFIX", "")
	if got := run(2, "--json", "config", "cat/show"); !strings.Contains(got, "--json requires --pretend") {
		t.Fatalf("package hook lost its guard: %s", got)
	}
	t.Setenv("EPREFIX", prefix)
	for _, path := range []string{vdb, db} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("created %s", path)
		}
	}
	if err := os.MkdirAll(vdb, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(db, 0700); err != nil {
		t.Fatal(err)
	}
	if err := nameindex.Write(nameindex.Path(db), []string{"cat/demo"}); err != nil {
		t.Fatal(err)
	}
	if got := run(0, "search", "demo"); got != "cat/demo\n" {
		t.Fatalf("saved search: %q", got)
	}
	write(user, "history.format = <bad>\nsearch.format = broken\n")
	if err := run(2, "config", "show"); !strings.Contains(err, user+":1") {
		t.Fatalf("bad source: %s", err)
	}
	if got := run(0, "search", "--format", "<category>/<name>", "demo"); got != "cat/demo\n" {
		t.Fatalf("explicit search: %q", got)
	}
	if got := run(0, "search", "--count-only", "demo"); got != "1\n" {
		t.Fatalf("count: %q", got)
	}

	// Exercise the metadata path as well as the fast name index.
	handle, err := ingest.OpenDB(db)
	if err != nil {
		t.Fatal(err)
	}
	packages := make(chan *metadata.PackageMetadata, 1)
	packages <- &metadata.PackageMetadata{Category: "cat", Package: "demo", Version: "1", Repository: "gentoo", SLOT: "0", KEYWORDS: "amd64"}
	close(packages)
	_, err = ingest.Ingest(handle, packages)
	if closeErr := handle.Close(); err != nil || closeErr != nil {
		t.Fatalf("index: %v, close: %v", err, closeErr)
	}
	write(user, "search.format = <name> from <category>\n")
	if got := run(0, "search", "demo"); got != "demo from cat\n" {
		t.Fatalf("saved metadata format: %q", got)
	}
	write(user, "search.format =\n")
	if got := run(2, "search", "demo"); !strings.Contains(got, user+":1") {
		t.Fatalf("missing search diagnostic: %q", got)
	}
	if got := run(0, "search", "--format=", "demo"); !strings.Contains(got, "cat/demo") {
		t.Fatalf("built-in format: %q", got)
	}
	if got := run(0, "--json", "search", "demo"); !json.Valid([]byte(got)) || !strings.Contains(got, "demo") {
		t.Fatalf("search JSON: %q", got)
	}
}
