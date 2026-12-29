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
	packages <- &metadata.PackageMetadata{Category: "cat", Package: "demo", Version: "1", EAPI: "8", Repository: "gentoo", RepositoryPath: filepath.Join(prefix, "var/db/repos/gentoo"), SLOT: "0", KEYWORDS: "amd64"}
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
	// Inspect only supported preferences. Never interpret an approval as a default.
	write(system, "output.progress = plain\ninstall.smart-jobs = true\n")
	write(user, "install.show-estimates = yes\ndispatch-conf.editor = vim -n\ndispatch-conf.merge-tool = vimdiff -n\noutput.color = always\nrescue.effort = deep\napprove-plan-sha256 = forbidden\n")
	out = run(0, "--json", "config", "show")
	if err := json.Unmarshal([]byte(out), &doc); err != nil || len(doc.Results) != 15 || strings.Contains(out, "forbidden") {
		t.Fatalf("preference inventory: %v %s", err, out)
	}
	for _, r := range doc.Results {
		if r.Key == "output.progress" && (r.Source != "system" || r.Value != "plain" || r.Path != system || r.Line != 1) {
			t.Fatalf("progress source: %+v", r)
		}
	}
	run(2, "config", "show", "approve-plan-sha256")
	t.Run("cleanup preview and explicit removal", func(t *testing.T) {
		cache := t.TempDir()
		t.Setenv("XDG_CACHE_HOME", cache)
		t.Setenv("TMPDIR", t.TempDir())
		view := filepath.Join(cache, "arise", "badger-readonly", strings.Repeat("a", 24))
		write(filepath.Join(view, ".complete"), "")
		write(filepath.Join(view, "000001.vlog"), "cached data")
		for key, want := range map[string]string{"clean.keep": "1", "clean.older-than": "7d", "recovery.keep": "3"} {
			output := run(0, "--json", "config", "show", key)
			if err := json.Unmarshal([]byte(output), &doc); err != nil || len(doc.Results) != 1 || doc.Results[0].Value != want || doc.Results[0].Source != "builtin" {
				t.Fatalf("%s: %v %s", key, err, output)
			}
		}
		for _, args := range [][]string{{"clean", "cache", "--json", "--older-than=0h", "--keep=0"}, {"--json", "clean", "cache", "--apply", "--pretend", "--older-than=0h", "--keep=0"}} {
			out := run(0, args...)
			if !json.Valid([]byte(out)) || !strings.Contains(out, `"mode":"preview"`) || !strings.Contains(out, view) {
				t.Fatalf("preview %s", out)
			}
			if _, err := os.Stat(view); err != nil {
				t.Fatal(err)
			}
		}
		if out := run(0, "--json", "clean", "cache", "--apply", "--older-than=0h", "--keep=0"); !json.Valid([]byte(out)) || !strings.Contains(out, `"mode":"apply"`) {
			t.Fatalf("apply %s", out)
		}
		if _, err := os.Stat(view); !os.IsNotExist(err) {
			t.Fatal("view survived cleanup")
		}
	})
	log := filepath.Join(base, "emerge.log")
	write(log, "100:  >>> emerge (1 of 1) cat/demo-1 to /\n105:  ::: completed emerge (1 of 1) cat/demo-1 to /\n")
	t.Setenv("NO_COLOR", "")
	t.Setenv("NOCOLOR", "")
	if got := run(0, "history", "--log", log); !strings.Contains(got, "\x1b[") {
		t.Fatalf("color preference ignored: %q", got)
	}
	if got := run(0, "--color=n", "history", "--log", log); strings.Contains(got, "\x1b[") {
		t.Fatalf("color override ignored: %q", got)
	}
	write(user, "install.show-estimates = true\noutput.progress = off\n")
	plan := run(0, "--pretend", "--jobs-cpus=2", "--emerge-log", log, "install", "cat/demo")
	if strings.Contains(plan, "Loading resolver index") || !strings.Contains(plan, "estimate") {
		t.Fatalf("saved scheduling and display settings: %q", plan)
	}
	plan = run(0, "--pretend", "--emerge-log", log, "install", "--progress=plain", "--show-estimates=false", "--smart-jobs=false", "cat/demo")
	if !strings.Contains(plan, "Loading resolver index") || strings.Contains(plan, "estimate") {
		t.Fatalf("explicit display settings: %q", plan)
	}
	write(user, "output.color = wrong\noutput.progress = wrong\n")
	if got := run(0, "history", "--json", "--log", log); !json.Valid([]byte(got)) {
		t.Fatalf("broken color setting affected JSON: %q", got)
	}
	if got := run(0, "history", "--format", "<seconds>", "--log", log); got != "5\n" {
		t.Fatalf("explicit plain layout used a broken color preference: %q", got)
	}
	if got := run(0, "search", "--count-only", "demo"); got != "1\n" {
		t.Fatalf("count-only used a broken color preference: %q", got)
	}
	if got := run(2, "config", "show", "output.progress"); !strings.Contains(got, user+":2") {
		t.Fatalf("expected scoped validation: %q", got)
	}
	for _, key := range []string{"install.show-estimates", "install.smart-jobs", "rescue.effort", "output.color", "output.progress", "dispatch-conf.editor", "dispatch-conf.merge-tool"} {
		write(user, key+" = 'unfinished\n")
		if got := run(2, "--json", "config", "show", key); !strings.Contains(got, user+":1") || !strings.Contains(got, key) {
			t.Fatalf("missing source: %s", got)
		}
	}
	testDispatchPreferences(t, binary, base, user, write)
}

