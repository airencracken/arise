package resolve

import (
	"slices"
	"testing"
)

// On the September stage pinentry recorded its installer in the VDB, but
// the shadow dependency of existing account packages came from newer recipes.
func TestDeepUpdateRetainedInstallTools(t *testing.T) {
	for _, tc := range []struct {
		name            string
		dynamic, prefix bool
		bdeps           string
		want            []string
	}{
		{"current", true, false, "auto", []string{"app-eselect/eselect-pinentry-2", "sys-apps/shadow-2"}},
		{"without-build-tools", true, false, "n", []string{"app-eselect/eselect-pinentry-2", "sys-apps/shadow-2"}},
		{"recorded", false, false, "y", []string{"app-eselect/eselect-pinentry-2"}},
		{"prefix", true, true, "auto", []string{"app-eselect/eselect-pinentry-2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := makeGraph()
			parent := pkg(g, "app-crypt/pinentry", "1", "0", "", true, nil)
			parent.EAPI, parent.Available = "8", true
			parent.Idepend = ">=app-eselect/eselect-pinentry-1"
			parent.Rdepend = "acct-group/root"
			group := pkg(g, "acct-group/root", "1", "0", "", true, map[string]bool{"prefix": tc.prefix})
			group.EAPI, group.Available, group.InstalledDepsKnown = "8", true, true
			group.Idepend = "!prefix? ( >=sys-apps/shadow-1 )"
			for _, cp := range []string{"app-eselect/eselect-pinentry", "sys-apps/shadow"} {
				pkg(g, cp, "1", "0", "", true, nil)
				pkg(g, cp, "2", "0", "", false, nil)
			}
			cfg := DefaultResolveConfig()
			cfg.Update, cfg.Deep, cfg.DynamicDeps, cfg.WithBdeps = true, true, tc.dynamic, tc.bdeps
			result, err := Resolve(g, []string{"app-crypt/pinentry"}, cfg)
			if err != nil || !result.Verified {
				t.Fatalf("resolve: %v, %+v", err, result)
			}
			got := collectCPV(result.Install)
			slices.Sort(got)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// Updating an installer, detecting changed metadata, and verifying the
// retained runtime closure answer three different questions.
func TestRetainedInstallToolScope(t *testing.T) {
	for _, tc := range []struct {
		name string
		want []string
	}{
		{"changed-deps", []string{"cat/tool-2", "cat/app-1"}},
		{"ordinary-update", []string{"cat/tool-2"}},
		{"shallow", nil},
		{"other-build-root", nil},
		{"inactive-eapi", nil},
		{"resume", []string{"cat/resumed-1"}},
		{"held", nil},
		{"blocker", nil},
		{"alternate", []string{"cat/tool-2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := makeGraph()
			parent := pkg(g, "cat/app", "1", "0", "", true, nil)
			parent.EAPI, parent.Available, parent.InstalledDepsKnown = "8", true, true
			parent.Idepend = "cat/tool"
			pkg(g, "cat/tool", "1", "0", "", true, nil)
			pkg(g, "cat/tool", "2", "0", "", false, nil)
			cfg := DefaultResolveConfig()
			cfg.Deep, cfg.Update, cfg.WithBdeps = true, true, "n"
			target := "cat/app"
			switch tc.name {
			case "changed-deps":
				cfg.ChangedDeps = true
			case "shallow":
				cfg.Deep = false
			case "other-build-root":
				cfg.InstalledByDomain = map[DependencyDomain]*DepGraph{DomainBROOT: makeGraph()}
			case "inactive-eapi":
				parent.EAPI = "7"
			case "resume":
				// An explicit resume target always reinstalls. Its child stays put.
				cfg.Resume = true
				target = "cat/resumed"
				pkg(g, target, "1", "0", "", false, nil).Rdepend = "cat/app"
			case "held":
				cfg.heldSlots = map[worldSlot]bool{{"cat/app", "0"}: true}
			case "blocker":
				parent.Idepend = "!!cat/tool"
			case "alternate":
				parent.Idepend = "|| ( cat/absent cat/tool )"
			}
			result, err := Resolve(g, []string{target}, cfg)
			if err != nil || !result.Verified || len(result.Uninstall) != 0 || !slices.Equal(collectCPV(result.Install), tc.want) {
				t.Fatalf("want %v, got %+v, err %v", tc.want, result, err)
			}
		})
	}
}

func TestMissingInstallToolDependsOnOperation(t *testing.T) {
	for _, tc := range []struct {
		name          string
		update, merge bool
		want          []string
	}{
		{"deep-inspection", false, false, nil},
		{"deep-update", true, false, []string{"cat/tool-1"}},
		{"fresh-install", false, true, []string{"cat/tool-1", "cat/app-1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := makeGraph()
			parent := pkg(g, "cat/app", "1", "0", "", !tc.merge, nil)
			parent.EAPI, parent.Available, parent.Idepend = "8", true, "cat/tool"
			pkg(g, "cat/tool", "1", "0", "", false, nil)
			cfg := DefaultResolveConfig()
			cfg.Deep, cfg.Update, cfg.WithBdeps = true, tc.update, "n"
			cfg.WorldSet = &WorldSet{Entries: []string{"cat/app"}}
			result, err := Resolve(g, []string{"@world"}, cfg)
			if err != nil || !result.Verified || !slices.Equal(collectCPV(result.Install), tc.want) {
				t.Fatalf("want %v, got %+v, err %v", tc.want, result, err)
			}
		})
	}
}
