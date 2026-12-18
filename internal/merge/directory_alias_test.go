package merge

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func directoryAliasFixture(t *testing.T, api string) (string, MergeConfig) {
	t.Helper()
	root, image := t.TempDir(), t.TempDir()
	cfg := MergeConfig{RootDir: root, VdbDir: filepath.Join(root, "var/db/pkg"), Category: "cat", Package: "tool", Version: "1", JournalDir: t.TempDir(), VDBMetadata: map[string]string{"EAPI": api}}
	for _, dir := range []string{filepath.Join(root, "usr/lib"), filepath.Join(image, "lib"), filepath.Join(cfg.VdbDir, "sys/base-1")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(filepath.Join(image, "lib"), 0750|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("usr/lib", filepath.Join(root, "lib")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(image, "lib/tool"), []byte("tool"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.VdbDir, "sys/base-1/CONTENTS"), []byte("sym /lib -> usr/lib 1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	return image, cfg
}

func TestPMSDirectoryAlias(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			image, cfg := directoryAliasFixture(t, api)
			root := cfg.RootDir
			link, dir, file := filepath.Join(root, "lib"), filepath.Join(root, "usr/lib"), filepath.Join(root, "usr/lib/tool")
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			verifyLink := func() {
				t.Helper()
				if got, err := os.Readlink(link); err != nil || got != "usr/lib" {
					t.Fatalf("lost alias %q: %v", got, err)
				}
			}
			check(validateLiveNewInstallTargets(image, root, nil, nil, api))
			check(validateLiveReplacementTargets(image, root, filepath.Join(cfg.VdbDir, "sys/base-1")))
			stop := errors.New("injected failure")
			cfg.BeforeCommit = func() error { return stop }
			if err := Merge(t.Context(), image, cfg); !errors.Is(err, stop) {
				t.Fatalf("rollback: %v", err)
			}
			verifyLink()
			st, err := os.Stat(dir)
			check(err)
			if st.Mode()&^os.ModeType != 0755 {
				t.Fatalf("mode after rollback: %v", st.Mode())
			}
			if _, err := os.Lstat(file); !os.IsNotExist(err) {
				t.Fatalf("file after rollback: %v", err)
			}
			cfg.BeforeCommit = nil
			check(Merge(t.Context(), image, cfg))
			verifyLink()
			st, err = os.Stat(dir)
			check(err)
			if st.Mode()&^os.ModeType != 0750|os.ModeSetgid {
				t.Fatalf("mode after install: %v", st.Mode())
			}
			data, err := os.ReadFile(file)
			check(err)
			if string(data) != "tool" {
				t.Fatalf("payload %q", data)
			}
			check(UnmergeAt(t.Context(), root, cfg.VdbDir, cfg.vdbPath(), cfg.JournalDir))
			verifyLink()
			if _, err := os.Stat(dir); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(file); !os.IsNotExist(err) {
				t.Fatalf("file after unmerge: %v", err)
			}
		})
	}
}

func TestDirectoryAliasGuards(t *testing.T) {
	for _, name := range []string{"escape", "root", "owned", "reverse", "duplicate", "protected", "malformed", "ancestor"} {
		t.Run(name, func(t *testing.T) {
			image, cfg := directoryAliasFixture(t, "9")
			root := cfg.RootDir
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			outside := t.TempDir()
			owner := filepath.Join(cfg.VdbDir, "sys/base-1/CONTENTS")
			check(os.WriteFile(owner, nil, 0644))
			file := filepath.Join(root, "usr/lib/tool")
			switch name {
			case "escape", "root":
				check(os.Remove(filepath.Join(root, "lib")))
				target := "."
				if name == "escape" {
					target = outside
				}
				check(os.Symlink(target, filepath.Join(root, "lib")))
			case "owned":
				check(os.WriteFile(owner, []byte("obj /usr/lib/tool 0123456789abcdef0123456789abcdef 1\n"), 0644))
				check(os.WriteFile(file, []byte("local"), 0644))
			case "reverse":
				check(os.WriteFile(owner, []byte("obj /lib/tool 0123456789abcdef0123456789abcdef 1\n"), 0644))
				check(os.WriteFile(file, []byte("local"), 0644))
				check(os.Mkdir(filepath.Join(image, "usr"), 0755))
				check(os.Rename(filepath.Join(image, "lib"), filepath.Join(image, "usr/lib")))
			case "malformed":
				check(os.WriteFile(owner, []byte("obj /unrelated/other malformed\n"), 0644))
			case "ancestor":
				check(os.Symlink(outside, filepath.Join(image, "usr")))
			case "duplicate":
				check(os.MkdirAll(filepath.Join(image, "usr/lib"), 0755))
				check(os.WriteFile(filepath.Join(image, "usr/lib/tool"), []byte("other"), 0644))
			case "protected":
				cfg.ConfigProtect = []string{"/usr/lib"}
				check(os.WriteFile(file, []byte("local"), 0644))
			}
			if name == "protected" {
				check(validateLiveNewInstallTargets(image, root, cfg.ConfigProtect, nil, "9"))
			}
			err := Merge(t.Context(), image, cfg)
			if name == "protected" {
				check(err)
				data, err := os.ReadFile(filepath.Join(root, "usr/lib/._cfg0000_tool"))
				check(err)
				if string(data) != "tool" {
					t.Fatal("lost incoming config")
				}
			} else if err == nil {
				t.Fatal("accepted unsafe directory alias")
			} else if name == "malformed" && !strings.Contains(err.Error(), "parse ownership") {
				t.Fatal(err)
			} else if name == "ancestor" && !strings.Contains(err.Error(), "conflicts with directory alias") {
				t.Fatal(err)
			} else if (name == "owned" || name == "reverse") && !strings.Contains(err.Error(), "ownership") {
				t.Fatal(err)
			}
			if name == "protected" || name == "owned" || name == "reverse" {
				data, err := os.ReadFile(file)
				check(err)
				if string(data) != "local" {
					t.Fatal("overwrote local file")
				}
			}
			if _, err := os.Readlink(filepath.Join(root, "lib")); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(filepath.Join(outside, "tool")); !os.IsNotExist(err) {
				t.Fatalf("outside file: %v", err)
			}
		})
	}
}

func TestDirectoryAliasSharedDestination(t *testing.T) {
	image, cfg := directoryAliasFixture(t, "9")
	direct := filepath.Join(image, "usr/lib")
	if err := os.MkdirAll(direct, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(direct, 0750|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(direct, "other"), []byte("other"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := Merge(t.Context(), image, cfg); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"tool", "other"} {
		if got, err := os.ReadFile(filepath.Join(cfg.RootDir, "usr/lib", name)); err != nil || string(got) != name {
			t.Fatalf("payload %s = %q, %v", name, got, err)
		}
	}
	if link, err := os.Readlink(filepath.Join(cfg.RootDir, "lib")); err != nil || link != "usr/lib" {
		t.Fatalf("alias %q, %v", link, err)
	}
	if err := UnmergeAt(t.Context(), cfg.RootDir, cfg.VdbDir, cfg.vdbPath(), cfg.JournalDir); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(filepath.Join(cfg.RootDir, "lib")); err != nil || !st.IsDir() {
		t.Fatalf("dangling directory link after unmerge: %v", err)
	}
}

func TestMergeDoesNotClaimExistingDirectoryLink(t *testing.T) {
	image, cfg := directoryAliasFixture(t, "8")
	for _, rel := range []string{"usr/bin", "usr/sbin", "lib/plugins", "usr/lib/plugins"} {
		if err := os.MkdirAll(filepath.Join(image, rel), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(cfg.RootDir, "usr/bin"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("bin", filepath.Join(cfg.RootDir, "usr/sbin")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(image, "usr/sbin/demo"), []byte("tool"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := Merge(t.Context(), image, cfg); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(cfg.vdbPath(), "CONTENTS"))
	if err != nil {
		t.Fatal(err)
	}
	record := string(data)
	if strings.Contains(record, "dir /usr/sbin") || strings.Contains(record, "dir /lib") || !strings.Contains(record, "obj /usr/bin/demo ") || strings.Count(record, "dir /usr/lib/plugins\n") != 1 {
		t.Fatalf("incorrect merged directory ownership: %s", record)
	}
	if err := UnmergeAt(t.Context(), cfg.RootDir, cfg.VdbDir, cfg.vdbPath(), cfg.JournalDir); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"lib", "usr/sbin"} {
		if st, err := os.Stat(filepath.Join(cfg.RootDir, rel)); err != nil || !st.IsDir() {
			t.Fatalf("%s dangling after unmerge: %v", rel, err)
		}
	}
}
