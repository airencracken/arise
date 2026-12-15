package merge

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSlotMoveRollback(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	cfg := MergeConfig{RootDir: root, VdbDir: filepath.Join(root, "var/db/pkg"), JournalDir: filepath.Join(base, "journals"), Category: "app-misc", Package: "demo"}
	for _, v := range []string{"1", "2", "3"} {
		cfg.Version = v
		cfg.VDBMetadata = map[string]string{"SLOT": v, "EAPI": "8"}
		image := t.TempDir()
		if err := makeDestDir(image, map[string]string{"usr/bin/demo" + v: v}); err != nil {
			t.Fatal(err)
		}
		if err := Merge(t.Context(), image, cfg); err != nil {
			t.Fatal(err)
		}
	}
	image := t.TempDir()
	if err := makeDestDir(image, map[string]string{"usr/bin/new": "new"}); err != nil {
		t.Fatal(err)
	}
	cfg.Version = "1"
	cfg.VDBMetadata["SLOT"] = "2"
	cfg.ReplacedVDBPath = filepath.Join(cfg.VdbDir, "app-misc/demo-2")
	for _, extra := range []*SlotReplacement{nil, {Slot: "3"}} {
		cfg.SameCPV = extra
		if err := Merge(t.Context(), image, cfg); err == nil {
			t.Fatal("missing or stale second predecessor accepted")
		}
	}
	cfg.SameCPV = &SlotReplacement{Slot: "1"}
	injected := errors.New("second removal failed")
	cfg.AfterReplacementRemoval = func() error {
		for _, path := range []string{"usr/bin/demo1", "usr/bin/demo2", "var/db/pkg/app-misc/demo-2"} {
			if _, err := os.Stat(filepath.Join(root, path)); !os.IsNotExist(err) {
				t.Errorf("%s still present before rollback: %v", path, err)
			}
		}
		return injected
	}
	if err := Merge(t.Context(), image, cfg); !errors.Is(err, injected) {
		t.Fatalf("injection: %v", err)
	}
	for _, v := range []string{"1", "2", "3"} {
		for _, name := range []string{"usr/bin/demo" + v, "var/db/pkg/app-misc/demo-" + v + "/SLOT"} {
			if data, err := os.ReadFile(filepath.Join(root, name)); err != nil || strings.TrimSpace(string(data)) != v {
				t.Errorf("restore %s = %q %v", name, data, err)
			}
		}
	}
	if _, err := os.Stat(filepath.Join(root, "usr/bin/new")); !os.IsNotExist(err) {
		t.Fatalf("new payload survived rollback: %v", err)
	}
}
