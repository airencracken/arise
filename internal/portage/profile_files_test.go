package portage

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPMSProfileDirectories(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			config, base, leaf := profileInspectionFixture(t)
			writeProfileFixture(t, filepath.Join(leaf, "eapi"), eapi+"\n")
			writeProfileFixture(t, filepath.Join(base, "make.defaults"), "ARCH=\"amd64\"\nUSE=\"masked stablemask pkgmask pkgstablemask\"\n")
			writeProfileFixture(t, filepath.Join(base, "package.provided"), "cat/old-1\n")
			writeProfileFixture(t, filepath.Join(leaf, "package.provided"), "cat/obsolete-1\n")
			writeProfileFixture(t, filepath.Join(filepath.Dir(leaf), "profiles.desc"), "amd64 leaf stable\n")
			names := map[string]string{"use.force": "forced", "use.mask": "masked", "use.stable.force": "stableforce", "use.stable.mask": "stablemask", "package.use.force": "pkgforce", "package.use.mask": "pkgmask", "package.use.stable.force": "pkgstableforce", "package.use.stable.mask": "pkgstablemask", "package.use": "choice"}
			if eapi == "9" {
				names["use.stable"] = "stabledefault"
				names["package.use.stable"] = "pkgstabledefault"
			}
			for file, flag := range names {
				dir := filepath.Join(leaf, file)
				if err := os.MkdirAll(filepath.Join(dir, "nested"), 0755); err != nil {
					t.Fatal(err)
				}
				prefix := ""
				if strings.HasPrefix(file, "package.") {
					prefix = "=cat/pkg-1:0 "
				}
				for name, val := range map[string]string{"99-last": flag, "10-first": "-" + flag, ".hidden": "ignored", "nested/bad": "ignored"} {
					writeProfileFixture(t, filepath.Join(dir, name), "# comment\n"+prefix+val+"\n")
				}
			}
			cfg, err := LoadEffectiveConfigWithEnvironment(config, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(cfg.PackageProvided, []string{"cat/old-1"}) {
				t.Fatalf("package.provided=%v", cfg.PackageProvided)
			}
			report, err := InspectProfile(t.Context(), config)
			if err != nil {
				t.Fatal(err)
			}
			for file := range names {
				lines := reportPolicy(t, report, file).Contributions
				if len(lines) != 2 || filepath.Base(lines[0].Source.Path) != "10-first" || lines[1].Source.Line != 2 {
					t.Errorf("%s: %+v", file, lines)
				}
			}
			for _, stable := range []bool{false, true} {
				flags := cfg.EffectiveUseForStability("cat/pkg-1", "0", "gentoo", stable)
				for file, flag := range names {
					want := !strings.Contains(file, "stable") || stable
					if strings.HasSuffix(file, "mask") {
						want = !want
					}
					if flags[flag] != want {
						t.Errorf("%s stable=%v: %v", file, stable, flags)
					}
				}
				if flags["ignored"] {
					t.Fatal("nested files leaked")
				}
			}
			if cfg.EffectiveUseFor("cat/pkg-2", "0", "gentoo")["choice"] {
				t.Error("version-specific rule leaked")
			}
			if list, err := ListProfiles(t.Context(), config, false); err != nil || len(list.Profiles) != 1 || !list.Profiles[0].Selected {
				t.Errorf("catalog %v: %v", list, err)
			}
			if diff, err := CompareProfiles(t.Context(), config, "gentoo:base", "active"); err != nil || len(diff.Policies) != len(names) {
				t.Errorf("diff: %+v %v", diff.Policies, err)
			}
		})
	}
}

