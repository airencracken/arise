package portage

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPMSProfileLists(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			config, base, leaf := profileInspectionFixture(t)
			for _, p := range []string{base, leaf} {
				writeProfileFixture(t, filepath.Join(p, "eapi"), api+"\n")
			}
			writeProfileFixture(t, filepath.Join(leaf, "parent"), "# repeated parent\n../base\n\n../base\n")
			writeProfileFixture(t, filepath.Join(base, "packages"), "*cat/sys\n*cat/gone\ncat/legacy\n")
			writeProfileFixture(t, filepath.Join(leaf, "packages"), "-*cat/gone\n-cat/sys\n*cat/added\n")
			writeProfileFixture(t, filepath.Join(base, "package.mask"), "# parent\ncat/gone\ncat/keep\n=cat/pkg-1\n=cat/pkg-10\n")
			dir := filepath.Join(leaf, "package.mask")
			if err := os.MkdirAll(filepath.Join(dir, "sub"), 0755); err != nil {
				t.Fatal(err)
			}
			for name, body := range map[string]string{
				"Z":       "# discarded\ncat/gone\n\n-=cat/pkg-1\n",
				"a":       "-cat/gone\n# restored\n=cat/pkg-1\n",
				".hidden": "-cat/keep\n", "sub/extra": "cat/ignored\n",
			} {
				writeProfileFixture(t, filepath.Join(dir, name), body)
			}
			cfg, err := LoadEffectiveConfigWithEnvironment(config, nil)
			if err != nil {
				t.Fatal(err)
			}
			report, err := InspectProfile(t.Context(), config)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(cfg.SystemSet, []string{"cat/sys", "cat/added"}) || !slices.Equal(cfg.SystemSet, reportPolicy(t, report, "packages").Values) {
				t.Fatalf("system set %v", cfg.SystemSet)
			}
			want := []string{"cat/keep", "=cat/pkg-10", "cat/keep", "=cat/pkg-10", "=cat/pkg-1"}
			policy := reportPolicy(t, report, "package.mask")
			if !slices.Equal(cfg.PackageMask, want) || !slices.Equal(maskAtoms(cfg.PackageMaskRules), want) || !slices.Equal(policy.Values, want) {
				t.Errorf("want %v; configured %v, reasons %v, report %v", want, cfg.PackageMask, maskAtoms(cfg.PackageMaskRules), policy.Values)
			}
			if len(policy.Contributions) != 12 || policy.Contributions[11].Source.Line != 3 || policy.Contributions[11].Source.Path != filepath.Join(dir, "a") {
				t.Errorf("wrong provenance: %v", policy.Contributions)
			}
			status := cfg.PackageMaskStatus("cat/pkg-1", "0", "gentoo")
			if !status.Masked || status.Source != filepath.Join(dir, "a") || status.Reason != "restored" || cfg.PackageMaskStatus("cat/gone-1", "0", "gentoo").Masked {
				t.Errorf("mask status %v", status)
			}
		})
	}
}

func TestPMSUnselectedProfile(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			config, base, _ := profileInspectionFixture(t)
			if err := os.Remove(filepath.Join(config, "make.profile")); err != nil {
				t.Fatal(err)
			}
			profiles := filepath.Dir(base)
			writeProfileFixture(t, filepath.Join(profiles, "eapi"), api+"\n")
			writeProfileFixture(t, filepath.Join(profiles, "license_groups"), "FREE MIT BSD\n")
			writeProfileFixture(t, filepath.Join(base, "package.mask"), "cat/unselected\n")
			writeProfileFixture(t, filepath.Join(profiles, "package.mask"), "# from repo\ncat/masked\ncat/removed\ncat/exempt\n")
			writeProfileFixture(t, filepath.Join(config, "package.mask"), "-cat/removed\ncat/local\n")
			writeProfileFixture(t, filepath.Join(config, "package.unmask"), "cat/exempt\n")
			cfg, err := LoadEffectiveConfigWithEnvironment(config, nil)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.ProfilePath != "" || !slices.Equal(cfg.LicenseGroups["FREE"], []string{"MIT", "BSD"}) {
				t.Errorf("profile %q, groups %v", cfg.ProfilePath, cfg.LicenseGroups)
			}
			for name, want := range map[string]bool{"masked": true, "removed": false, "exempt": false, "local": true, "unselected": false} {
				got := cfg.PackageMaskStatus("cat/"+name+"-1", "0", "gentoo")
				if got.Masked != want || name == "masked" && got.Reason != "from repo" {
					t.Errorf("%s: %+v", name, got)
				}
			}
			writeProfileFixture(t, filepath.Join(profiles, "eapi"), "1000\n")
			if _, err := LoadEffectiveConfigWithEnvironment(config, nil); err == nil || !strings.Contains(err.Error(), "unsupported profile EAPI") {
				t.Errorf("unknown top-level EAPI: %v", err)
			}
		})
	}
}

