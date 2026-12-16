package resolve

import (
	"errors"
	"slices"
	"testing"
)

func TestBlockUpgradePolicy(t *testing.T) {
	for _, tc := range []struct{ name, world, system, expr, want string }{
		{"choice-unreadable", "", "", "|| ( !!<cat/lib-2 cat/absent )", "conflict"},
		{"excluded", "", "", "!!<cat/lib-2", "conflict"},
		{"slot-world", "cat/lib:0", "", "!!cat/lib:0", "conflict"},
		{"system", "", "cat/lib", "!!cat/lib:0", "conflict"},
		{"version-world", "=cat/lib-1", "", "!!<cat/lib-2", "conflict"},
		{"range-world", "<cat/lib-3", "", "!!<cat/lib-2", "cat/lib-2"},
		{"unrelated-slot", "cat/lib:1", "", "!!cat/lib:0", "remove"},
		{"use", "", "", "!!cat/lib[ssl]", "cat/lib-2"},
		{"choice-use", "", "", "|| ( !!cat/lib[ssl] cat/absent )", "cat/lib-2"},
		{"fallback-broken", "", "", "|| ( !!<cat/lib-2 !!<cat/extra-2 )", "cat/extra-2"},
		{"fallback", "", "", "|| ( !!<cat/lib-2 cat/other )", "cat/other-1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := makeGraph()
			for _, v := range []string{"1", "2", "3"} {
				vi := pkg(g, "cat/lib", v, "0", "0", v == "1", map[string]bool{"ssl": v != "2"})
				vi.IUse, vi.EAPI, vi.DependencyMetadataKnown = "ssl", "9", true
				if v == "1" {
					vi.InstalledUseFlags = map[string]bool{"ssl": true}
					vi.InstalledEAPI = "9"
				}
			}
			if tc.name == "fallback-broken" {
				for _, v := range g.Packages["cat/lib"].Versions {
					if !v.Installed {
						v.Rdepend = "cat/missing"
					}
				}
				for _, v := range []string{"1", "2"} {
					extra := pkg(g, "cat/extra", v, "0", "0", v == "1", nil)
					extra.EAPI, extra.DependencyMetadataKnown = "9", true
				}
			}
			pkg(g, "cat/other", "1", "0", "0", false, nil)
			a := pkg(g, "cat/app", "1", "0", "0", false, nil)
			a.EAPI, a.DependencyMetadataKnown, a.Rdepend = "9", true, tc.expr
			cfg := DefaultResolveConfig()
			cfg.Update = true
			if tc.name == "choice-unreadable" {
				cfg.WorldSet = &WorldSet{LoadError: errors.New("unreadable world")}
			}
			if tc.name == "excluded" {
				cfg.Exclude = []string{"=cat/lib-1"}
			}
			if tc.world != "" {
				cfg.WorldSet = &WorldSet{Entries: []string{tc.world}}
			}
			if tc.system != "" {
				cfg.SystemSet = &WorldSet{Entries: []string{tc.system}}
			}
			p, err := Resolve(g, []string{"cat/app"}, cfg)
			if tc.want == "conflict" {
				if err == nil && p.Verified {
					t.Fatalf("violated selection: installs %v, removals %v", collectCPV(p.Install), collectCPV(p.Uninstall))
				}
				return
			}
			if err != nil || !p.Verified {
				t.Fatalf("unexpected conflict: %v %+v", err, p)
			}
			if tc.want == "remove" {
				if len(p.Install) != 1 || !slices.Equal(collectCPV(p.Uninstall), []string{"cat/lib-1"}) {
					t.Fatalf("wrong removal: %v", p)
				}
			} else if len(p.Install) != 2 || len(p.Uninstall) != 0 || !slices.Contains(collectCPV(p.Install), tc.want) {
				t.Fatalf("installed %v, removed %v", collectCPV(p.Install), collectCPV(p.Uninstall))
			}
		})
	}
}
