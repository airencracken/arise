package dispatchconf

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewAddsOnlyNewSettings(t *testing.T) {
	const local = "# tuned\nport = 9000\n# disabled=yes\n[web]\nsize=42\n[db]\nsize=6\n"
	const incoming = "port = 80\ndisabled=yes\nworkers=2\n[web]\nsize=8\ncache=yes\n[db]\nsize=9\ncache=no\n"
	for _, test := range []struct{ input, want string }{
		{"au", "# tuned\nport = 9000\n# disabled=yes\nworkers=2\n[web]\nsize=42\ncache=yes\n[db]\nsize=6\ncache=no\n"},
		{"pny nu", "# tuned\nport = 9000\n# disabled=yes\n[web]\nsize=42\ncache=yes\n[db]\nsize=6\n"},
		{"aq", local},
	} {
		t.Run(test.input, func(t *testing.T) {
			root, opts := fixtureOptions(t)
			current, pending := filepath.Join(root, "etc/sample"), filepath.Join(root, "etc/._cfg0000_sample")
			writeFixture(t, current, local, 0600)
			writeFixture(t, pending, incoming, 0644)
			opts.Input = strings.NewReader(test.input)
			result, err := Run(t.Context(), opts)
			if err != nil {
				t.Fatal(err)
			}
			assertFileContent(t, current, test.want)
			if result.Quit {
				assertFileContent(t, pending, incoming)
			} else {
				assertFileContent(t, filepath.Join(opts.ArchiveDir, "etc/sample.dist"), incoming)
				assertFileContent(t, filepath.Join(opts.ArchiveDir, "etc/sample"), local)
				if fi, err := os.Stat(current); err != nil || fi.Mode().Perm() != 0600 {
					t.Fatal("lost private mode")
				}
			}
			if !strings.Contains(opts.Output.(*bytes.Buffer).String(), "staged") {
				t.Fatal(opts.Output)
			}
		})
	}
}

func TestAddHonorsArchivedDeletionsAndSections(t *testing.T) {
	local := "port=77\r\n[web]\r\n; cache=yes\r\n"
	incoming := "port=88\nold=restore\n[web]\ncache=yes\nold=restore\nsize=10\n[other]\nsize=3\n"
	previous := "port=80\nold=value\n[web]\nold=value\n"
	s, items, err := newOptions(local, incoming, previous)
	if err != nil || len(items) != 2 {
		t.Fatalf("options %+v: %v", items, err)
	}
	if got := s.add(items); got != local+"size=10\r\n[other]\r\nsize=3\r\n" {
		t.Fatalf("merged %q", got)
	}
	_, extra, err := newOptions(s.add(items), incoming, previous)
	if err != nil || len(extra) != 0 {
		t.Fatalf("non-idempotent %v %v", extra, err)
	}
}

func TestAddNeverAcceptsIncomingOnFailure(t *testing.T) {
	for _, invalid := range []string{"dup=1\nDUP=2", "[web]\na=1\n[web]\nb=1", "path=$(hostname)", "a=1\\\nb=2", "value=\x00", "exec something", "old=1"} {
		root, opts := fixtureOptions(t)
		current, pending := filepath.Join(root, "etc/value"), filepath.Join(root, "etc/._cfg0000_value")
		writeFixture(t, current, "old=keep", 0600)
		writeFixture(t, pending, invalid, 0644)
		opts.Input = strings.NewReader("auq")
		result, err := Run(t.Context(), opts)
		if err != nil || !result.Quit || result.Updated != 0 {
			t.Fatalf("%q: %+v %v", invalid, result, err)
		}
		assertFileContent(t, current, "old=keep")
		assertFileContent(t, pending, invalid)
	}
}

func TestDraftRejectsConcurrentEdit(t *testing.T) {
	for _, file := range []string{"value", "._cfg0000_value"} {
		root, opts := fixtureOptions(t)
		current, pending := filepath.Join(root, "etc/value"), filepath.Join(root, "etc/._cfg0000_value")
		writeFixture(t, current, "port=9\n", 0600)
		writeFixture(t, pending, "port=1\nx=2\n", 0600)
		writeFixture(t, filepath.Join(opts.HookDir, "change"), "#!/bin/sh\nif [ \"$1\" = pre-update ]; then printf 'changed=1' > \""+filepath.Join(root, "etc", file)+"\"; fi\n", 0755)
		opts.Input = strings.NewReader("au")
		if _, err := Run(t.Context(), opts); err == nil || !strings.Contains(err.Error(), "changed during review") {
			t.Fatalf("concurrent edit: %v", err)
		}
		assertFileContent(t, filepath.Join(root, "etc", file), "changed=1")
		if _, err := os.Stat(pending); err != nil {
			t.Fatal(err)
		}
		if drafts, _ := filepath.Glob(filepath.Join(root, "etc/.arise-review-*")); len(drafts) != 0 {
			t.Fatalf("left drafts %v", drafts)
		}
	}
}

func TestMergeEditorUsesPrivateCopies(t *testing.T) {
	for _, mode := range []string{"commit", "cancel", "quit", "link"} {
		t.Run(mode, func(t *testing.T) {
			root, opts := fixtureOptions(t)
			current, pending := filepath.Join(root, "etc/value"), filepath.Join(root, "etc/._cfg0000_value")
			writeFixture(t, current, "custom=1\n", 0600)
			writeFixture(t, pending, "custom=2\nx=3\n", 0644)
			script := filepath.Join(root, "editor")
			writeFixture(t, script, `#!/bin/sh
[ "$2" != "`+current+`" ] && [ "$3" != "`+pending+`" ] || exit 3
[ "$(cat "$2")" = custom=1 ] || exit 4
printf 'x=3\n' >> "$2" || exit 5
chmod u+w "$3" && printf 'wrong' > "$3" || exit 6
case "$1" in
 cancel) exit 1 ;;
 link) ln -sf "$3" "$2" || exit 7 ;;
esac
`, 0700)
			opts.MergeEditor = script + " " + mode
			opts.Input = strings.NewReader("vuq")
			if mode == "quit" {
				opts.Input = strings.NewReader("vq")
			}
			result, err := Run(t.Context(), opts)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "commit" {
				if result.Updated != 1 {
					t.Fatalf("update failed: %+v %s", result, opts.Output)
				}
				assertFileContent(t, current, "custom=1\nx=3\n")
				assertFileContent(t, filepath.Join(opts.ArchiveDir, "etc/value.dist"), "custom=2\nx=3\n")
			} else {
				assertFileContent(t, current, "custom=1\n")
				assertFileContent(t, pending, "custom=2\nx=3\n")
			}
		})
	}
}

func TestVimdiffEditsLeftCopy(t *testing.T) {
	vim, err := exec.LookPath("vimdiff")
	if err != nil {
		t.Skip("vimdiff unavailable")
	}
	_, opts := fixtureOptions(t)
	opts.MergeEditor = vim + ` -n -i NONE -u NONE -es -c 'call append(1, "cache=on")' -c write -c 'qa!'`
	value, err := visualMerge(t.Context(), opts, "local=yes\n", "local=no\ncache=on\n")
	if err != nil || value != "local=yes\ncache=on\n" {
		t.Fatalf("vimdiff: %q %v %s", value, err, opts.Error)
	}
}

func TestDiffPathsAreLiteralArguments(t *testing.T) {
	a, b := "/etc/a %s' folder", "/etc/a \"name\""
	parts, err := commandParts("diff -u '%s' %s", a, b)
	if err != nil || len(parts) != 4 || parts[2] != a || parts[3] != b {
		t.Fatalf("command: %q %v", parts, err)
	}
}
