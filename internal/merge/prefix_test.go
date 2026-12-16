package merge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func prefixMergeFixture(t *testing.T) (MergeConfig, string) {
	t.Helper()
	const prefix = "/opt/test prefix"
	root, image := t.TempDir(), t.TempDir()
	cfg := MergeConfig{
		RootDir: root, EPrefix: prefix, VdbDir: filepath.Join(root, prefix, "var/db/pkg"),
		JournalDir: t.TempDir(), Category: "app-misc", Package: "probe", Version: "1",
		VDBMetadata: map[string]string{"EPREFIX": prefix, "EAPI": "8", "SLOT": "0"},
	}
	for _, dir := range []string{cfg.VdbDir, filepath.Join(root, "etc"), filepath.Join(image, prefix, "etc")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(image, prefix, "etc/probe"), []byte("new"), 0644); err != nil {
		t.Fatal(err)
	}
	return cfg, image
}

func TestPrefixMergePolicy(t *testing.T) {
	cfg, image := prefixMergeFixture(t)
	parent := filepath.Join(cfg.RootDir, "opt")
	if err := os.Chmod(parent, 0711); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(cfg.RootDir, cfg.EPrefix, "etc")
	if err := os.Mkdir(target, 0755); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"probe", "mask"} {
		if err := os.WriteFile(filepath.Join(target, file), []byte("local"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(image, cfg.EPrefix, "etc/mask"), []byte("new"), 0644); err != nil {
		t.Fatal(err)
	}
	cfg.ConfigProtectMask = []string{"/etc/mask"}
	if err := Merge(t.Context(), image, cfg); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(parent); err != nil || info.Mode().Perm() != 0711 {
		t.Fatalf("changed parent: %v %v", info, err)
	}
	for name, want := range map[string]string{"probe": "local", "._cfg0000_probe": "new", "mask": "new"} {
		data, err := os.ReadFile(filepath.Join(target, name))
		if err != nil || string(data) != want {
			t.Errorf("%s: %q (%v)", name, data, err)
		}
	}
}

func TestPrefixMergeRefusal(t *testing.T) {
	for _, kind := range []string{"image", "alias", "counter", "hardlink", "registry", "contents", "record", "unmerge"} {
		t.Run(kind, func(t *testing.T) {
			cfg, image := prefixMergeFixture(t)
			root := filepath.Join(cfg.RootDir, cfg.EPrefix)
			native := filepath.Join(cfg.RootDir, "etc/probe")
			write := func(name, data string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(name, []byte(data), 0644); err != nil {
					t.Fatal(err)
				}
			}
			write(native, "41")
			old := cfg.vdbPath()
			switch kind {
			case "image":
				write(filepath.Join(image, "etc/probe"), "bad")
			case "alias":
				if err := os.Symlink("../../etc", filepath.Join(root, "etc")); err != nil {
					t.Fatal(err)
				}
			case "counter", "hardlink":
				if err := os.MkdirAll(filepath.Join(root, "var/cache/edb"), 0755); err != nil {
					t.Fatal(err)
				}
				link := os.Symlink
				if kind == "hardlink" {
					link = os.Link
				}
				if err := link(native, filepath.Join(root, "var/cache/edb/counter")); err != nil {
					t.Fatal(err)
				}
			case "registry":
				cfg.PreserveLibs = true
				write(filepath.Join(root, "var/lib/portage/preserved_libs_registry"), `{"app-misc/test:0":["app-misc/test-1",1,["/etc/probe"]]}`)
			default:
				write(filepath.Join(old, "EPREFIX"), cfg.EPrefix+"\n")
				write(filepath.Join(old, "CONTENTS"), "obj /etc/probe 00000000000000000000000000000000 1\n")
				if kind == "record" {
					write(filepath.Join(old, "EPREFIX"), "/different\n")
					write(filepath.Join(old, "CONTENTS"), "")
				}
				cfg.ReplacedVDBPath = old
				cfg.Version = "2"
			}
			var err error
			if kind == "unmerge" {
				err = UnmergeWithConfig(t.Context(), UnmergeConfig{RootDir: cfg.RootDir, EPrefix: cfg.EPrefix, VDBDir: cfg.VdbDir, PackagePath: old, JournalDir: cfg.JournalDir})
			} else {
				err = Merge(t.Context(), image, cfg)
			}
			if err == nil || !strings.Contains(err.Error(), "EPREFIX") {
				t.Errorf("expected EPREFIX refusal for %s, got %v", kind, err)
			}
			if got, err := os.ReadFile(native); err != nil || string(got) != "41" {
				t.Errorf("native file changed: %q, %v", got, err)
			}
			if _, err := os.Lstat(cfg.vdbPath()); !os.IsNotExist(err) {
				t.Errorf("new VDB record survived failure: %v", err)
			}
			if kind != "alias" {
				if _, err := os.Lstat(filepath.Join(root, "etc/probe")); !os.IsNotExist(err) {
					t.Errorf("payload survived failure: %v", err)
				}
			}
		})
	}
}
