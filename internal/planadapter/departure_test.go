package planadapter

import (
	"slices"
	"testing"

	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/resolve"
)

func TestPMSFreezeBlocker(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			g := resolve.NewDepGraph()
			old := g.AddVersionFromRepository("cat/old", "1", "0", "0", true, nil, "amd64", "test")
			old.InstalledEAPI, old.InstalledDepsKnown = api, true
			targets := []string{"cat/first", "cat/second"}
			for _, cp := range targets {
				v := g.AddVersionFromRepository(cp, "1", "0", "0", false, nil, "amd64", "test")
				v.EAPI, v.DependencyMetadataKnown, v.Bdepend = api, true, "!!cat/old"
			}
			result, err := resolve.Resolve(g, targets, resolve.DefaultResolveConfig())
			if err != nil || !result.Verified || len(result.Uninstall) != 1 {
				t.Fatalf("resolution: %v %+v", err, result)
			}
			f, plan, err := Freeze(g, result, Options{Targets: targets, DomainsAliasToRoot: true})
			if err != nil {
				t.Fatal(err)
			}
			result.Uninstall[0].RemovalBefore[0] = "cat/other"
			if !slices.Equal(plan.Actions[2].RemovalBefore, targets) {
				t.Errorf("lost removal requesters: %v", plan.Actions[2].RemovalBefore)
			}
			if check := planvalidate.ValidatePlanImpact(f, plan); !check.Valid {
				t.Errorf("valid order rejected: %+v", check)
			}
			plan.Actions[2].RemovalBefore = targets[:1]
			if check := planvalidate.ValidatePlanImpact(f, plan); check.Valid {
				t.Fatal("lost requester accepted")
			}
		})
	}
}

// Both directions matter: replacing a provider too early can break an
// explicit unmerge, and an early unmerge can break a replacement.
func TestPMSMixedDeparture(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, removed := range []string{"client", "lib"} {
			t.Run(api+"/"+removed, func(t *testing.T) {
				g := resolve.NewDepGraph()
				targets := []string{"cat/trigger"}
				for _, name := range []string{"lib", "client"} {
					cp := "cat/" + name
					old := g.AddVersionFromRepository(cp, "1", "0", "0", true, nil, "amd64", "test")
					old.InstalledEAPI, old.InstalledDepsKnown = api, true
					if name == "client" {
						old.InstalledRdepend = "=cat/lib-1"
					}
					if name != removed {
						v := g.AddVersionFromRepository(cp, "2", "0", "0", false, nil, "amd64", "test")
						v.EAPI, v.DependencyMetadataKnown = api, true
						targets = append(targets, "="+cp+"-2")
					}
				}
				trigger := g.AddVersionFromRepository("cat/trigger", "1", "0", "0", false, nil, "amd64", "test")
				trigger.EAPI, trigger.DependencyMetadataKnown, trigger.Bdepend = api, true, "!!cat/"+removed
				cfg := resolve.DefaultResolveConfig()
				cfg.Update = true
				result, err := resolve.Resolve(g, targets, cfg)
				if err != nil || !result.Verified || len(result.Install) != 2 || len(result.Uninstall) != 1 {
					t.Fatalf("%v %+v", err, result)
				}
				if removed == "client" {
					if !slices.Equal(result.Uninstall[0].RemovalBefore, []string{"cat/lib", "cat/trigger"}) {
						t.Errorf("lost removal deadline: %v", result.Uninstall[0].RemovalBefore)
					}
				} else if result.Install[0].Atom.CP() != "cat/client" || !slices.Contains(result.Install[1].Prerequisites, resolve.ActionIdentity(result.Install[0])) {
					t.Errorf("unsafe order: %v, %v", result.Install[0].Atom, result.Install[1].Prerequisites)
				}
				f, plan, err := Freeze(g, result, Options{Targets: targets, DomainsAliasToRoot: true})
				if err != nil {
					t.Fatal(err)
				}
				if check := planvalidate.ValidatePlanImpact(f, plan); !check.Valid {
					t.Errorf("rejected: %+v", check)
				}
				if removed == "client" {
					plan.Actions[2].RemovalBefore = []string{"cat/trigger"}
					result.Uninstall[0].RemovalBefore = []string{"cat/trigger"}
				}
				plan.Actions[1].Prerequisites = nil
				check := planvalidate.ValidatePlanImpact(f, plan)
				if check.Valid || !slices.ContainsFunc(check.Violations, func(v planvalidate.Violation) bool { return v.Kind == "removal-phase-order" }) {
					t.Errorf("missing barrier: %+v", check)
				}
				result.Install[1].Prerequisites = nil
				if verified, err := resolve.VerifyTransaction(g, result.Install, result.Uninstall, cfg); err != nil || verified.Verified {
					t.Errorf("unprotected transaction: %v %+v", err, verified)
				}
			})
		}
	}
}
