package planadapter

import (
	"testing"

	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/resolve"
)

// Both the resolver and the independent replay must reject a schedule
// that can bind to the retiring ABI while the replacement is still queued.
func TestPMSSlotBarrier(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, tc := range []struct {
				expr, next string
				parallel   bool
			}{
				{"cat/lib:=", "2", false},
				{"cat/lib:0=", "2", false},
				{"cat/lib:=", "0", true},
				{"cat/lib:*", "2", true},
			} {
				g := resolve.NewDepGraph()
				for _, provider := range []struct {
					version, slot, sub string
					old                bool
				}{{"0", "other", "1", true}, {"1", "0", "", true}, {"2", "0", tc.next, false}} {
					v := g.AddVersionFromRepository("cat/lib", provider.version, provider.slot, provider.sub, provider.old, nil, "amd64", "test")
					v.EAPI, v.DependencyMetadataKnown = api, true
					if provider.old {
						v.InstalledEAPI = api
					}
				}
				app := g.AddVersionFromRepository("cat/client", "1", "0", "0", false, nil, "amd64", "test")
				app.EAPI, app.DependencyMetadataKnown, app.Depend, app.Rdepend = api, true, tc.expr, tc.expr
				targets := []string{"=cat/lib-2", "cat/client"}
				cfg := resolve.DefaultResolveConfig()
				cfg.Update = true
				result, err := resolve.Resolve(g, targets, cfg)
				if err != nil || !result.Verified || len(result.Install) != 2 {
					t.Fatalf("resolve %s -> %s: %v %+v", tc.expr, tc.next, err, result)
				}
				f, p, err := Freeze(g, result, Options{Targets: targets, DomainsAliasToRoot: true})
				if err != nil {
					t.Fatal(err)
				}
				if check := planvalidate.ValidatePlanImpact(f, p); !check.Valid {
					t.Fatalf("ordered %s -> %s: %+v", tc.expr, tc.next, check)
				}
				for i := range result.Install {
					result.Install[i].Prerequisites = nil
				}
				for i := range p.Actions {
					p.Actions[i].Prerequisites = nil
				}
				check, err := resolve.VerifyTransaction(g, result.Install, nil, cfg)
				if err != nil {
					t.Fatal(err)
				}
				if check.Verified != tc.parallel {
					t.Errorf("parallel %s -> %s: want %v, got %+v", tc.expr, tc.next, tc.parallel, check.Conflicts)
				}
				if replay := planvalidate.ValidatePlanImpact(f, p); replay.Valid != tc.parallel {
					t.Errorf("parallel replay %s -> %s: want %v, got %+v", tc.expr, tc.next, tc.parallel, replay)
				}
			}
			// Even in EAPI 7 a circular runtime dependency cannot defer
			// both bindings until after the packages have been built.
			g := resolve.NewDepGraph()
			a := g.AddVersionFromRepository("cat/a", "1", "0", "0", false, nil, "amd64", "test")
			b := g.AddVersionFromRepository("cat/b", "1", "0", "0", false, nil, "amd64", "test")
			a.EAPI, a.DependencyMetadataKnown, a.Rdepend = api, true, "cat/b:="
			b.EAPI, b.DependencyMetadataKnown, b.Rdepend = api, true, "cat/a:="
			targets := []string{"cat/a", "cat/b"}
			result, err := resolve.Resolve(g, targets, resolve.DefaultResolveConfig())
			if err != nil || result.Verified || len(result.Install) != 2 {
				t.Fatalf("binding cycle: %v %+v", err, result)
			}
			f, p, err := Freeze(g, result, Options{Targets: targets, DomainsAliasToRoot: true})
			if err != nil {
				t.Fatal(err)
			}
			if replay := planvalidate.ValidatePlanImpact(f, p); replay.Valid {
				t.Error("accepted a cycle with no build provider")
			}

		})
	}
}
