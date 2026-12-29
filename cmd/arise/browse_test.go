package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func browseFixture(t *testing.T) {
	t.Helper()
	f := gitTestFixture(t)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	for path, data := range map[string]string{
		"cat/tool-1/IUSE": "codec", "cat/tool-1/USE": "codec",
		"cat/tool-1/CONTENTS":     "obj /usr/bin/my command abc 1\nsym /bin/alias -> ../usr/bin/my command 1\nobj /etc/bin/fake abc 2",
		"cat/tool-1/NEEDED.ELF.2": "X86_64;/usr/bin/my command;;;libtest.so,libtest.so.2;x86_64\nX86_64;/usr/bin/a;;;libtest.so;x86_64",
		"cat/tool-extra-2/EAPI":   "8", "cat/tool-extra-2/SLOT": "0", "cat/tool-extra-2/repository": "gentoo", "cat/tool-extra-2/CONTENTS": "obj /bin/other abc 2",
		"cat/tool-extra-2/NEEDED.ELF.2": "X86_64;/usr/lib64/libtest.so;libtest.so;;;x86_64\nX86;/usr/lib32/libtest.so;libtest.so;;;x86",
	} {
		healthWrite(t, filepath.Join(*vdbDir, path), data+"\n")
	}
	healthWrite(t, filepath.Join(f.repo, "profiles/use.local.desc"), "cat/tool:codec - Enable codec\n")
	healthWrite(t, filepath.Join(*portageConfigRoot, "package.use"), "cat/tool -codec\n")
}

func TestBrowseReporting(t *testing.T) {
	browseFixture(t)
	for _, tt := range []struct {
		cmd   string
		args  []string
		count int
		want  string
	}{
		{"commands", []string{"--package", "cat/tool"}, 2, "my command"},
		{"commands", []string{"alias"}, 1, "../usr/bin/my command"},
		{"libraries", []string{"libtest.so"}, 2, "libtest.so"},
		{"libraries", []string{"--package", "cat/tool", "libtest.so"}, 1, "cat/tool-extra-2"},
		{"use", []string{"--flag", "codec"}, 1, "-codec"},
		{"use", []string{"codec"}, 1, "Enable codec"},
		{"overlays", []string{"gentoo"}, 1, "gentoo"},
		{"alternatives", []string{"editor"}, 1, "99editor"},
	} {
		t.Run(tt.cmd, func(t *testing.T) {
			var b bytes.Buffer
			if err := runBrowse(t.Context(), &b, tt.cmd, append(tt.args, "--json")); err != nil {
				t.Fatal(err)
			}
			var doc struct {
				Schema     string
				Items      []browseRow
				Incomplete bool
			}
			if err := json.Unmarshal(b.Bytes(), &doc); err != nil || doc.Incomplete || len(doc.Items) != tt.count || doc.Schema != "arise."+tt.cmd+".v1" || !strings.Contains(b.String(), tt.want) {
				t.Fatal(err, b.String())
			}
			b.Reset()
			if err := runBrowse(t.Context(), &b, tt.cmd, append(tt.args, "--verbose")); err != nil || !strings.Contains(b.String(), tt.want) {
				t.Fatal(err, b.String())
			}
		})
	}
	for _, args := range [][]string{{"--apply"}, {"--fetch"}, {"--package", "tool"}, {"--package", "=cat/tool-1"}} {
		if err := runBrowse(t.Context(), &bytes.Buffer{}, "commands", args); err == nil {
			t.Fatal(args)
		}
	}
}

func TestBrowseFilesPartialEvidence(t *testing.T) {
	browseFixture(t)
	p, err := browseFiles(t.Context(), "libraries", "cat/tool")
	if err != nil || len(p.rows) != 2 || p.rows[0].Data["consumer_packages"] != 1 || p.rows[0].owner != "cat/tool-extra-2" {
		t.Fatal(err, p)
	}
	path := filepath.Join(*vdbDir, "cat/tool-1/NEEDED.ELF.2")
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".old", path); err != nil {
		t.Fatal(err)
	}
	p, err = browseFiles(t.Context(), "libraries", "")
	if err != nil || !p.incomplete || len(p.rows) != 2 || p.rows[0].Data["consumer_packages"] != 0 {
		t.Fatal(err, p)
	}
	healthWrite(t, filepath.Join(*vdbDir, "cat/tool-1/CONTENTS"), "obj /usr/bin/test\x1b[2J abc 1\nsym bad\n")
	var b bytes.Buffer
	if err := runBrowse(t.Context(), &b, "commands", nil); err != nil || strings.Contains(b.String(), "\x1b") || !strings.Contains(b.String(), "Partial") {
		t.Fatal(err, b.String())
	}
}
