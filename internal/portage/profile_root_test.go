package portage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// PMS 4 and 5.2.1–2. Only the owning repository supplies the default.
// A directory named profiles is also a valid component of a profile path.
func TestPMSProfileRoot(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			t.Run("nested", func(t *testing.T) {
				config, base, leaf := profileInspectionFixture(t)
				root := filepath.Dir(base)
				inner := filepath.Join(root, "arch", "profiles")
				nested := filepath.Join(inner, "desktop")
				if err := os.MkdirAll(nested, 0755); err != nil {
					t.Fatal(err)
				}
				writeProfileFixture(t, filepath.Join(root, "eapi"), api+"\n")
				other := "9"
				if api == "9" {
					other = "8"
				}
				writeProfileFixture(t, filepath.Join(inner, "eapi"), other+"\n")
				writeProfileFixture(t, filepath.Join(nested, "use.stable"), "selected\n")
				writeProfileFixture(t, filepath.Join(leaf, "parent"), "../arch/profiles/desktop\n")
				check := func(want bool) {
					t.Helper()
					cfg, err := LoadEffectiveConfigWithEnvironment(config, nil)
					if err != nil {
						t.Fatal(err)
					}
					if got := cfg.EffectiveUseForStability("cat/pkg-1", "0", "gentoo", true)["selected"]; got != want {
						t.Errorf("stable flag enabled=%v, want %v", got, want)
					}
					report, err := InspectProfile(t.Context(), config)
					if err != nil {
						t.Fatal(err)
					}
					if got := reportPolicy(t, report, "use.stable").Contributions; (len(got) > 0) != want {
						t.Errorf("inspection reports %d stable contributions, want enabled=%v", len(got), want)
					}
				}
				check(api == "9")
				writeProfileFixture(t, filepath.Join(nested, "eapi"), other+"\n")
				check(other == "9")
			})
			t.Run("parent", func(t *testing.T) {
				config, base, leaf := profileInspectionFixture(t)
				root := filepath.Dir(base)
				dest := filepath.Join(root, "arch")
				if err := os.MkdirAll(filepath.Join(dest, "child"), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("arch/child", filepath.Join(root, "alias")); err != nil {
					t.Fatal(err)
				}
				writeProfileFixture(t, filepath.Join(root, "eapi"), api+"\n")
				writeProfileFixture(t, filepath.Join(dest, "make.defaults"), "ARCH=\"amd64\"\n")
				writeProfileFixture(t, filepath.Join(leaf, "parent"), "../alias/..\n")
				cfg, err := LoadEffectiveConfigWithEnvironment(config, nil)
				if err != nil {
					t.Fatal(err)
				}
				if cfg.MakeConf["ARCH"] != "amd64" {
					t.Errorf("link followed by .. selected ARCH=%q", cfg.MakeConf["ARCH"])
				}
				report, err := InspectProfile(t.Context(), config)
				if err != nil {
					t.Fatal(err)
				}
				if len(report.Layers) != 2 || report.Layers[0].Path != dest {
					t.Errorf("parent layers: %v", report.Layers)
				}
				writeProfileFixture(t, filepath.Join(leaf, "parent"), "../missing/../base\n")
				if _, err := InspectProfile(t.Context(), config); !os.IsNotExist(err) {
					t.Errorf("missing intermediate directory: %v", err)
				}
			})
			t.Run("active", func(t *testing.T) {
				config, base, _ := profileInspectionFixture(t)
				root := filepath.Dir(base)
				link := filepath.Join(config, "make.profile")
				if err := os.Rename(link, link+".old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(filepath.Join(base, "child"), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("base/child", filepath.Join(root, "alias")); err != nil {
					t.Fatal(err)
				}
				rel, err := filepath.Rel(config, root)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(rel+"/alias/..", link); err != nil {
					t.Fatal(err)
				}
				writeProfileFixture(t, filepath.Join(root, "eapi"), api+"\n")
				writeProfileFixture(t, filepath.Join(base, "deprecated"), "leaf\n")
				writeProfileFixture(t, filepath.Join(base, "make.defaults"), "ARCH=\"amd64\"\n")
				report, err := InspectProfile(t.Context(), config)
				if err != nil {
					t.Fatal(err)
				}
				if report.ActivePath != base || report.Deprecation == nil || report.Deprecation.Replacement != "leaf" || reportDefault(t, report, "ARCH").Value != "amd64" {
					t.Errorf("selected profile and its metadata disagree: %+v", report)
				}
			})
			t.Run("unconfigured", func(t *testing.T) {
				config, base, leaf := profileInspectionFixture(t)
				if err := os.Rename(filepath.Join(config, "repos.conf"), filepath.Join(config, "repos.conf.off")); err != nil {
					t.Fatal(err)
				}
				top := filepath.Join(filepath.Dir(base), "eapi")
				for _, dir := range []string{base, leaf} {
					writeProfileFixture(t, filepath.Join(dir, "eapi"), api+"\n")
				}
				checkRejected := func(path string) {
					t.Helper()
					if _, err := InspectProfile(t.Context(), config); err == nil || !strings.Contains(err.Error(), path) {
						t.Errorf("inspection ignored %s: %v", path, err)
					}
					if _, err := LoadEffectiveConfigWithEnvironment(config, nil); err == nil || !strings.Contains(err.Error(), path) {
						t.Errorf("resolution ignored %s: %v", path, err)
					}
				}
				writeProfileFixture(t, top, "future\n")
				checkRejected(top)
				writeProfileFixture(t, top, api+"\n")
				name := filepath.Join(filepath.Dir(base), "repo_name")
				writeProfileFixture(t, name, "bad.name\n")
				checkRejected(name)
				writeProfileFixture(t, name, "gentoo\n")
				if _, err := InspectProfile(t.Context(), config); err != nil {
					t.Fatal(err)
				}

			})
		})
	}
}

// PMS 3.1 forbids fixed name lengths. Check the grammar-neutral readers
// with names that used to hit their 10 MiB ceiling, then a short line to
// ensure the reader consumed the complete input.
func TestPMSConfigNames(t *testing.T) {
	long := strings.Repeat("a", 10<<20) + "z"
	root := t.TempDir()
	t.Run("license", func(t *testing.T) {
		dir := filepath.Join(root, "profiles")
		if err := os.Mkdir(dir, 0755); err != nil {
			t.Fatal(err)
		}
		writeProfileFixture(t, filepath.Join(dir, "license_groups"), "TEST "+long+"\nOTHER MIT\n")
		groups, err := ParseLicenseGroups([]string{root})
		if err != nil || len(groups["TEST"]) != 1 || groups["TEST"][0] != long || len(groups["OTHER"]) != 1 || groups["OTHER"][0] != "MIT" {
			t.Fatalf("license names lost in %d groups: %v", len(groups), err)
		}
	})
	t.Run("repository", func(t *testing.T) {
		file := filepath.Join(root, "repos.conf")
		writeProfileFixture(t, file, "["+long+"]\nlocation = /repo\n")
		repos, err := ReadReposConf(file)
		if err != nil || len(repos) != 1 || repos[0].Name != long || repos[0].Location != "/repo" {
			t.Fatalf("repository name lost in %d entries: %v", len(repos), err)
		}
	})
	t.Run("use", func(t *testing.T) {
		file := filepath.Join(root, "make.conf")
		writeProfileFixture(t, file, "USE=\""+long+"\"\nARCH=\"amd64\"")
		conf, err := ParseMakeConf(file)
		if err != nil || conf["USE"] != long || conf["ARCH"] != "amd64" {
			t.Fatalf("USE flag lost in %d assignments: %v", len(conf), err)
		}
	})
}
