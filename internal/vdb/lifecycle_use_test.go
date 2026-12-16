package vdb

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestLifecycleUse(t *testing.T) {
	dir := t.TempDir()
	write := func(name, value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if use, err := ReadLifecycleUse(dir, nil); err != nil || use != "" {
		t.Fatal("legacy record", use, err)
	}
	write("IUSE", "+ssl x")
	write("REQUIRED_USE", "!ssl !implicit")
	if _, err := ReadLifecycleUse(dir, []string{"implicit"}); err == nil {
		t.Fatal("missing USE treated as explicit disable")
	}
	write("USE", "\n")
	if use, err := ReadLifecycleUse(dir, []string{"implicit"}); err != nil || use != "" {
		t.Fatal("explicitly empty USE", use, err)
	}
	if _, err := ReadLifecycleUse(dir, nil); err == nil {
		t.Fatal("unknown implicit flag accepted")
	}
	write("USE", "ssl\n")
	if _, err := ReadLifecycleUse(dir, []string{"implicit"}); err == nil {
		t.Fatal("unsatisfied record accepted")
	}
	write("USE", "x\n")
	if use, err := ReadLifecycleUse(dir, []string{"implicit"}); err != nil || use != "x" {
		t.Fatal(use, err)
	}
}

func TestLifecycleUseSpecialFiles(t *testing.T) {
	for _, name := range []string{"IUSE", "IUSE_EFFECTIVE", "USE", "REQUIRED_USE"} {
		for _, kind := range []string{"link", "fifo", "directory"} {
			t.Run(name+"/"+kind, func(t *testing.T) {
				dir := t.TempDir()
				for key, value := range map[string]string{"IUSE": "ssl", "IUSE_EFFECTIVE": "ssl", "USE": "ssl", "REQUIRED_USE": "ssl", "other": "ssl"} {
					if key != name {
						if err := os.WriteFile(filepath.Join(dir, key), []byte(value), 0644); err != nil {
							t.Fatal(err)
						}
					}
				}
				path := filepath.Join(dir, name)
				var err error
				switch kind {
				case "link":
					err = os.Symlink("other", path)
				case "fifo":
					err = syscall.Mkfifo(path, 0600)
				case "directory":
					err = os.Mkdir(path, 0700)
				}
				if err != nil {
					t.Fatal(err)
				}
				if name == "IUSE_EFFECTIVE" {
					_, err = ReadEffectiveIUSE(dir)
				} else {
					_, err = ReadLifecycleUse(dir, nil)
				}
				if err == nil {
					t.Fatal("special file accepted")
				}
			})
		}
	}
}
