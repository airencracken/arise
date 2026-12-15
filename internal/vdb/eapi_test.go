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

func TestPMSInventoryEAPI(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "app-misc/probe-1")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{"CONTENTS": "", "SLOT": "0", "repository": "test", "RDEPEND": "app-misc/poison"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "EAPI")
	for _, raw := range []string{"7", "8\n", "9\n", "09\n", "9 \n", " 8", "7\n\n", "future", "", "9\r\n"} {
		if err := os.WriteFile(path, []byte(raw), 0644); err != nil {
			t.Fatal(err)
		}
		valid := raw == "7" || raw == "8\n" || raw == "9\n"
		listed, err := InstalledIdentities(t.Context(), root)
		if err != nil || (len(listed) == 1) != valid {
			t.Errorf("EAPI %q listed %d: %v", raw, len(listed), err)
		}
		if raw != "" {
			if packages, err := Scan(root); (err == nil) != valid || (len(packages) == 1) != valid {
				t.Errorf("EAPI %q full scan records %d: %v", raw, len(packages), err)
			}
		}
		state, err := ScanResolverState(root)
		if (err == nil) != valid || (len(state) == 1) != valid {
			t.Errorf("EAPI %q resolver records %d: %v", raw, len(state), err)
		}
		records, issues, err := ScanWithIssues(t.Context(), root, true)
		if err != nil || (len(records) == 1) != valid || (len(issues) == 0) != valid || (!valid && (len(issues) != 1 || issues[0].Path != path)) {
			t.Errorf("EAPI %q diagnostic records %d issues %v: %v", raw, len(records), issues, err)
		}
	}
}
