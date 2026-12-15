package merge

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPMSProtectedConfigLink(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			root, image := t.TempDir(), t.TempDir()
			cfg := MergeConfig{Category: "cat", Package: "dns", Version: "1", RootDir: root, VdbDir: filepath.Join(root, "var/db/pkg"), JournalDir: t.TempDir(), ConfigProtect: []string{"/etc"}, VDBMetadata: map[string]string{"EAPI": api}}
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			etc := filepath.Join(root, "etc")
			link := filepath.Join(etc, "resolv.conf")
			next := filepath.Join(etc, "._cfg0001_resolv.conf")
			check(os.Mkdir(etc, 0755))
			check(os.Mkdir(filepath.Join(image, "etc"), 0755))
			check(os.WriteFile(filepath.Join(image, "etc/resolv.conf"), []byte("default"), 0644))
			check(os.WriteFile(filepath.Join(etc, "managed"), []byte("local"), 0600))
			check(os.Symlink("managed", link))
			check(os.Symlink("missing", filepath.Join(etc, "._cfg0000_resolv.conf")))
			verify := func() {
				t.Helper()
				if target, err := os.Readlink(link); err != nil || target != "managed" {
					t.Errorf("replaced local link %q: %v", target, err)
				}
				if data, err := os.ReadFile(link); err != nil || string(data) != "local" {
					t.Errorf("changed local config %q: %v", data, err)
				}
				if data, err := os.ReadFile(next); err != nil || string(data) != "default" {
					t.Errorf("missing pending config %q: %v", data, err)
				}
			}
			stop := errors.New("rollback")
			cfg.BeforeCommit = func() error { verify(); return stop }
			if err := Merge(t.Context(), image, cfg); !errors.Is(err, stop) {
				t.Fatalf("rollback: %v", err)
			}
			if _, err := os.Lstat(next); !os.IsNotExist(err) {
				t.Fatalf("left pending update after rollback: %v", err)
			}
			// Owning a symlink's referent cannot authorize replacing the link.
			other := t.TempDir()
			check(os.WriteFile(filepath.Join(other, "CONTENTS"), []byte("obj /etc/managed deadbeef 1\n"), 0644))
			if err := validateLiveReplacementTargets(image, root, other); err == nil {
				t.Fatal("ownership of referent authorized replacing the link")
			}
			check(validateLiveNewInstallTargets(image, root, cfg.ConfigProtect, nil, api))
			if err := validateLiveNewInstallTargets(image, root, cfg.ConfigProtect, []string{"/etc/resolv.conf"}, api); err == nil {
				t.Fatal("mask bypassed live ownership check")
			}
			cfg.BeforeCommit = nil
			check(Merge(t.Context(), image, cfg))
			verify()
			data, err := os.ReadFile(filepath.Join(cfg.VdbPath(), "CONTENTS"))
			check(err)
			if !strings.Contains(string(data), "obj /etc/._cfg0001_resolv.conf ") || strings.Contains(string(data), "obj /etc/resolv.conf ") {
				t.Fatalf("ownership %s", data)
			}
			check(validateLiveReplacementTargetsWithConfig(image, root, cfg.VdbPath(), cfg.ConfigProtect, nil))
			check(os.Remove(link))
			check(os.Symlink("/missing", link))
			cfg.ReplacedVDBPath = cfg.VdbPath()
			cfg.Version = "2"
			check(Merge(t.Context(), image, cfg))
			if target, err := os.Readlink(link); err != nil || target != "/missing" {
				t.Fatalf("replaced dangling link %q: %v", target, err)
			}
			if data, err := os.ReadFile(filepath.Join(etc, "._cfg0002_resolv.conf")); err != nil || string(data) != "default" {
				t.Fatalf("missing second update %q: %v", data, err)
			}
		})
	}
}
