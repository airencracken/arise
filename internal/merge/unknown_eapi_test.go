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
