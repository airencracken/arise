package portage

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPMSProfileUSE(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			config, base, leaf := profileInspectionFixture(t)
			for _, p := range []string{base, leaf} {
				writeProfileFixture(t, filepath.Join(p, "eapi"), eapi+"\n")
			}
			writeProfileFixture(t, filepath.Join(base, "make.defaults"), "ARCH=\"amd64\"\nUSE=\"restore unmask\"\n")
			writeProfileFixture(t, filepath.Join(base, "use.mask"), "restore\n")
			writeProfileFixture(t, filepath.Join(base, "use.force"), "release\n")
			writeProfileFixture(t, filepath.Join(base, "package.use.mask"), "cat/pkg unmask\n")
			writeProfileFixture(t, filepath.Join(base, "package.use.stable.force"), "cat/pkg parent\n")
			writeProfileFixture(t, filepath.Join(leaf, "use.mask"), "-unmask\n")
			writeProfileFixture(t, filepath.Join(leaf, "use.force"), "-parent\n")
			writeProfileFixture(t, filepath.Join(leaf, "package.use.force"), "cat/pkg -release both\n")
			writeProfileFixture(t, filepath.Join(leaf, "package.use.mask"), "cat/pkg -restore both\n")
			writeProfileFixture(t, filepath.Join(leaf, "use.stable.mask"), "stablemask\n")
			writeProfileFixture(t, filepath.Join(leaf, "use.stable"), "special\nnormal\n")
			writeProfileFixture(t, filepath.Join(leaf, "package.use"), "cat/pkg -normal -tie stablemask override\n")
			writeProfileFixture(t, filepath.Join(leaf, "package.use.stable"), "cat/pkg tie\n")
			writeProfileFixture(t, filepath.Join(config, "make.conf"), "USE=\"-override\"\n")
			cfg, err := LoadEffectiveConfig(config)
			if err != nil {
				t.Fatal(err)
			}
			idx := cfg.NewUseIndex()
			for _, stable := range []bool{true, false} {
				got := cfg.EffectiveUseForStability("cat/pkg-1", "0", "gentoo", stable)
				indexed := map[string]bool{}
				idx.Apply("cat/pkg", "cat/pkg-1", "0", "gentoo", stable, func(f string, v bool) { indexed[f] = v })
				if !maps.Equal(indexed, got) {
					t.Fatalf("indexed %v, direct %v", indexed, got)
				}
				for flag, want := range map[string]bool{"restore": true, "unmask": true, "release": false, "parent": false, "both": false, "stablemask": !stable, "special": stable && eapi == "9", "normal": false, "tie": stable && eapi == "9", "override": false} {
					if got[flag] != want {
						t.Errorf("stable=%v %s want %v in %v", stable, flag, want, got)
					}
				}
				if cfg.UseMaskedFor("cat/pkg-1", "0", "gentoo", "unmask", stable) || cfg.UseForcedFor("cat/pkg-1", "0", "gentoo", "parent", stable) {
					t.Error("removed policy still constrains resolver")
				}
			}
		})
	}
}

