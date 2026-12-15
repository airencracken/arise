package vdb

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestReadEAPIPreservesIdentifier(t *testing.T) {
	dir := t.TempDir()
	if got, err := ReadEAPI(dir); err != nil || got != "0" {
		t.Fatalf("legacy entry: %q %v", got, err)
	}
	for raw, want := range map[string]string{"": "", "9\n": "9", "8": "8", "09\n": "09", "9 \n": "9 ", "7\n8\n": "7\n8", "future\n": "future"} {
		if err := os.WriteFile(filepath.Join(dir, "EAPI"), []byte(raw), 0644); err != nil {
			t.Fatal(err)
		}
		if got, err := ReadEAPI(dir); err != nil || got != want {
			t.Errorf("read %q: %q %v", raw, got, err)
		}
	}
}

func TestReadEAPIRejectsSpecialFiles(t *testing.T) {
	for _, kind := range []string{"link", "fifo", "directory"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "EAPI")
			var err error
			switch kind {
			case "link":
				err = os.Symlink("missing", file)
			case "fifo":
				err = syscall.Mkfifo(file, 0600)
			case "directory":
				err = os.Mkdir(file, 0700)
			}
			if err != nil {
				t.Fatal(err)
			}
			if level, err := ReadEAPI(dir); err == nil {
				t.Fatalf("treated %s as EAPI %q", kind, level)
			}
		})
	}
}
