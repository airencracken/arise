package resolve

import (
	"testing"

	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/portage"
)

// A same-slot downgrade must enter the replacement lifecycle (PMS 9.2).
// The executor uses the action kind to decide whether to retire the old VDB.
func TestPMSDowngradePlan(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, kind := range []string{"source", "binary", "nodeps", "forced", "empty-tree", "parallel-slot"} {
				g := makeGraph()
				oldSlot := "0"
				if kind == "parallel-slot" {
					oldSlot = "1"
				}
				old := pkg(g, "app-misc/demo", "2-r2", oldSlot, oldSlot, true, nil)
				old.EAPI, old.InstalledEAPI = api, api
				pkg(g, "app-misc/demo", "1-r1", "0", "0", false, nil).EAPI = api
				cfg := DefaultResolveConfig()
				cfg.NoDeps = kind == "nodeps" || kind == "parallel-slot"
				cfg.Reinstall = kind == "forced"
				cfg.EmptyTree = kind == "empty-tree"
				if kind == "binary" {
					cfg.UsePkgOnly, cfg.SignedBinaryHooks, cfg.BinpkgDir = true, true, t.TempDir()
					cfg.RemoteBinpkgs = []*binpkg.BinPkgInfo{{Category: "app-misc", Package: "demo", Version: "1-r1", Slot: "0", EAPI: api, DefinedPhases: "pretend setup preinst postinst prerm postrm", PhaseEnvABI: portage.PhaseEnvironmentABI, Path: "demo-1-r1-1.gpkg.tar"}}
				}
				result, err := Resolve(g, []string{"=app-misc/demo-1-r1"}, cfg)
				if err != nil || len(result.Install) != 1 || len(result.Uninstall) != 0 || !cfg.NoDeps && !result.Verified {
					t.Fatalf("%s: plan %v: %v", kind, result, err)
				}
				got := result.Install[0]
				want, version := "update", "2-r2"
				if oldSlot != "0" {
					want, version = "install", ""
				}
				if got.NewSlot != (kind == "parallel-slot") {
					t.Errorf("%s: new slot = %t", kind, got.NewSlot)
				}
				if got.Action != want || got.InstalledVersion != version || got.Atom.CPV() != "app-misc/demo-1-r1" || (got.MergeType == "binary") != (kind == "binary") {
					t.Errorf("%s: %s %s [%s] via %s, want %s [%s]", kind, got.Action, got.Atom.CPV(), got.InstalledVersion, got.MergeType, want, version)
				}
			}
		})
	}
}

func TestPMSReplacementDomain(t *testing.T) {
	g := makeGraph()
	pkg(g, "app-misc/demo", "4", "0", "0", true, nil)
	next := pkg(g, "app-misc/demo", "1", "0", "0", false, nil)
	sdk := makeGraph()
	pkg(sdk, "app-misc/demo", "2", "0", "0", true, nil)
	r := &resolver{graph: g, config: DefaultResolveConfig()}
	r.config.InstalledByDomain = map[DependencyDomain]*DepGraph{DomainSYSROOT: sdk, DomainBROOT: makeGraph()}
	for domain, want := range map[DependencyDomain]string{DomainROOT: "4", DomainSYSROOT: "2", DomainBROOT: ""} {
		actions := []PkgAction{{Atom: bestVersionAtom(g.Packages["app-misc/demo"].Atom, next), Slot: "0", Domain: domain, Action: "install"}}
		if domain == DomainBROOT {
			actions[0].Action = "update"
		}
		r.enrichInstalledActionContext(actions)
		a := actions[0]
		if a.NewSlot || a.InstalledVersion != want || want != "" && a.Action != "update" || want == "" && a.Action != "install" {
			t.Errorf("%s got %s [%s], want predecessor %q", domain, a.Action, a.InstalledVersion, want)
		}
	}
}

func TestPMSSourceSelection(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			g := makeGraph()
			v := pkg(g, "app-misc/example", "1", "0", "2", false, map[string]bool{"ssl": true})
			v.Repository, v.RepositoryPath = "test", t.TempDir()
			v.EAPI, v.IUse, v.Properties, v.Restrict, v.SrcURI = api, "+ssl", "interactive live", "test", "https://example.org/src.tar"
			v.DependencyMetadataKnown = true
			for _, noDeps := range []bool{false, true} {
				cfg := DefaultResolveConfig()
				cfg.NoDeps = noDeps
				result, err := Resolve(g, []string{"=app-misc/example-1"}, cfg)
				if err != nil || len(result.Install) != 1 {
					t.Fatalf("nodeps=%v: %v %v", noDeps, result, err)
				}
				a := result.Install[0]
				if a.RepositoryPath != v.RepositoryPath || a.Repository != v.Repository || a.EAPI != api || a.Properties != v.Properties || a.Restrict != v.Restrict || a.SrcURI != v.SrcURI || a.IUse != v.IUse || !a.UseFlags["ssl"] {
					t.Errorf("nodeps=%v: lost selected metadata: %+v", noDeps, a)
				}
			}
		})
	}
}
