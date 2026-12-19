package support

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/journal"
)

func TestRescueRootCommands(t *testing.T) {
	root := t.TempDir()
	binary := filepath.Join(t.TempDir(), "arise")
	if out, err := exec.Command("go", "build", "-buildvcs=false", "-trimpath", "-o", binary, "../cmd/arise").CombinedOutput(); err != nil {
		t.Fatalf("build: %v: %s", err, out)
	}
	path := func(s string) string { return filepath.Join(root, s) }
	write := func(p, s string) {
		if err := os.MkdirAll(filepath.Dir(path(p)), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path(p), []byte(s), 0755); err != nil {
			t.Fatal(err)
		}
	}
	run := func(ok bool, want string, args ...string) {
		t.Helper()
		cmd := exec.Command(binary, append([]string{"--db", path("db"), "--journal-dir", path("journals")}, args...)...)
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "ROOT=" + root, "PORTAGE_CONFIGROOT=" + root, "PORTDIR=" + path("repo"), "PKGDIR=" + path("pkgs")}
		out, err := cmd.CombinedOutput()
		if (err == nil) != ok || !strings.Contains(string(out), want) {
			t.Errorf("%v: %v: %s, want %q", args, err, out, want)
		}
	}
	check := func(p, want string) {
		t.Helper()
		got, err := os.ReadFile(path(p))
		if err != nil || string(got) != want {
			t.Fatalf("%s=%q (%v), want %q", p, got, err, want)
		}
	}
	write("var/db/pkg/cat/thing-1/SLOT", "0")
	run(false, "incomplete installed record", "--pretend", "quickpkg", "cat/thing")
	write("var/db/pkg/cat/thing-1/CONTENTS", "dir /etc\n")
	write("var/db/pkg/cat/thing-1/EAPI", "8\n")
	write("var/db/pkg/cat/thing-1/repository", "test\n")
	run(true, "cat/thing-1::test", "state", "installed")
	run(true, "cat/thing-1", "state", "installed-cpv")
	run(false, "state: open db", "state", "available")
	run(false, "state: expected", "state", "bad-mode")
	run(true, "\"records_read\":1", "--json", "doctor", "vdb")
	run(true, "\"serial_floor_bytes\":1073741824", "--json", "doctor", "storage")
	run(false, "negative reserve", "--jobs-tmpdir-require-free-gb=-1", "doctor", "storage")
	run(true, "Would sync", "--repo-url", "https://example.invalid/gentoo", "sync", "--pretend")
	write("etc/test", "original")
	j, err := journal.Begin(path("journals"), root)
	if err != nil {
		t.Fatal(err)
	}
	if err := j.Capture(path("etc/test")); err != nil {
		t.Fatal(err)
	}
	id := filepath.Base(j.Dir())
	write("etc/test", "changed")
	run(true, "Would", "--pretend", "recover", "rollback", id)
	check("etc/test", "changed")
	run(true, id, "recover", "rollback", "--all-active", "-p")
	run(false, "recover:", "--pretend", "recover", "rollback", "missing")
	run(true, "active", "recover", "status")
	run(true, "1 recorded path", "recover", "status")
	run(true, "etc/test", "--verbose", "recover", "status")
	run(true, `"entries":1`, "--json", "recover", "status")
	check("etc/test", "changed")
	run(true, "Would", "recover", "prune-sets", "0", "--pretend")
	run(true, "thing-1", "--pretend", "quickpkg", "cat/thing")
	run(true, "thing-1", "config", "cat/thing", "--pretend")
	if _, err := os.Stat(path("pkgs")); !os.IsNotExist(err) {
		t.Fatalf("pretend created store: %v", err)
	}
	run(true, "Recovered", "recover", "rollback", id)
	run(true, "No active journals", "recover", "status")
	check("etc/test", "original")

	write("etc/env.d/10local", "TEST=one\n")
	write("etc/profile.env", "before")
	write("sbin/ldconfig", "#!/bin/sh\nprintf '%s' \"$*\" > \"$ROOT/linker-args\"\n")
	run(true, "Would", "env-update", "-p")
	run(true, "Would", "--pretend", "ldconfig")
	run(true, "Would", "index", "--pretend")
	run(false, "unexpected argument", "env-update", "--pretnd")
	check("etc/profile.env", "before")
	for _, name := range []string{"db", "linker-args", "etc/csh.env"} {
		if _, err := os.Stat(path(name)); !os.IsNotExist(err) {
			t.Errorf("unexpected %s: %v", name, err)
		}
	}
	run(true, root, "env-update")
	if data, err := os.ReadFile(path("etc/profile.env")); err != nil || !strings.Contains(string(data), "TEST=") {
		t.Errorf("root profile %q: %v", data, err)
	}
	run(true, "complete", "ldconfig")
	check("linker-args", "-X -r "+root)
	const name = "2026-01-01-test"
	write("repo/metadata/news/"+name+"/"+name+".en.txt", "Title: Root news\nNews-Item-Format: 2.0\n\nBody.\n")
	run(true, "Would mark 1", "news", "read", "all", "--pretend")
	if _, err := os.Stat(path("var/lib/gentoo/news")); !os.IsNotExist(err) {
		t.Errorf("created markers: %v", err)
	}
	run(true, "Marked 1", "news", "read", "all")
	if entries, err := os.ReadDir(path("var/lib/gentoo/news")); err != nil || len(entries) != 1 {
		t.Errorf("markers: %v: %v", entries, err)
	}
	run(false, "cannot be combined", "-p", "python-cleaner", "--fix")
}
