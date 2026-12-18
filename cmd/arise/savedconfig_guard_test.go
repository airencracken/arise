package main

import (
	"crypto/md5"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/merge"
)

// BusyBox upgrades install a versioned savedconfig inside the approved
// configuration tree. The next package must still see all unrelated edits.
func TestMutationGuardSavedConfig(t *testing.T) {
	for _, change := range []string{"upgrade", "first", "edited", "other", "policy", "rollback", "redirected", "unowned", "mode", "staged", "sibling-slot", "preserved", "postinst", "directory"} {
		t.Run(change, func(t *testing.T) {
			g, result := newMutationTestGuardWithDependency(t, true)
			root := filepath.Dir(g.vdbDir)
			g.configRoot = filepath.Join(root, "etc/portage")
			if err := os.MkdirAll(g.configRoot, 0755); err != nil {
				t.Fatal(err)
			}
			write := func(path, data string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(data), 0644); err != nil {
					t.Fatal(err)
				}
			}
			const base = "etc/portage/savedconfig/dev-libs"
			old := filepath.Join(root, base, "codec-1")
			newPath := filepath.Join(root, base, "codec-2")
			previous := filepath.Join(g.vdbDir, "dev-libs/codec-1")
			if change != "first" {
				write(old, "old")
				info, err := os.Stat(old)
				if err != nil {
					t.Fatal(err)
				}
				write(filepath.Join(previous, "CONTENTS"), fmt.Sprintf("obj /%s/codec-1 %x %d\n", base, md5.Sum([]byte("old")), info.ModTime().Unix()))
			}
			if change == "preserved" {
				write(old, "admin edits")
			}
			image := t.TempDir()
			staged := filepath.Join(image, base, "codec-2")
			if change == "directory" {
				newPath = filepath.Join(newPath, "nested", "config")
				staged = filepath.Join(staged, "nested", "config")
			}
			write(staged, "new")
			if change == "unowned" {
				write(filepath.Join(image, base, "other-2"), "unrelated")
			}
			var err error
			g.snapshot, err = captureMutationState(g.vdbDir, g.worldPath, g.configRoot, g.actions)
			if err != nil {
				t.Fatal(err)
			}
			if err = g.validate(); err != nil {
				t.Fatal(err)
			}
			cfg := merge.MergeConfig{
				OnSavedConfig: g.savedConfig, RootDir: root, VdbDir: g.vdbDir,
				Category: "dev-libs", Package: "codec", Version: "2",
				JournalDir: filepath.Join(root, "journals"), ReplacedVDBPath: previous,
				VDBMetadata: map[string]string{"SLOT": "0", "EAPI": "8", "repository": "gentoo"},
			}
			if change == "postinst" {
				cfg.AfterCommit = func() error {
					write(newPath, "postinst edit")
					return nil
				}
			}
			if change == "rollback" {
				cfg.AfterPayloadSync = func() error { return fmt.Errorf("simulated failure") }
			}
			if change == "staged" {
				cfg.AfterPayloadSync = func() error {
					write(filepath.Join(image, base, "codec-2"), "unexpected")
					write(newPath, "unexpected")
					return nil
				}
			}
			if change == "sibling-slot" {
				sibling := result.Install[0]
				sibling.Atom, err = atom.ParsePackageAtom("=dev-libs/codec-3")
				if err != nil {
					t.Fatal(err)
				}
				g.actions = append(g.actions, sibling)
			}
			err = merge.Merge(t.Context(), image, cfg)
			if change == "rollback" {
				if err == nil || !strings.Contains(err.Error(), "simulated failure") {
					t.Fatalf("rollback: %v", err)
				}
				if err = g.validate(); err != nil {
					t.Fatalf("rollback advanced approved state: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if change == "preserved" {
				if got, err := os.ReadFile(old); err != nil || string(got) != "admin edits" {
					t.Fatalf("lost modified predecessor %q: %v", got, err)
				}
			} else if _, err := os.Lstat(old); !os.IsNotExist(err) {
				t.Fatalf("obsolete savedconfig still present: %v", err)
			}
			switch change {
			case "edited":
				write(newPath, "local")
			case "other":
				write(filepath.Join(root, base, "other-1"), "local")
			case "policy":
				write(filepath.Join(g.configRoot, "make.conf"), "USE=changed")
			case "mode":
				if err = os.Chmod(newPath, 0600); err != nil {
					t.Fatal(err)
				}
			case "redirected":
				moved := filepath.Join(root, "outside")
				if err = os.Rename(newPath, moved); err != nil {
					t.Fatal(err)
				}
				if err = os.Symlink(moved, newPath); err != nil {
					t.Fatal(err)
				}
			}
			if err = g.record(); err != nil {
				t.Fatal(err)
			}
			g.complete(result.Install[0])
			err = g.validate()
			if change == "upgrade" || change == "first" || change == "preserved" || change == "directory" {
				if err != nil {
					t.Fatalf("rejected package-owned output: %v", err)
				}
				write(newPath, "edited after commit")
				err = g.validate()
			}
			if err == nil || !strings.Contains(err.Error(), "selected sources changed") {
				t.Fatalf("missed external change: %v", err)
			}
			if change == "policy" && (!strings.Contains(err.Error(), filepath.Join(g.configRoot, "make.conf")) || strings.Contains(err.Error(), "USE=changed")) {
				t.Fatalf("diagnostic should identify the edited path only: %v", err)
			}
		})
	}
}
