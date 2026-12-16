package vdb

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPMSRemovalMetadata(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "cat", "pkg-1")
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			for key, value := range map[string]string{"SLOT": "0", "EAPI": api, "RDEPEND": "cat/lib", "CONTENTS": "dir /usr", "COUNTER": "1", "repository": "test", "USE": "", "IUSE": ""} {
				if err := os.WriteFile(filepath.Join(dir, key), []byte(value+"\n"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			check := func(raw string, absent bool) {
				t.Helper()
				list, err := ScanResolverState(root)
				if err != nil || len(list) != 1 || list[0].NoRemovalHooks != absent {
					t.Fatalf("%q: want absent %t, got %+v %v", raw, absent, list, err)
				}
			}
			check("missing", false)
			path := filepath.Join(dir, "DEFINED_PHASES")
			if err := os.WriteFile(filepath.Join(dir, "safe"), []byte("-\n"), 0644); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("safe", path); err != nil {
				t.Fatal(err)
			}
			check("symlink", false)
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			for raw, absent := range map[string]bool{"": false, "-": true, "prepare install postinst": true, "pkg_setup src_install": true, "prerm": false, "postrm": false, "prepare pkg_postrm": false, "unknown": false, "- prerm": false} {
				if err := os.WriteFile(path, []byte(raw+"\n"), 0644); err != nil {
					t.Fatal(err)
				}
				check(raw, absent)
			}
		})
	}
}