func TestPMSProfileOrder(t *testing.T) {
	config, base, leaf := profileInspectionFixture(t)
	root := filepath.Dir(base)
	left, right := filepath.Join(root, "left"), filepath.Join(root, "right")
	for _, p := range []string{left, right} {
		if err := os.Mkdir(p, 0755); err != nil {
			t.Fatal(err)
		}
		writeProfileFixture(t, filepath.Join(p, "parent"), "gentoo:base\n")
	}
	for _, policy := range []string{"package.mask", "package.unmask"} {
		writeProfileFixture(t, filepath.Join(base, policy), "# shared parent\ncat/pkg\n")
		writeProfileFixture(t, filepath.Join(left, policy), "-cat/pkg\n")
	}
	writeProfileFixture(t, filepath.Join(base, "packages"), "*cat/pkg\n")
	writeProfileFixture(t, filepath.Join(left, "packages"), "-*cat/pkg\n")
	writeProfileFixture(t, filepath.Join(base, "use.force"), "example\n")
	writeProfileFixture(t, filepath.Join(left, "use.force"), "-example\n")
	writeProfileFixture(t, filepath.Join(leaf, "parent"), "../left\n../right\n")
	writeProfileFixture(t, filepath.Join(base, "make.defaults"), "USE=\"shared\"\n")
	writeProfileFixture(t, filepath.Join(left, "make.defaults"), "USE=\"-shared\"\n")
	cfg, err := LoadEffectiveConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.PackageMask, []string{"cat/pkg"}) || !slices.Equal(cfg.PackageUnmask, []string{"cat/pkg"}) || len(cfg.PackageMaskRules) != 1 || cfg.PackageMaskRules[0].Atom != "cat/pkg" {
		t.Errorf("repeated parent masks=%v unmasks=%v rules=%v", cfg.PackageMask, cfg.PackageUnmask, cfg.PackageMaskRules)
	}
	if !slices.Equal(cfg.ProfileParents, []string{base, left, base, right}) || !slices.Contains(cfg.SystemSet, "cat/pkg") || !cfg.EffectiveUseFor("cat/pkg-1", "0", "gentoo")["example"] {
		t.Fatalf("parents=%v system=%v forced=%v", cfg.ProfileParents, cfg.SystemSet, cfg.UseForce)
	}
	report, err := InspectProfile(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Layers) != 5 || reportDefault(t, report, "USE").Value != "shared" || !slices.Equal(reportPolicy(t, report, "use.force").Values, []string{"example"}) || !slices.Equal(reportPolicy(t, report, "packages").Values, []string{"cat/pkg"}) {
		t.Errorf("missing shared parent contributions: %+v", report)
	}
	diff, err := CompareProfiles(t.Context(), config, "active", "gentoo:base")
	if err != nil || len(diff.Before.Layers) != 5 || len(diff.Defaults) != 0 || len(diff.Policies) != 0 {
		t.Errorf("diff: %+v %v", diff, err)
	}

}

func TestPMSStableKeywords(t *testing.T) {
	for _, tt := range []struct {
		keywords, global, rule string
		want                   bool
	}{
		{"amd64 ~arm", "", "", true}, {"~amd64", "", "", false}, {"amd64", "~amd64", "", false},
		{"amd64 ~arm", "", "~arm", false}, {"amd64", "", "~*", false}, {"amd64", "", "**", false},
		{"amd64", "~amd64", "-~amd64", true}, {"amd64", "", "implicit", false},
		{"-amd64 arm", "arm", "", true}, {"amd64 arm", "", "~arm", false}, {"amd64", "", "-* arm", false},
	} {
		cfg := Config{ACCEPT_KEYWORDS: splitShWords(tt.global)}
		if tt.rule != "" {
			rule := PackageUseRule{Atom: "=cat/pkg-1:0::gentoo"}
			if tt.rule != "implicit" {
				rule.Flags = splitShWords(tt.rule)
			}
			cfg.PackageAcceptKeywordRules = []PackageUseRule{rule}
		}
		if got := cfg.StableKeywordFor("cat/pkg-1", "0", "gentoo", tt.keywords, "amd64"); got != tt.want {
			t.Errorf("%+v: got %v", tt, got)
		}
		if tt.global == "" && !cfg.StableKeywordFor("cat/pkg-2", "0", "gentoo", "amd64", "amd64") {
			t.Error("version-specific policy leaked")
		}
	}
}

