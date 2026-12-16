package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/planadapter"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/vdb"
)

// A disabled implicit flag is a declaration. Defaults such as (+) apply
// only when the provider has no such flag, even after a profile change.
func TestPMSPlanEffectiveUse(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, mode := range []string{"profile", "installed", "empty", "legacy"} {
			t.Run(api+"/"+mode, func(t *testing.T) {
				cfg := resolve.DefaultResolveConfig()
				cfg.PortageConfig = &portage.Config{MakeConf: map[string]string{"ARCH": "amd64", "IUSE_IMPLICIT": "current"}}
				p := vdb.Package{Category: "cat", Package: "lib", Version: "1", Slot: "0", EAPI: api, Repository: "test", IUse: []string{"visible"}, EffectiveIUse: []string{"visible", "implicit", "cpu_a", "arm64"}}
				need := "cat/lib[-implicit,-cpu_a,-arm64]"
				if mode == "profile" {
					cfg.PortageConfig.MakeConf = map[string]string{"ARCH": "amd64", "USE_EXPAND_UNPREFIXED": "ARCH", "IUSE_IMPLICIT": "implicit", "USE_EXPAND_VALUES_CPU": "a b", "USE_EXPAND_VALUES_ARCH": "amd64 arm64"}
					cfg.PortageConfig.UseExpand = []string{"CPU"}
					cfg.PortageConfig.UseExpandImplicit = []string{"CPU", "ARCH"}
				} else if mode == "empty" {
					p.IUse = nil
					p.EffectiveIUse = []string{}
					need = "cat/lib[implicit(+)]"
				} else if mode == "legacy" {
					p.EffectiveIUse = nil
					need = "cat/lib[-visible,current(+)]"
				}
				g := resolve.NewDepGraph()
				if mode == "profile" {
					v := g.AddVersionFromRepository("cat/lib", "1", "0", "0", false, nil, "amd64", "test")
					v.EAPI, v.DependencyMetadataKnown, v.IUse = api, true, "visible"
					v.RequiredUse = "!implicit !cpu_a !arm64"
				} else {
					g = graph.ResolverNodes{"cat/lib": {InstalledVersions: []vdb.Package{p}}}.ToResolveGraph()
				}
				client := g.AddVersionFromRepository("cat/client", "1", "0", "0", false, nil, "amd64", "test")
				client.EAPI, client.DependencyMetadataKnown, client.Rdepend = api, true, need
				targets := []string{"cat/client"}
				result, err := resolve.Resolve(g, targets, cfg)
				if err != nil || !result.Verified {
					t.Fatalf("resolution: %v %+v", err, result)
				}
				audit, err := prepareIndependentPlanAudit(g, result, targets, cfg)
				if err != nil || audit == nil {
					t.Fatalf("freeze: %v", err)
				}
				f, plan := audit.fixture, audit.plan
				check := func(where string) {
					t.Helper()
					if got := planvalidate.ValidatePlanImpact(f, plan); !got.Valid {
						t.Errorf("%s: %+v", where, got.Violations)
					}
				}
				check("frozen")
				data, err := json.Marshal(f)
				if err != nil {
					t.Fatal(err)
				}
				f = planvalidate.Fixture{}
				if err := json.Unmarshal(data, &f); err != nil {
					t.Fatal(err)
				}
				check("serialized")
				if mode == "empty" && f.Installed[0].IUse == nil {
					t.Error("serialized empty declaration set became unknown")
				}
				if mode != "profile" {
					f.Installed = planadapter.InstalledState([]vdb.Package{p})
					check("locked")
					f.Installed = planadapter.StateFromVDB([]vdb.Package{p}).Packages
					check("observed")
				}
				if mode == "installed" || mode == "profile" {
					for i := range plan.Actions {
						if strings.HasPrefix(plan.Actions[i].Package.CPV, "cat/client-") {
							plan.Actions[i].Package.Dependencies["RDEPEND"] = "cat/lib[implicit(+)]"
						}
					}
					for i := range f.Available {
						if strings.HasPrefix(f.Available[i].CPV, "cat/client-") {
							f.Available[i].Dependencies["RDEPEND"] = "cat/lib[implicit(+)]"
						}
					}
					if got := planvalidate.ValidatePlanImpact(f, plan); got.Valid {
						t.Error("applied (+) to a declared disabled flag")
					}
				}
			})
		}
	}
}
