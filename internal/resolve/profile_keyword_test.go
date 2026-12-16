package resolve

import (
	"testing"

	"github.com/airencracken/arise/internal/portage"
)

func TestPMSKeywordSelection(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, tc := range []struct {
				keywords, accept, want string
			}{
				{"amd64 -*", "", "2"},
				{"-* amd64", "", "2"},
				{"amd64 ~Test_Arch", "", "2"},
				{"Test_Arch", "Test_Arch", "2"},
				{"amd64 -*", "~amd64", "1"},
				{"amd64 ~Test_Arch", "~Test_Arch", "1"},
				{"~amd64 -*", "~amd64", "1"},
				{"-amd64 -*", "*", "1"},
			} {
				g := makeGraph()
				pkgKeywords(g, "cat/pkg", "1", "0", "0", false, nil, "amd64").EAPI = api
				vi := pkgWithMeta(g, "cat/pkg", "2", "0", "0", false, map[string]bool{"forced": false, "masked": true}, "forced !masked", "")
				vi.Keywords, vi.IUse, vi.EAPI, vi.DependencyMetadataKnown = tc.keywords, "forced +masked", api, true
				cfg := DefaultResolveConfig()
				cfg.PortageConfig = &portage.Config{MakeConf: map[string]string{"ARCH": "amd64"}, UseStableForce: []string{"forced"}, UseStableMask: []string{"masked"}}
				if tc.accept != "" {
					cfg.PortageConfig.PackageAcceptKeywordRules = []portage.PackageUseRule{{Atom: "=cat/pkg-2", Flags: []string{tc.accept}}}
				}
				got, err := Resolve(g, []string{"cat/pkg"}, cfg)
				if err != nil || len(got.Install) != 1 || got.Install[0].Atom.Version.Raw != tc.want {
					t.Errorf("keywords=%q accepted=%q want version %s, plan=%v error=%v", tc.keywords, tc.accept, tc.want, got, err)
				}
			}
		})
	}
}

func TestProfileCandidateCache(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		graph := makeGraph()
		base := pkgKeywords(graph, "cat/pkg", "1", "0", "old", true, nil, "~amd64")
		base.Repository = "repo"
		updated := *base
		updated.Subslot, updated.Installed = "new", false
		node := graph.Packages["cat/pkg"]
		r := resolver{graph: graph, portageConfig: &portage.Config{
			MakeConf:                  map[string]string{"ARCH": "amd64"},
			PackageAcceptKeywordRules: []portage.PackageUseRule{{Atom: "cat/pkg:0/new::repo", Flags: []string{"~amd64"}}},
			PackageMask:               []string{"cat/pkg:0/old::repo"},
		}}
		candidates := []*VersionInfo{base, &updated}
		if reverse {
			candidates[0], candidates[1] = candidates[1], candidates[0]
		}
		for _, candidate := range candidates {
			want := candidate.Subslot == "new"
			if got := r.versionKeywordAccepted(node, candidate); got != want {
				t.Errorf("reverse=%t: %s keyword accepted %t", reverse, candidate.Subslot, got)
			}
			if got := r.versionMaskStatus(node, candidate).Masked; got == want {
				t.Errorf("reverse=%t: %s masked %t", reverse, candidate.Subslot, got)
			}
		}
	}
}

func TestProfileActionRestrictions(t *testing.T) {
	g := makeGraph()
	v := pkgKeywords(g, "cat/pkg", "1", "0", "new", false, nil, "amd64")
	v.Repository = "repo"
	r := resolver{graph: g, portageConfig: &portage.Config{
		MakeConf:                   map[string]string{"ARCH": "amd64"},
		PackageUseStableMaskRules:  []portage.PackageUseRule{{Atom: "cat/pkg:0/new::repo", Flags: []string{"mask", "both"}}},
		PackageUseStableForceRules: []portage.PackageUseRule{{Atom: "cat/pkg:0/new::repo", Flags: []string{"force", "both"}}},
	}}
	actions := []PkgAction{{Atom: mustParse("=cat/pkg-1"), Slot: "0", Subslot: "new", Repository: "repo", IUse: "+mask force both"}}
	r.decorateActionsForDisplay(actions)
	a := actions[0]
	if !a.MaskedUseFlags["mask"] || !a.MaskedUseFlags["both"] || !a.ForcedUseFlags["force"] || a.ForcedUseFlags["both"] {
		t.Errorf("wrong selected subslot policy: masks %v forces %v", a.MaskedUseFlags, a.ForcedUseFlags)
	}
}

func TestRepeatedIUSE(t *testing.T) {
	node := makeGraph()
	vi := pkgWithMeta(node, "cat/pkg", "1", "0", "0", false, nil, "symbols", "")
	vi.IUse, vi.Keywords, vi.EAPI, vi.DependencyMetadataKnown = "symbols +symbols", "amd64", "8", true
	cfg := DefaultResolveConfig()
	cfg.PortageConfig = &portage.Config{MakeConf: map[string]string{"ARCH": "amd64"}}
	if _, err := Resolve(node, []string{"cat/pkg"}, cfg); err != nil {
		t.Fatal(err)
	}
	vi.UseFlags = map[string]bool{"symbols": false}
	if _, err := Resolve(node, []string{"cat/pkg"}, cfg); err == nil {
		t.Fatal("explicit USE state lost")
	}
}