func TestProfileFilesRejectUnsafeInputs(t *testing.T) {
	for _, scenario := range []string{"ancestor", "symlink", "malformed", "unknown-repo", "cycle", "outside", "old-directory"} {
		t.Run(scenario, func(t *testing.T) {
			config, base, leaf := profileInspectionFixture(t)
			writeProfileFixture(t, filepath.Join(leaf, "eapi"), "8\n")
			dir := filepath.Join(leaf, "package.use")
			if err := os.Mkdir(dir, 0755); err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "ancestor":
				if err := os.Symlink(t.TempDir(), filepath.Join(leaf, "link")); err != nil {
					t.Fatal(err)
				}
				writeProfileFixture(t, filepath.Join(leaf, "parent"), "link\n")
			case "symlink":
				if err := os.Symlink(filepath.Join(leaf, "parent"), filepath.Join(dir, "frag")); err != nil {
					t.Fatal(err)
				}
			case "malformed":
				writeProfileFixture(t, filepath.Join(dir, "frag"), "cat/pkg\n")
			case "unknown-repo":
				writeProfileFixture(t, filepath.Join(leaf, "parent"), "other:base\n")
			case "cycle":
				writeProfileFixture(t, filepath.Join(base, "parent"), "../leaf\n")
			case "outside":
				writeProfileFixture(t, filepath.Join(leaf, "parent"), "../..\n")
			case "old-directory":
				writeProfileFixture(t, filepath.Join(leaf, "eapi"), "6\n")
			}
			if _, err := LoadEffectiveConfig(config); err == nil {
				t.Error("resolver accepted invalid profile")
			}
			if _, err := InspectProfile(t.Context(), config); err == nil {
				t.Error("inspection accepted invalid profile")
			}
		})
	}
}

func TestPMSProfileVariables(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) { checkProfileVariables(t, api) })
	}
}