func testDispatchPreferences(t *testing.T, binary, base, user string, write func(string, string)) {
	t.Helper()
	root := filepath.Join(base, "review")
	t.Setenv("ROOT", root)
	t.Setenv("EROOT", root)
	t.Setenv("EPREFIX", "")
	t.Setenv("PORTAGE_CONFIGROOT", root)
	t.Setenv("CONFIG_PROTECT", "/etc")
	t.Setenv("CONFIG_PROTECT_MASK", "")
	write(filepath.Join(root, "etc/portage/make.conf"), "CONFIG_PROTECT=/etc\n")
	write(filepath.Join(root, "etc/dispatch-conf.conf"), "archive-dir=/archive\ndiff=diff -u %s %s\nreplace-cvs=no\nreplace-wscomments=no\n")
	live := filepath.Join(root, "etc/value")
	write(live, "custom=yes\n")
	write(filepath.Join(root, "etc/._cfg0000_value"), "custom=no\n")
	editor := filepath.Join(base, "fake editor")
	write(editor, `#!/bin/sh
printf '%s %s\n' "$1" "$#" >> "$CALLS" || exit 1
`)
	if err := os.Chmod(editor, 0700); err != nil {
		t.Fatal(err)
	}
	calls := filepath.Join(base, "calls")
	t.Setenv("CALLS", calls)
	cmd := "'" + editor + "' "
	t.Setenv("EDITOR", cmd+"legacy")
	t.Setenv("ARISE_MERGE_EDITOR", cmd+"legacy-visual")
	review := func(want string, args ...string) {
		t.Helper()
		write(calls, "")
		proc := exec.Command(binary, append([]string{"dispatch-conf"}, args...)...)
		proc.Stdin = strings.NewReader("evq")
		out, err := proc.CombinedOutput()
		if err != nil {
			t.Fatalf("review: %v %s", err, out)
		}
		if got, err := os.ReadFile(calls); err != nil || string(got) != want {
			t.Fatalf("editor calls %q %v, want %q, output %s", got, err, want, out)
		}
		if data, err := os.ReadFile(live); err != nil || string(data) != "custom=yes\n" {
			t.Fatalf("unexpected change: %q %v", data, err)
		}
	}
	write(user, "dispatch-conf.editor = "+cmd+"'personal editor'\ndispatch-conf.merge-tool = "+cmd+"visual\n")
	review("", "--pretend")
	review("personal editor 2\nvisual 3\n")
	review("override 2\nvisual 3\n", "--editor", cmd+"override")
	write(user, "dispatch-conf.editor = 'bad\ndispatch-conf.merge-tool = 'bad\n")
	review("legacy 2\nlegacy-visual 3\n", "--editor=default", "--merge-tool=default")
	review("direct 2\nother 3\n", "--editor", cmd+"direct", "--merge-tool", cmd+"other")
}
