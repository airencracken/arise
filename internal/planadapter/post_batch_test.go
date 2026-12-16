package planadapter

import (
	"testing"

	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/resolve"
)

// A PDEPEND may be deferred, but may not disappear from a completed
// batch. Keep the alternate branch and the build root populated to
// ensure neither an incomplete choice nor a host tool masks that loss.
func TestPMSPostBatch(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, expr := range []string{"cat/post", "|| ( ( cat/post cat/other ) cat/absent )", "!off? ( cat/post )"} {
				g := resolve.NewDepGraph()
				c := g.AddVersionFromRepository("cat/client", "1", "0", "0", false, nil, "amd64", "test")
				c.EAPI, c.IUse, c.DependencyMetadataKnown, c.Pdepend = api, "off", true, expr
				p := g.AddVersionFromRepository("cat/post", "1", "0", "0", false, nil, "amd64", "test")
				p.EAPI, p.DependencyMetadataKnown = api, true
				g.AddVersionFromRepository("cat/other", "1", "0", "0", true, nil, "amd64", "test").InstalledEAPI = api
				host := resolve.NewDepGraph()
				host.AddVersionFromRepository("cat/post", "1", "0", "0", true, nil, "amd64", "test").InstalledEAPI = api
				cfg := resolve.DefaultResolveConfig()
				cfg.InstalledByDomain = map[resolve.DependencyDomain]*resolve.DepGraph{resolve.DomainBROOT: host}
				targets := []string{"cat/client"}
				r, err := resolve.Resolve(g, targets, cfg)
				if err != nil || !r.Verified || len(r.Install) != 2 || r.Install[0].Atom.CP() != "cat/client" {
					t.Fatalf("resolve %s: %v %+v", expr, err, r)
				}
				f, plan, err := Freeze(g, r, Options{Targets: targets, DomainsAliasToRoot: true})
				if err != nil {
					t.Fatal(err)
				}
				if check := planvalidate.ValidatePlanImpact(f, plan); !check.Valid {
					t.Fatalf("batch %s: %+v", expr, check)
				}
				incomplete, err := resolve.VerifyTransaction(g, r.Install[:1], nil, cfg)
				if err != nil || incomplete.Verified {
					t.Errorf("missing post provider %s: %v %+v", expr, err, incomplete)
				}
				plan.Actions = plan.Actions[:1]
				check := planvalidate.ValidatePlanImpact(f, plan)
				missing := false
				for _, v := range check.Violations {
					if v.DependencyClass == "PDEPEND" {
						missing = true
					}
				}
				if check.Valid || !missing {
					t.Errorf("replay missing post provider %s: %+v", expr, check)
				}
			}
		})
	}
}
