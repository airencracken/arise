package merge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPMSMutationEAPI(t *testing.T) {
	for _, op := range []string{"install", "replace", "remove"} {
		t.Run(op, func(t *testing.T) {
			base := t.TempDir()
			root := filepath.Join(base, "root")
			cfg := MergeConfig{RootDir: root, VdbDir: filepath.Join(root, "var/db/pkg"), Category: "app-test", Package: "demo", Version: "1", JournalDir: filepath.Join(base, "journal")}
			image := filepath.Join(base, "image")
			if err := makeDestDir(image, map[string]string{"usr/bin/demo": "original"}); err != nil {
				t.Fatal(err)
			}
			old := cfg.VdbPath()
			installed := filepath.Join(root, "usr/bin/demo")
			if op != "install" {
				cfg.VDBMetadata = map[string]string{"EAPI": "9"}
				if err := Merge(t.Context(), image, cfg); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(old, "EAPI"), []byte("09\n"), 0644); err != nil {
					t.Fatal(err)
				}
			}
			hook := func() error { t.Error("ran a package hook"); return nil }
			var err error
			switch op {
			case "install":
				cfg.VDBMetadata = map[string]string{"EAPI": "9 "}
				err = Merge(t.Context(), image, cfg)
			case "replace":
				cfg.ReplacedVDBPath, cfg.Version, cfg.AllowLiveReplacement = old, "2", true
				cfg.BeforeReplacementRemoval = hook
				err = Merge(t.Context(), image, cfg)
			case "remove":
				err = UnmergeWithConfig(t.Context(), UnmergeConfig{RootDir: root, VDBDir: cfg.VdbDir, PackagePath: old, JournalDir: cfg.JournalDir, BeforeRemoval: hook})
			}
			if err == nil || !strings.Contains(err.Error(), "unsupported EAPI") {
				t.Errorf("unknown EAPI was not rejected: %v", err)
			}
			if op == "install" {
				if _, err := os.Stat(root); !os.IsNotExist(err) {
					t.Errorf("new root created: %v", err)
				}
				return
			}
			if got, err := os.ReadFile(installed); err != nil || string(got) != "original" {
				t.Errorf("payload changed: %q %v", got, err)
			}
			if got, err := os.ReadFile(filepath.Join(old, "EAPI")); err != nil || string(got) != "09\n" {
				t.Errorf("record changed: %q %v", got, err)
			}
		})
	}
}

func TestPMSUnknownOwner(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			base := t.TempDir()
			cfg := MergeConfig{RootDir: filepath.Join(base, "root"), VdbDir: filepath.Join(base, "root", "var", "db", "pkg"), Category: "cat", Package: "demo", Version: "1", JournalDir: filepath.Join(base, "journal"), VDBMetadata: map[string]string{"EAPI": api}}
			image := filepath.Join(base, "image")
			if err := makeDestDir(image, map[string]string{"usr/bin/demo": "original"}); err != nil {
				t.Fatal(err)
			}
			if err := Merge(t.Context(), image, cfg); err != nil {
				t.Fatal(err)
			}
			owner := filepath.Join(cfg.VdbDir, "cat/future-1")
			if err := os.MkdirAll(owner, 0755); err != nil {
				t.Fatal(err)
			}
			for k, v := range map[string]string{"EAPI": "0" + api + "\n", "CONTENTS": "obj /usr/bin/demo d41d8cd98f00b204e9800998ecf8427e 1\n"} {
				if err := os.WriteFile(filepath.Join(owner, k), []byte(v), 0644); err != nil {
					t.Fatal(err)
				}
			}
			_, err := CheckCollisions(image, cfg.VdbDir, nil)
			if err == nil || !strings.Contains(err.Error(), "unsupported EAPI") {
				t.Errorf("collision scan: %v", err)
			}
			err = UnmergeWithConfig(t.Context(), UnmergeConfig{RootDir: cfg.RootDir, VDBDir: cfg.VdbDir, PackagePath: cfg.VdbPath(), JournalDir: cfg.JournalDir})
			if err == nil || !strings.Contains(err.Error(), "unsupported EAPI") {
				t.Errorf("unmerge: %v", err)
			}
			if _, err := os.Stat(cfg.VdbPath()); err != nil {
				t.Error(err)
			}
			if data, err := os.ReadFile(filepath.Join(cfg.RootDir, "usr/bin/demo")); err != nil || string(data) != "original" {
				t.Errorf("payload changed: %q %v", data, err)
			}
		})
	}
}
