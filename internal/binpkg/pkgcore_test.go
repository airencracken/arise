package binpkg

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPkgcoreCapture(t *testing.T) {
	for _, mode := range []string{"recovery", "gpkg", "unmarked", "wrong-record", "empty", "partial"} {
		t.Run(mode, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "var/db/pkg/app-test/probe-1-r2")
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Fatal(err)
			}
			write := func(key, text string) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, key), []byte(text+"\n"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			for key, value := range map[string]string{"EAPI": "9", "SLOT": "0", "repository": "gentoo", "CONTENTS": "dir /var", "probe-1-r2.ebuild": "EAPI=9"} {
				write(key, value)
			}
			if mode != "unmarked" {
				write("PKGMANAGER", "pkgcore 0.12.51")
			}
			switch mode {
			case "wrong-record":
				write("CATEGORY", "app-test")
				write("PF", "other-1")
			case "empty":
				write("CATEGORY", "")
				write("PF", "")
			case "partial":
				write("CATEGORY", "app-test")
			}
			create := Create
			if mode == "gpkg" {
				create = CreateInstalledGPKG
			}
			path, err := create(t.Context(), dir, root, t.TempDir())
			if mode != "gpkg" && mode != "recovery" {
				if err == nil {
					t.Fatal("accepted invalid record")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			info, err := ReadInfo(path)
			if err != nil || info.CPV() != "app-test/probe-1-r2" {
				t.Fatalf("invalid backup: %v %v", info, err)
			}
			for _, key := range []string{"CATEGORY", "PF"} {
				if _, err := os.Lstat(filepath.Join(dir, key)); !os.IsNotExist(err) {
					t.Fatal("capture modified VDB")
				}
			}
		})
	}
}
