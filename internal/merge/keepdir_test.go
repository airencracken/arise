package merge

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	legacyMarker  = "var/lib/demo/.keep_app-misc_demo_0_1"
	currentMarker = "var/lib/demo/.keep_app-misc_demo-0"
)

func keepdirFixture(t *testing.T) (MergeConfig, string) {
	t.Helper()
	root := t.TempDir()
	cfg := MergeConfig{RootDir: root, VdbDir: filepath.Join(root, "var/db/pkg"), Category: "app-misc", Package: "demo",
		Version: "1", JournalDir: t.TempDir(), VDBMetadata: map[string]string{"EAPI": "8", "SLOT": "0/1"}}
	old, image := t.TempDir(), t.TempDir()
	if err := makeDestDir(old, map[string]string{legacyMarker: ""}); err != nil {
		t.Fatal(err)
	}
	if err := Merge(t.Context(), old, cfg); err != nil {
		t.Fatal(err)
	}
	cfg.ReplacedVDBPath, cfg.Version, cfg.VDBMetadata["SLOT"] = cfg.VdbPath(), "2", "0/2"
	for _, dir := range []string{root, image} {
		if err := makeDestDir(dir, map[string]string{currentMarker: ""}); err != nil {
			t.Fatal(err)
		}
	}
	return cfg, image
}

func TestKeepdirMigrationRejectsUnrelatedPaths(t *testing.T) {
	for _, kind := range []string{"local data", "staged data", "link", "hardlink", "mode", "changed sibling", "missing sibling", "unrecorded sibling", "wrong slot", "wrong package", "restore"} {
		t.Run(kind, func(t *testing.T) {
			cfg, image := keepdirFixture(t)
			live := filepath.Join(cfg.RootDir, currentMarker)
			old := filepath.Join(cfg.RootDir, legacyMarker)
			var err error
			switch kind {
			case "local data":
				err = os.WriteFile(live, []byte("local"), 0644)
			case "staged data":
				err = os.WriteFile(filepath.Join(image, currentMarker), []byte("payload"), 0644)
			case "link":
				if err = os.Remove(live); err == nil {
					err = os.Symlink(old, live)
				}
			case "hardlink":
				err = os.Link(live, live+".copy")
			case "mode":
				err = os.Chmod(live, 0600)
			case "changed sibling":
				err = os.WriteFile(old, []byte("local"), 0644)
			case "missing sibling":
				err = os.Remove(old)
			case "unrecorded sibling":
				err = os.WriteFile(filepath.Join(cfg.ReplacedVDBPath, "CONTENTS"), nil, 0644)
			case "wrong slot":
				err = os.WriteFile(filepath.Join(cfg.ReplacedVDBPath, "SLOT"), []byte("1"), 0644)
			case "wrong package":
				cfg.Package = "other"
			case "restore":
				cfg.RestoreVDB = true
			}
			if err != nil {
				t.Fatal(err)
			}
			var conflict *ownershipConflict
			if err := cfg.validateReplacementTargets(image, cfg.ReplacedVDBPath); !errors.As(err, &conflict) {
				t.Fatalf("expected ownership conflict, got %v", err)
			}
		})
	}
}

func TestKeepdirMigrationForeignOwner(t *testing.T) {
	cfg, image := keepdirFixture(t)
	if err := cfg.validateReplacementTargets(image, cfg.ReplacedVDBPath); err != nil {
		t.Fatal(err)
	}
	record := "obj /" + currentMarker + " " + emptyObjectMD5 + " 1\n"
	if err := makeDestDir(cfg.VdbDir, map[string]string{"other/pkg-1/CONTENTS": record, "other/pkg-1/EAPI": "8\n"}); err != nil {
		t.Fatal(err)
	}
	var conflict *ownershipConflict
	if err := Merge(t.Context(), image, cfg); !errors.As(err, &conflict) || !strings.Contains(strings.Join(conflict.details, " "), "other/pkg") {
		t.Fatalf("expected other owner to block adoption, got %v", err)
	}
}

func TestKeepdirMigrationRollback(t *testing.T) {
	for _, changed := range []bool{false, true} {
		cfg, image := keepdirFixture(t)
		if err := cfg.validateReplacementTargets(image, cfg.ReplacedVDBPath); err != nil {
			t.Fatal(err)
		}
		live := filepath.Join(cfg.RootDir, currentMarker)
		stop := errors.New("stop after retirement")
		cfg.AfterReplacementRemoval = func() error { return stop }
		want := ""
		if changed {
			want = "local change"
			cfg.AfterPreimageBatch = func() error { return os.WriteFile(live, []byte(want), 0644) }
		}
		err := Merge(t.Context(), image, cfg)
		if changed {
			if err == nil || !strings.Contains(err.Error(), "keepdir marker changed") {
				t.Fatalf("missed change after preflight: %v", err)
			}
		} else if !errors.Is(err, stop) {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(live); err != nil || string(data) != want {
			t.Fatalf("local marker after rollback: %q %v", data, err)
		}
		for _, path := range []string{filepath.Join(cfg.RootDir, legacyMarker), filepath.Join(cfg.ReplacedVDBPath, "CONTENTS")} {
			if _, err := os.Stat(path); err != nil {
				t.Fatal(err)
			}
		}
	}
}