func TestPMSProfileEAPI(t *testing.T) {
	config, base, leaf := profileInspectionFixture(t)
	writeProfileFixture(t, filepath.Join(base, "eapi"), "9\n")
	writeProfileFixture(t, filepath.Join(base, "use.stable"), "inherited\n")
	policy := filepath.Join(leaf, "package.use.stable")
	if err := os.MkdirAll(filepath.Join(policy, "subdir"), 0755); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"10-first": "cat/pkg -new", "20-second": "cat/pkg new", ".ignored": "cat/pkg -new", "subdir/file": "cat/pkg -new"} {
		writeProfileFixture(t, filepath.Join(policy, name), value+"\n")
	}
	writeProfileFixture(t, filepath.Join(leaf, "use.stable.force"), "forced\n")
	top := filepath.Join(filepath.Dir(base), "eapi")
	check := func(enabled bool) {
		t.Helper()
		cfg, err := LoadEffectiveConfigWithEnvironment(config, nil)
		if err != nil {
			t.Fatal(err)
		}
		got := cfg.EffectiveUseForStability("cat/pkg-1", "0", "gentoo", true)
		if !got["inherited"] || got["new"] != enabled || got["forced"] != enabled {
			t.Errorf("expected leaf defaults enabled=%v, got %v", enabled, got)
		}
	}
	check(false)
	writeProfileFixture(t, top, "8\n")
	check(false)
	writeProfileFixture(t, top, "9\n")
	check(true)
	report, err := InspectProfile(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	rules := reportPolicy(t, report, "package.use.stable")
	if !slices.Equal(rules.Values, []string{"cat/pkg -new", "cat/pkg new"}) || len(rules.Contributions) != 2 || filepath.Base(rules.Contributions[0].Source.Path) != "10-first" || len(report.Unsupported) != 0 {
		t.Fatalf("stable policy evidence %+v unsupported %v", rules, report.Unsupported)
	}
	diff, err := CompareProfiles(t.Context(), config, "gentoo:base", "active")
	if err != nil || len(diff.Policies) != 2 || diff.Policies[1].Name != "package.use.stable" {
		t.Fatalf("stable diff %+v %v", diff, err)
	}
	if err := os.Symlink(top, filepath.Join(policy, "invalid")); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadEffectiveConfig(config); err == nil {
		t.Fatal("accepted malformed stable rule via symlink")
	}
	writeProfileFixture(t, filepath.Join(leaf, "eapi"), "8\n")
	writeProfileFixture(t, filepath.Join(base, "eapi"), "10\n")
	if _, err := LoadEffectiveConfig(config); err == nil {
		t.Fatal("accepted unsupported ancestor EAPI")
	}
}

func TestPMSProfilePrecedence(t *testing.T) {
	config, base, leaf := profileInspectionFixture(t)
	writeProfileFixture(t, filepath.Join(base, "eapi"), "9\n")
	writeProfileFixture(t, filepath.Join(leaf, "eapi"), "9\n")
	writeProfileFixture(t, filepath.Join(base, "package.use.stable"), "cat/pkg older user local command\n")
	writeProfileFixture(t, filepath.Join(leaf, "use.stable"), "-older\n")
	writeProfileFixture(t, filepath.Join(config, "make.conf"), "USE=\"-user -local\"\n")
	writeProfileFixture(t, filepath.Join(config, "package.use"), "cat/pkg local command\n")
	cfg, err := LoadEffectiveConfigWithEnvironment(config, []string{"USE=-command"})
	if err != nil {
		t.Fatal(err)
	}
	got := cfg.EffectiveUseForStability("cat/pkg-1", "0", "gentoo", true)
	if got["older"] || got["user"] || !got["local"] || got["command"] {
		t.Fatal(got)
	}
}

func TestPMSProfileExpansionBound(t *testing.T) {
	config, base, leaf := profileInspectionFixture(t)
	previous := base
	for _, name := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k", "l"} {
		dir := filepath.Join(filepath.Dir(base), name)
		if err := os.Mkdir(dir, 0755); err != nil {
			t.Fatal(err)
		}
		parent := "../" + filepath.Base(previous) + "\n"
		writeProfileFixture(t, filepath.Join(dir, "parent"), parent+parent)
		previous = dir
	}
	writeProfileFixture(t, filepath.Join(leaf, "parent"), "../l\n")
	if _, err := LoadEffectiveConfig(config); err == nil || !strings.Contains(err.Error(), "4096") {
		t.Fatalf("unbounded profile expansion: %v", err)
	}
	if _, err := InspectProfile(t.Context(), config); err == nil || !strings.Contains(err.Error(), "4096") {
		t.Fatalf("unbounded profile inspection: %v", err)
	}
}

func TestInvalidStableProfileRule(t *testing.T) {
	for _, tc := range []struct{ file, value string }{
		{"use.stable", "flag another"}, {"use.stable", "--flag"}, {"package.use.stable", "cat/pkg"}, {"package.use.stable", "bad!atom flag"}, {"package.use.stable", "cat/pkg -bad?"},
	} {
		config, _, leaf := profileInspectionFixture(t)
		writeProfileFixture(t, filepath.Join(leaf, "eapi"), "9\n")
		writeProfileFixture(t, filepath.Join(leaf, tc.file), "# policy\n"+tc.value+"\n")
		if _, err := LoadEffectiveConfig(config); err == nil || !strings.Contains(err.Error(), tc.file+":2") {
			t.Errorf("rule %q: %v", tc.value, err)
		}
	}
}

