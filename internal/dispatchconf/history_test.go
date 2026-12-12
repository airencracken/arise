package dispatchconf

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHistoryAndRestoreRoundTrip(t *testing.T) {
	root, opts := fixtureOptions(t)
	out := opts.Output.(*bytes.Buffer)
	current, base := filepath.Join(root, "etc/example"), filepath.Join(opts.ArchiveDir, "etc/example")
	pending := filepath.Join(root, "etc/._cfg0000_example")
	writeFixture(t, current, "before\n", 0600)
	writeFixture(t, pending, "after\n", 0640)
	opts.Input = strings.NewReader("u")
	if _, err := Run(t.Context(), opts); err != nil || !strings.Contains(out.String(), base) {
		t.Fatalf("archive: %v %q", err, out)
	}
	out.Reset()
	if err := History(opts, "/etc/example"); err != nil || !strings.Contains(out.String(), base) || strings.Contains(out.String(), "before") {
		t.Fatalf("history: %v %q", err, out)
	}
	writeFixture(t, pending, "next", 0600)
	hook := filepath.Join(root, "hook.log")
	writeFixture(t, filepath.Join(opts.HookDir, "record"), "#!/bin/sh\necho \"$1\" >> \""+hook+"\"\n", 0700)
	for _, answer := range []string{"pretend", "no\n", "restore", "\n"} {
		opts.Input = strings.NewReader(answer)
		if err := Restore(t.Context(), opts, "/etc/example", 0, answer == "pretend"); err != nil {
			t.Fatal(err)
		}
		assertFileContent(t, current, "after\n")
		assertFileContent(t, base, "before\n")
		if _, err := os.Stat(hook); !os.IsNotExist(err) {
			t.Fatal("ran a hook before confirmation")
		}
	}
	for i, want := range []string{"before\n", "after\n", "before\n"} {
		opts.Input = strings.NewReader("restore\n")
		if err := Restore(t.Context(), opts, "/etc/example", 0, false); err != nil {
			t.Fatal(err)
		}
		assertFileContent(t, current, want)
		assertFileContent(t, base+".dist", "after\n")
		assertFileContent(t, pending, "next")
		if info, err := os.Stat(current); err != nil || info.Mode().Perm() != 0640 {
			t.Fatalf("mode changed: %v %v", info, err)
		}
		if i == 0 {
			assertFileContent(t, hook, "pre-session\npre-update\npost-update\npost-session\n")
		}
	}
	opts.Input = strings.NewReader("restore\n")
	if err := Restore(t.Context(), opts, "/etc/example", 2, false); err != nil {
		t.Fatal(err)
	}
	assertFileContent(t, current, "after\n")
	assertFileContent(t, base, "before\n")
}

func TestRestoreRefusesStaleOrRedirectedInputs(t *testing.T) {
	for _, scenario := range []string{"mask", "traversal", "archive link", "live link", "parent link", "changed live", "changed archive", "unprotected", "slot"} {
		t.Run(scenario, func(t *testing.T) {
			root, opts := fixtureOptions(t)
			target, backup := filepath.Join(root, "etc/item"), filepath.Join(opts.ArchiveDir, "etc/item")
			external := filepath.Join(t.TempDir(), "unrelated")
			writeFixture(t, external, "private", 0600)
			writeFixture(t, target, "current", 0600)
			writeFixture(t, backup, "saved", 0600)
			name, slot := "/etc/item", 0
			switch scenario {
			case "mask":
				opts.Mask = []string{"/etc/item"}
			case "traversal":
				name = "/etc/../etc/item"
			case "unprotected":
				opts.Protect = []string{"/etc/other"}
			case "slot":
				slot = 10
			case "archive link", "live link", "parent link":
				path, dest := target, external
				if scenario == "archive link" {
					path = backup
				}
				if scenario == "parent link" {
					path = filepath.Dir(backup)
					dest = path + ".real"
				}
				if err := os.Rename(path, path+".real"); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(dest, path); err != nil {
					t.Fatal(err)
				}
			case "changed live", "changed archive":
				path := target
				if scenario == "changed archive" {
					path = backup
				}
				writeFixture(t, filepath.Join(opts.HookDir, "change"), "#!/bin/sh\nif [ \"$1\" = pre-update ]; then echo changed > \""+path+"\"; fi\n", 0700)
			}
			opts.Input = strings.NewReader("restore\n")
			if err := Restore(t.Context(), opts, name, slot, false); err == nil {
				t.Fatal("accepted invalid restore")
			}
			assertFileContent(t, external, "private")
			if scenario != "live link" && scenario != "changed live" {
				assertFileContent(t, target, "current")
			}
		})
	}
}
