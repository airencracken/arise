package resolve

import (
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/binpkg"
)

func TestBinaryDependencyDrift(t *testing.T) {
	for _, scenario := range []string{"fallback", "only", "older", "conditional"} {
		t.Run(scenario, func(t *testing.T) {
			g := makeGraph()
			demo := pkg(g, "app-misc/demo", "1", "0", "0", false, nil)
			demo.Rdepend = "dev-libs/new"
			pkg(g, "dev-libs/new", "1", "0", "0", true, nil)
			cfg := DefaultResolveConfig()
			cfg.UsePkg, cfg.UsePkgOnly, cfg.BinpkgDir = true, scenario != "fallback", t.TempDir()
			bad := &binpkg.BinPkgInfo{EAPI: "8", Category: "app-misc", Package: "demo", Version: "1", Slot: "0", Path: "bad", BuildID: "9", RuntimeDeps: binpkg.RuntimeDependencies{RDepend: "dev-libs/old"}}
			cfg.RemoteBinpkgs = []*binpkg.BinPkgInfo{bad}
			if scenario == "older" {
				good := *bad
				good.BuildID, good.Path, good.RuntimeDeps.RDepend = "8", "good", " dev-libs/new "
				cfg.RemoteBinpkgs = append(cfg.RemoteBinpkgs, &good)
			}
			if scenario == "conditional" {
				demo.Rdepend = "foo? ( dev-libs/new )"
				demo.IUse = "foo"
				bad.RuntimeDeps.RDepend = demo.Rdepend
				bad.Use = "foo"
			}
			result, err := Resolve(g, []string{"app-misc/demo"}, cfg)
			if scenario == "only" || scenario == "conditional" {
				if err == nil || !strings.Contains(err.Error(), "dependenc") {
					t.Fatalf("unsafe dependencies accepted: %v", err)
				}
				return
			}
			if err != nil || !result.Verified || len(result.Install) != 1 {
				t.Fatalf("plan: %v %v", err, result)
			}
			if scenario == "older" && (result.Install[0].BinaryPath != "good" || result.Install[0].BinaryMetadataSHA256 != cfg.RemoteBinpkgs[1].SelectionSHA256()) || scenario == "fallback" && result.Install[0].MergeType != "source" {
				t.Fatalf("wrong build: %+v", result.Install)
			}
		})
	}
}

func TestBinaryOnlyCompleteGraphRepairs(t *testing.T) {
	for _, tc := range []struct {
		name, binding, version string
	}{
		{"retained", "<dev-libs/provider-2", "2"},
		{"slot upgrade", "dev-libs/provider:0/1=", "2"},
		{"slot rebuild", "dev-libs/provider:0/1=", "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			build := func() *DepGraph {
				g := makeGraph()
				pkg(g, "dev-libs/provider", "1", "0", "1", true, nil)
				pkg(g, "dev-libs/provider", "2", "0", "2", false, nil)
				consumer := pkg(g, "app-misc/consumer", "1", "0", "0", true, nil)
				// This archive repair has no removal hooks requiring the old binding.
				consumer.InstalledNoRemovalHooks = true
				consumer.InstalledRdepend, consumer.DependencyMetadataKnown, consumer.InstalledEAPI = tc.binding, true, "8"
				pkg(g, "app-misc/consumer", tc.version, "0", "0", false, nil).Rdepend = ">=dev-libs/provider-2"
				return g
			}
			cfg := DefaultResolveConfig()
			cfg.Update, cfg.CompleteGraph, cfg.UsePkgOnly, cfg.BinpkgDir = true, true, true, t.TempDir()
			cfg.RemoteBinpkgs = []*binpkg.BinPkgInfo{
				{EAPI: "8", Category: "dev-libs", Package: "provider", Version: "2", Slot: "0", Subslot: "2", Path: "provider"},
			}
			targets := []string{"dev-libs/provider"}
			result, err := Resolve(build(), targets, cfg)
			if err != nil || result.Verified || !strings.Contains(strings.Join(result.Conflicts, " "), "binary-only") {
				t.Fatalf("expected missing consumer binary to block the plan: %v %+v", err, result)
			}
			replacement := &binpkg.BinPkgInfo{
				EAPI: "8", Category: "app-misc", Package: "consumer", Version: tc.version, Slot: "0", Path: "remote",
				RuntimeDeps: binpkg.RuntimeDependencies{RDepend: ">=dev-libs/provider-2"},
			}
			cfg.RemoteBinpkgs = append(cfg.RemoteBinpkgs, replacement)
			result, err = Resolve(build(), targets, cfg)
			if tc.version == "1" {
				if err != nil || result.Verified || !strings.Contains(strings.Join(result.Conflicts, " "), "subslot binding") {
					t.Fatalf("same-version archive does not establish a fresh build: %v %+v", err, result)
				}
				return
			}
			if err != nil || !result.Verified || len(result.Install) != 2 {
				t.Fatalf("complete graph with binaries: %v %+v", err, result)
			}
			got := result.Install[1]
			if got.MergeType != "binary" || !got.RemoteBinary || got.BinaryPath != "remote" || got.BinaryMetadataSHA256 != replacement.SelectionSHA256() {
				t.Fatalf("repair lost binary identity: %+v", got)
			}
		})
	}
}

// A prebuilt package does not need its original build tools installed.
// Their recorded requirements must still be valid dependency data.
func TestPMSBinaryAtomGrammar(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			g := makeGraph()
			node := g.AddPackage("app/client")
			r := &resolver{graph: g, toInstall: make(map[string]*PkgAction), baseUseCache: make(map[string]map[string]bool), useOverrides: make(map[string]map[string]bool)}
			for _, tc := range []struct {
				expr  string
				valid bool
			}{
				{"cat/uninstalled", true},
				{"cat/lib:0/1=", true},
				{"foo?( cat/lib )", false},
				{"off? ( cat/lib[x]:0 )", false},
				{"=cat/lib-1.*", false},
				{"|| ( cat/lib:0/1= cat/other )", false},
			} {
				for _, class := range []string{"DEPEND", "BDEPEND"} {
					v := &VersionInfo{Package: node, Version: mustParse("app/client-1").Version, Available: true, EAPI: api}
					if class == "DEPEND" {
						v.Depend = tc.expr
					} else {
						v.Bdepend = tc.expr
					}
					r.toInstall[versionActionKey(node.Atom.CP(), v)] = &PkgAction{Atom: bestVersionAtom(node.Atom, v), MergeType: "binary"}
					edges, err := r.dependenciesForVersion(node, v)
					if (err == nil) != tc.valid || len(edges) != 0 {
						t.Errorf("%s %q: want valid %v without build edges, got %v, %v", class, tc.expr, tc.valid, edges, err)
					}
				}
			}
		})
	}
}