func TestPMSRepoNames(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "profiles"), 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"_test-2026-local", "gentoo", "base-", "-repo", "repo-1_rc-r2", "one\ntwo", "", "foo.bar", "repo+", " repo"} {
		writeProfileFixture(t, filepath.Join(root, "profiles", "repo_name"), name+"\n")
		valid := name == "_test-2026-local" || name == "gentoo" || name == "base-"
		if err := ValidateRepositoryProfiles(root); (err == nil) != valid {
			t.Errorf("repo_name %q: %v", name, err)
		}
	}
}

func TestPMSProfileRestrictionConflicts(t *testing.T) {
	for _, level := range []string{"7", "8", "9"} {
		t.Run(level, func(t *testing.T) {
			config, base, leaf := profileInspectionFixture(t)
			for _, p := range []string{base, leaf} {
				writeProfileFixture(t, filepath.Join(p, "eapi"), level+"\n")
			}
			for _, kind := range []string{"mask", "force"} {
				for _, stable := range []string{"", "stable."} {
					f := "use." + stable + kind
					prefix := strings.ReplaceAll(f, ".", "_") + "_"
					writeProfileFixture(t, filepath.Join(base, f), prefix+"global\n-"+prefix+"global\n"+prefix+"inherited\n")
					writeProfileFixture(t, filepath.Join(leaf, f), "-"+prefix+"inherited\n")
					writeProfileFixture(t, filepath.Join(leaf, "package."+f), "cat/pkg "+prefix+"line -"+prefix+"line "+prefix+"ordered\ncat/pkg -"+prefix+"ordered\n")
				}
			}
			cfg, err := LoadEffectiveConfig(config)
			if err != nil {
				t.Fatal(err)
			}
			for _, stable := range []bool{true, false} {
				got := cfg.EffectiveUseForStability("cat/pkg-1", "0", "gentoo", stable)
				for _, extra := range []string{"", "stable_"} {
					for _, suffix := range []string{"global", "inherited", "line", "ordered"} {
						want := (stable || extra == "") && (suffix == "global" || suffix == "line")
						m := "use_" + extra + "mask_" + suffix
						f := "use_" + extra + "force_" + suffix
						if cfg.UseMaskedFor("cat/pkg-1", "0", "gentoo", m, stable) != want || got[f] != want {
							t.Errorf("stable=%t: %s and %s should apply=%t", stable, m, f, want)
						}
					}
				}
			}
		})
	}
}

func TestPMSPolicyVersionComponents(t *testing.T) {
	for q, want := range map[string]bool{"~cat/tool-01.2:1/1": true, "=cat/tool-01.2*": true, "=cat/tool-1.20*": false, "cat/tool:1/2": false} {
		if got := PackageAtomMatches(q, "cat/tool-1.2-r3", "1", "gentoo"); got != want {
			t.Errorf("%s: got %v, want %v", q, got, want)
		}
	}
}

func TestPMSKeywordVersionComponents(t *testing.T) {
	for _, q := range []string{"~cat/tool-01.2:1/1", "=cat/tool-01.2*"} {
		cfg := Config{PackageAcceptKeywordRules: []PackageUseRule{{Atom: q, Flags: []string{"~amd64"}}}}
		visible := cfg.VisibilityFilter("amd64")
		for cpv, want := range map[string]bool{"cat/tool-1.2-r3": true, "cat/tool-1.20": false} {
			if got := cfg.KeywordAcceptedFor(cpv, "1", "gentoo", "~amd64", "amd64"); got != want {
				t.Errorf("direct %s %s=%t", q, cpv, got)
			}
			if got := visible("cat/tool", cpv, "1", "gentoo", "~amd64"); got != want {
				t.Errorf("indexed %s %s=%t", q, cpv, got)
			}
			if got := cfg.StableKeywordFor(cpv, "1", "gentoo", "amd64", "amd64"); got == want {
				t.Errorf("stable restrictions %s %s=%t", q, cpv, got)
			}
		}
	}
}
