package portage

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLocalProfilePolicy(t *testing.T) {
	config, base, leaf := profileInspectionFixture(t)
	local := filepath.Join(config, "profile")
	force := filepath.Join(local, "package.use.force")
	if err := os.MkdirAll(force, 0755); err != nil {
		t.Fatal(err)
	}
	writeProfileFixture(t, filepath.Join(base, "make.defaults"), "ARCH=\"amd64\"\nFEATURE=\"parent\"\n")
	writeProfileFixture(t, filepath.Join(leaf, "use.mask"), "static-libs\n")
	writeProfileFixture(t, filepath.Join(local, "use.mask"), "-static-libs\n")
	writeProfileFixture(t, filepath.Join(local, "make.defaults"), "FEATURE=\"local\"\n")
	writeProfileFixture(t, filepath.Join(local, "package.use.mask"), "sys-libs/zlib minizip\n")
	writeProfileFixture(t, filepath.Join(local, "package.mask"), "=sys-libs/zlib-3\n")
	writeProfileFixture(t, filepath.Join(local, "package.use"), "sys-libs/zlib local-default\n")
	writeProfileFixture(t, filepath.Join(local, "parent"), "../not-a-profile\n")
	writeProfileFixture(t, filepath.Join(force, "10"), "sys-libs/zlib static-libs\n")
	writeProfileFixture(t, filepath.Join(force, "20"), "sys-libs/zlib -static-libs\n")
	writeProfileFixture(t, filepath.Join(force, "30"), "=sys-libs/zlib-1 static-libs\n")
	writeProfileFixture(t, filepath.Join(config, "package.use"), "sys-libs/zlib minizip -static-libs\n")
	cfg, err := LoadEffectiveConfigWithEnvironment(config, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ProfilePath != leaf || !slices.Equal(cfg.ProfileParents, []string{base}) || cfg.MakeConf["FEATURE"] != "local" {
		t.Errorf("unexpected identity or defaults: %q %v %q", cfg.ProfilePath, cfg.ProfileParents, cfg.MakeConf["FEATURE"])
	}
	for _, version := range []string{"1", "2"} {
		cpv := "sys-libs/zlib-" + version
		flags := cfg.EffectiveUseFor(cpv, "0", "gentoo")
		if flags["minizip"] || flags["static-libs"] != (version == "1") || !flags["local-default"] {
			t.Errorf("%s: %v", cpv, flags)
		}
	}
	status := cfg.PackageMaskStatus("sys-libs/zlib-3", "0", "gentoo")
	if !status.Masked || status.Source != filepath.Join(local, "package.mask") {
		t.Errorf("missing local package mask: %+v", status)
	}
	report, err := InspectProfile(t.Context(), config)
	if err != nil || len(report.Layers) != 2 || reportDefault(t, report, "FEATURE").Value != "parent" {
		t.Errorf("repository-only report includes user settings: %v", err)
	}
	writeProfileFixture(t, filepath.Join(config, "make.conf"), "FEATURE=\"user\"\n")
	cfg, err = LoadEffectiveConfigWithEnvironment(config, nil)
	if err != nil || cfg.MakeConf["FEATURE"] != "user" {
		t.Errorf("make.conf precedence: %v", err)
	}
	writeProfileFixture(t, filepath.Join(local, "eapi"), "future\n")
	if _, err := LoadEffectiveConfigWithEnvironment(config, nil); err == nil || !strings.Contains(err.Error(), "future") {
		t.Errorf("local profile used with unsupported EAPI: %v", err)
	}
}

func TestLocalProfileErrors(t *testing.T) {
	for _, mode := range []string{"file", "link", "fragment"} {
		t.Run(mode, func(t *testing.T) {
			config, _, _ := profileInspectionFixture(t)
			local := filepath.Join(config, "profile")
			switch mode {
			case "file":
				writeProfileFixture(t, local, "")
			case "link":
				if err := os.Symlink(t.TempDir(), local); err != nil {
					t.Fatal(err)
				}
			case "fragment":
				if err := os.MkdirAll(filepath.Join(local, "package.use.force"), 0755); err != nil {
					t.Fatal(err)
				}
				writeProfileFixture(t, filepath.Join(local, "package.use.force/01"), "invalid\n")
			}
			if mode == "link" {
				if cfg, err := LoadConfig(config); err == nil || cfg != nil {
					t.Error("raw config accepted redirected package.provided directory")
				}
			}
			if cfg, err := LoadEffectiveConfigWithEnvironment(config, nil); err == nil || cfg != nil {
				t.Fatalf("invalid local profile accepted: %v", err)
			}
		})
	}
}
