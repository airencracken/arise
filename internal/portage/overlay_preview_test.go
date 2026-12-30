package portage

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestOverlayPreviewPolicy(t *testing.T) {
	config, _, leaf := profileInspectionFixture(t)
	main := filepath.Dir(filepath.Dir(leaf))
	overlay := filepath.Join(t.TempDir(), "extra")
	for _, dir := range []string{"profiles/other", "metadata"} {
		if err := os.MkdirAll(filepath.Join(overlay, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	writeProfileFixture(t, filepath.Join(config, "repos.conf"), "[gentoo]\nlocation = "+main+"\n[extra]\nlocation = "+overlay+"\n")
	writeProfileFixture(t, filepath.Join(overlay, "metadata/layout.conf"), "masters = gentoo\n")
	writeProfileFixture(t, filepath.Join(overlay, "profiles/package.mask"), "cat/masked\n")
	writeProfileFixture(t, filepath.Join(overlay, "profiles/license_groups"), "EXTRA MIT\n")
	writeProfileFixture(t, filepath.Join(config, "package.mask"), "cat/local\n")
	cfg, err := PreviewWithoutRepository(t.Context(), config, "extra")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(cfg.PackageMask, "cat/local") || slices.Contains(cfg.PackageMask, "cat/masked") || len(cfg.LicenseGroups["EXTRA"]) != 0 {
		t.Fatalf("candidate masks %v groups %v", cfg.PackageMask, cfg.LicenseGroups)
	}
	active, err := LoadEffectiveConfig(config)
	if err != nil || !slices.Contains(active.PackageMask, "cat/masked") || len(active.LicenseGroups["EXTRA"]) == 0 {
		t.Fatalf("active repository policy lost %v %v", active, err)
	}
	if _, err = PreviewWithoutRepository(t.Context(), config, "gentoo"); err == nil || !strings.Contains(err.Error(), "master") {
		t.Fatalf("master exclusion: %v", err)
	}
	writeProfileFixture(t, filepath.Join(leaf, "parent"), "extra:other\n")
	if _, err = PreviewWithoutRepository(t.Context(), config, "extra"); err == nil {
		t.Fatal("ignored inherited overlay profile")
	}
}

func TestProfileSetRequiresOptIn(t *testing.T) {
	config, _, leaf := profileInspectionFixture(t)
	writeProfileFixture(t, filepath.Join(leaf, "packages"), "*cat/core\ncat/extra\n")
	root := filepath.Dir(filepath.Dir(leaf))
	if err := os.MkdirAll(filepath.Join(root, "metadata"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, enabled := range []bool{false, true} {
		formats := "portage-2"
		if enabled {
			formats += " profile-set"
		}
		writeProfileFixture(t, filepath.Join(root, "metadata/layout.conf"), "profile-formats = "+formats+"\n")
		cfg, err := LoadEffectiveConfig(config)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Contains(cfg.SystemSet, "cat/core") || slices.Contains(cfg.SystemSet, "cat/extra") || slices.Contains(cfg.ProfileSet, "cat/extra") != enabled || slices.Contains(cfg.ProfileSet, "cat/core") {
			t.Fatalf("enabled %v system %v profile %v", enabled, cfg.SystemSet, cfg.ProfileSet)
		}
	}
}