func checkProfileVariables(t *testing.T, api string) {
	t.Helper()
	config, base, leaf := profileInspectionFixture(t)
	for _, p := range []string{base, leaf} {
		writeProfileFixture(t, filepath.Join(p, "eapi"), api+"\n")
	}
	writeProfileFixture(t, filepath.Join(base, "make.defaults"), `ARCH="amd64"
USE_EXPAND_UNPREFIXED="ARCH"
USE_EXPAND="CPU"
USE_EXPAND_IMPLICIT="ARCH CPU"
USE_EXPAND_VALUES_ARCH="amd64 arm64"
USE_EXPAND_VALUES_CPU="a b c"
CPU="a b"
IUSE_IMPLICIT="remove prefix"
ENV_UNSET="DROP KEEP"
USE="prefix"
BASE="first"
ac_cv_local="supplied"
GZIP="unwanted"
DROP="unwanted"

`)
	writeProfileFixture(t, filepath.Join(leaf, "make.defaults"), `USE_EXPAND_UNPREFIXED="FEATURE"
USE_EXPAND_IMPLICIT="FEATURE"
USE_EXPAND_VALUES_FEATURE="free busy"
FEATURE="free"
IUSE_IMPLICIT="-remove extra"
ENV_UNSET="-KEEP SECOND"
CPU="-b c"
COPY="$BASE ${BASE}"
BASE="last"
`)
	cfg, err := LoadEffectiveConfigWithEnvironment(config, nil)
	if err != nil {
		t.Fatal(err)
	}
	report, err := InspectProfile(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"IUSE_IMPLICIT": "prefix extra", "USE_EXPAND_UNPREFIXED": "ARCH FEATURE", "ENV_UNSET": "DROP SECOND", "CPU": "a c", "COPY": "first first"} {
		if got := cfg.MakeConf[name]; got != want {
			t.Errorf("%s=%q, want %q", name, got, want)
		}
		if got := reportDefault(t, report, name).Value; got != want {
			t.Errorf("report %s=%q, want %q", name, got, want)
		}
	}
	flags := cfg.EffectiveUseFor("cat/pkg-1", "0", "gentoo")
	for _, name := range []string{"amd64", "free", "cpu_a", "cpu_c", "prefix"} {
		if !flags[name] {
			t.Errorf("missing %s in %v", name, flags)
		}
	}
	if flags["cpu_b"] || flags["feature_free"] {
		t.Errorf("wrong USE %v", flags)
	}
	env, err := cfg.PackageExecutionEnvironmentFor("cat/pkg-1", "0", "gentoo", map[string]string{"DROP": "one", "KEEP": "two", "SECOND": "three", "GZIP": "bad", "CDPATH": "bad", "GLOBIGNORE": "bad", "GREP_COLOR": "bad", "GREP_OPTIONS": "bad", "BZIP": "bad", "BZIP2": "bad", "USE": "amd64 free cpu_a cpu_c"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"DROP", "SECOND", "GZIP", "CDPATH", "GLOBIGNORE", "GREP_COLOR", "GREP_OPTIONS", "BZIP", "BZIP2"} {
		if _, ok := env[name]; ok {
			t.Errorf("%s escaped environment filtering", name)
		}
	}
	if env["ac_cv_local"] != "supplied" || env["COPY"] != "first first" || env["BASE"] != "last" {
		t.Errorf("missing profile defaults in ebuild environment: %v", env)
	}
	if env["KEEP"] != "two" || env["CPU"] != "a c" || env["FEATURE"] != "free" {
		t.Fatalf("wrong environment %v", env)
	}
}

func TestPMSProfileLinks(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			config, base, leaf := profileInspectionFixture(t)
			profiles := filepath.Dir(base)
			shared := filepath.Join(profiles, "shared")
			if err := os.MkdirAll(filepath.Join(shared, "fragments", "nested"), 0755); err != nil {
				t.Fatal(err)
			}
			writeProfileFixture(t, filepath.Join(shared, "level"), eapi+"\n")
			writeProfileFixture(t, filepath.Join(shared, "defaults"), "USE=\"enabled\"\n")
			writeProfileFixture(t, filepath.Join(shared, "mask"), "masked\n")
			writeProfileFixture(t, filepath.Join(base, "package.mask"), "cat/pkg\n")
			for path, target := range map[string]string{
				"eapi": "shared/level", "base/eapi": "../shared/level", "leaf/eapi": "../shared/level",
				"base/make.defaults": "../shared/defaults", "leaf/use.mask": "../shared/fragments",
				"shared/fragments/01": "../mask", "shared/fragments/02": "nested",
				"leaf/package.mask": filepath.Join(base, "package.mask"),
				"alias":             "leaf",
			} {
				if err := os.Symlink(target, filepath.Join(profiles, path)); err != nil {
					t.Fatal(err)
				}
			}
			if err := ValidateRepositoryProfiles(filepath.Dir(profiles)); err != nil {
				t.Fatal(err)
			}
			cfg, err := LoadEffectiveConfigWithEnvironment(config, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !cfg.EffectiveUseForStability("cat/pkg-1", "0", "gentoo", false)["enabled"] || !cfg.UseMaskedFor("cat/pkg-1", "0", "gentoo", "masked", false) {
				t.Fatalf("linked defaults or policy missing in %s", leaf)
			}
			report, err := InspectProfile(t.Context(), config)
			if err != nil {
				t.Fatal(err)
			}
			mask := reportPolicy(t, report, "package.mask")
			if !cfg.PackageMaskStatus("cat/pkg-1", "0", "gentoo").Masked || len(mask.Contributions) != 2 || mask.Contributions[1].Source.Path != filepath.Join(leaf, "package.mask") {
				t.Fatalf("linked mask lost its effect or logical source: %+v", mask)
			}
			if _, err := CompareProfiles(t.Context(), config, "gentoo:alias", "active"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestPMSProfileLogicalLines(t *testing.T) {
	for _, level := range []string{"7", "8", "9"} {
		t.Run(level, func(t *testing.T) {
			config, base, leaf := profileInspectionFixture(t)
			for _, dir := range []string{base, leaf} {
				writeProfileFixture(t, filepath.Join(dir, "eapi"), level+"\n")
			}
			writeProfileFixture(t, filepath.Join(base, "make.defaults"), "BASE=\"a\"\n")
			writeProfileFixture(t, filepath.Join(leaf, "make.defaults"), "LABEL=\"$BASE  \n  # part of the value\n\nb\"\nJOIN=\"before \\\nafter\"\nSPLIT_\\\nKEY=\"a\\\nb\"\nCOPY=\"${LABEL}:$JOIN\"\n")
			cfg, err := LoadEffectiveConfigWithEnvironment(config, nil)
			if err != nil {
				t.Fatal(err)
			}
			label := "a  \n  # part of the value\n\nb"
			for key, want := range map[string]string{"LABEL": label, "JOIN": "before after", "SPLIT_KEY": "ab", "COPY": label + ":before after"} {
				if got := cfg.MakeConf[key]; got != want {
					t.Errorf("%s=%q want %q", key, got, want)
				}
			}
			report, err := InspectProfile(t.Context(), config)
			if err != nil {
				t.Fatal(err)
			}
			if got := reportDefault(t, report, "COPY"); got.Value != label+":before after" || got.Contributions[0].Source.Line != 10 {
				t.Errorf("inspection: %+v", got)
			}
		})
	}
}

func TestPMSInvalidSystemEntries(t *testing.T) {
	config, _, leaf := profileInspectionFixture(t)
	for _, bad := range []string{"*", "*cat/pkg-1", "-*../pkg", "*cat/pkg cat/second", "*!!cat/pkg"} {
		writeProfileFixture(t, filepath.Join(leaf, "packages"), "# bad entry\n"+bad+"\n")
		if _, err := LoadEffectiveConfig(config); err == nil || !strings.Contains(err.Error(), "packages:2") {
			t.Errorf("%q: %v", bad, err)
		}
		if _, err := InspectProfile(t.Context(), config); err == nil || !strings.Contains(err.Error(), "packages:2") {
			t.Errorf("inspect %q: %v", bad, err)
		}
	}
}

func TestPMSProfileIncrementalGroups(t *testing.T) {
	for _, level := range []string{"7", "8", "9"} {
		t.Run(level, func(t *testing.T) {
			config, base, leaf := profileInspectionFixture(t)
			for _, dir := range []string{base, leaf} {
				writeProfileFixture(t, filepath.Join(dir, "eapi"), level+"\n")
			}
			writeProfileFixture(t, filepath.Join(base, "make.defaults"), `USE_EXPAND="OLD BOTH"
USE_EXPAND_UNPREFIXED="ARCH PLAIN"
OLD="a b"
BOTH="a b"
PLAIN="first second"
LATE="a b"
CONFIG_PROTECT="-* /etc /usr/local"
CONFIG_PROTECT_MASK="-* /etc/keep /etc/skip"
USE="a b"
ENV_UNSET="X Y"
`)
			writeProfileFixture(t, filepath.Join(leaf, "make.defaults"), `USE_EXPAND="-OLD -BOTH LATE"
USE_EXPAND_UNPREFIXED="-PLAIN BOTH"
OLD="replacement"
BOTH="-b c"
PLAIN="new"
LATE="-a d"
CONFIG_PROTECT="-/usr/local /opt/etc"
CONFIG_PROTECT_MASK="-/etc/keep"
ENV_UNSET="-X Z"
SNAPSHOT="$OLD $PLAIN $BOTH $LATE"
PATHS="$CONFIG_PROTECT $CONFIG_PROTECT_MASK"
USE="-a c"
REMOVED="$ENV_UNSET"
ENABLED="$USE"
`)
			cfg, err := LoadEffectiveConfigWithEnvironment(config, nil)
			if err != nil {
				t.Fatal(err)
			}
			report, err := InspectProfile(t.Context(), config)
			if err != nil {
				t.Fatal(err)
			}
			for k, want := range map[string]string{"ENABLED": "b c", "CONFIG_PROTECT": "/etc /opt/etc", "CONFIG_PROTECT_MASK": "/etc/skip", "PATHS": "/etc /opt/etc /etc/skip", "REMOVED": "Y Z", "OLD": "replacement", "PLAIN": "new", "BOTH": "a c", "LATE": "b d", "SNAPSHOT": "replacement new a c b d"} {
				if got := cfg.MakeConf[k]; got != want {
					t.Errorf("%s got %q want %q", k, got, want)
				}
				if got := reportDefault(t, report, k).Value; got != want {
					t.Errorf("inspection %s got %q want %q", k, got, want)
				}
			}
		})
	}
}