func BenchmarkProfileMaskLists(b *testing.B) {
	var rules []PackageMaskRule
	for i := 0; i < 6000; i++ {
		rules = append(rules, PackageMaskRule{Atom: fmt.Sprintf("cat/pkg%d", i)})
	}
	for i := 0; i < 6000; i += 3 {
		rules = append(rules, PackageMaskRule{Atom: "-" + rules[i].Atom})
	}
	for b.Loop() {
		if len(applyPackageMaskRuleChanges(nil, rules)) != 4000 {
			b.Fatal("incorrect survivors")
		}
	}
}

func TestPMSMaskExplanation(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			config, base, leaf := profileInspectionFixture(t)
			writeProfileFixture(t, filepath.Join(base, "eapi"), api+"\n")
			writeProfileFixture(t, filepath.Join(leaf, "eapi"), api+"\n")
			writeProfileFixture(t, filepath.Join(base, "package.mask"), "# broad\ncat/pkg\n")
			path := filepath.Join(leaf, "package.mask")
			writeProfileFixture(t, path, "# specific\n=cat/pkg-2\n")
			cfg, err := LoadEffectiveConfigWithEnvironment(config, nil)
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.PackageMaskStatus("cat/pkg-2", "0", "gentoo"); !got.Masked || got.Atom != "=cat/pkg-2" || got.Reason != "specific" || got.Source != path {
				t.Errorf("specific explanation lost: %+v", got)
			}
			if got := cfg.PackageMaskStatus("cat/pkg-1", "0", "gentoo"); !got.Masked || got.Reason != "broad" {
				t.Errorf("broad explanation lost: %+v", got)
			}
			cfg.PackageUnmask = []string{"cat/pkg", "=cat/pkg-2"}
			if got := cfg.PackageMaskStatus("cat/pkg-2", "0", "gentoo"); got.Masked || got.Atom != "=cat/pkg-2" || got.Source != "package.unmask" {
				t.Errorf("user exception: %+v", got)
			}
		})
	}
}

// A removal applies to earlier copies only, including across a layer boundary.
// Exhaust all short sequences and all possible splits between two layers.
func TestProfileListComposition(t *testing.T) {
	lines := []string{"cat/a", "cat/b", "-cat/a", "-cat/b"}
	for n := 0; n < 4096; n++ {
		var rules, want []PackageMaskRule
		for i, k := 0, n; i < 6; i, k = i+1, k/4 {
			entry := PackageMaskRule{Atom: lines[k%4], Source: fmt.Sprint(i)}
			rules = append(rules, entry)
			if key, remove := strings.CutPrefix(entry.Atom, "-"); remove {
				want = slices.DeleteFunc(want, func(r PackageMaskRule) bool { return r.Atom == key })
			} else {
				want = append(want, entry)
			}
		}
		for split := 0; split <= len(rules); split++ {
			first := applyPackageMaskRuleChanges(nil, rules[:split])
			got := applyPackageMaskRuleChanges(first, rules[split:])
			if !slices.Equal(got, want) {
				t.Fatalf("split %d in %v: got %v, want %v", split, rules, got, want)
			}
		}
	}
}

func TestPMSPackageRuleRemoval(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			config, base, leaf := profileInspectionFixture(t)
			middle := filepath.Join(filepath.Dir(base), "middle")
			if err := os.Mkdir(middle, 0755); err != nil {
				t.Fatal(err)
			}
			for _, dir := range []string{base, middle, leaf} {
				writeProfileFixture(t, filepath.Join(dir, "eapi"), api+"\n")
			}
			writeProfileFixture(t, filepath.Join(leaf, "parent"), "../base\n../middle\n../base\n")
			writeProfileFixture(t, filepath.Join(base, "package.use"), "cat/pkg x\ncat/pkg y\ncat/pkg  z\n")
			writeProfileFixture(t, filepath.Join(middle, "package.use"), "-cat/pkg x\ncat/pkg -x\n")
			writeProfileFixture(t, filepath.Join(leaf, "package.use"), "-cat/pkg y\n-cat/pkg z\n")
			check := func(t *testing.T, wantX bool) {
				t.Helper()
				cfg, err := LoadEffectiveConfigWithEnvironment(config, nil)
				if err != nil {
					t.Fatal(err)
				}
				flags := cfg.EffectiveUseForStability("cat/pkg-1", "0", "gentoo", false)
				if flags["x"] != wantX || flags["y"] || !flags["z"] {
					t.Fatalf("want x=%t, y disabled and z enabled, got %v", wantX, flags)
				}
			}
			check(t, true)
			report, err := InspectProfile(t.Context(), config)
			if err != nil {
				t.Fatal(err)
			}
			rules := reportPolicy(t, report, "package.use")
			want := []string{"cat/pkg  z", "cat/pkg -x", "cat/pkg x", "cat/pkg  z"}
			if !slices.Equal(rules.Values, want) || len(rules.Contributions) != 10 {
				t.Fatalf("effective rules or original sources lost: %+v", rules)
			}
			local := filepath.Join(config, "profile")
			if err := os.Mkdir(local, 0755); err != nil {
				t.Fatal(err)
			}
			writeProfileFixture(t, filepath.Join(local, "package.use"), "-cat/pkg x\n")
			check(t, false)
		})
	}
}
