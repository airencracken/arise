package planadapter

import (
	"testing"

	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/resolve"
)

// The best match for := can move between slots even though the ABI
// within the slot being replaced is unchanged.
func TestPMSSlotRanking(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, tc := range []struct {
				old, next, expr string
				parallel        bool
			}{
				{"1", "3", "cat/lib:=", false},
				{"3", "1", "cat/lib:=", false},
				{"3", "1", ">=cat/lib-2:=", false},
				{"3", "1", ">=cat/lib-2:*", true},
				{"3", "1", ">=cat/lib-2", true},
				{"3", "4", "cat/lib:=", true},
				{"4", "3", "cat/lib:=", true},
				{"1", "3", "cat/lib:0=", true},
				{"3", "1", "cat/lib:0=", true},
				{"1", "3", "cat/lib:*", true},
			} {
				g := resolve.NewDepGraph()
				for _, lib := range []struct {
					version, slot string
					installed     bool
				}{
					{"2", "other", true}, {tc.old, "0", true}, {tc.next, "0", false},
				} {
					v := g.AddVersionFromRepository("cat/lib", lib.version, lib.slot, "stable", lib.installed, nil, "amd64", "test")
					v.EAPI, v.DependencyMetadataKnown = api, true
					if lib.installed {
						v.InstalledEAPI = api
					}
				}
				app := g.AddVersionFromRepository("cat/client", "1", "0", "0", false, nil, "amd64", "test")
				app.EAPI, app.DependencyMetadataKnown, app.Depend, app.Rdepend = api, true, tc.expr, tc.expr
				targets := []string{"=cat/lib-" + tc.next, "cat/client"}
				cfg := resolve.DefaultResolveConfig()
				cfg.Update = true
				result, err := resolve.Resolve(g, targets, cfg)
				if err != nil || !result.Verified || len(result.Install) != 2 {
					t.Errorf("plan %+v: %v %+v", tc, err, result)
					continue
				}
				f, p, err := Freeze(g, result, Options{Targets: targets, DomainsAliasToRoot: true})
				if err != nil {
					t.Fatal(err)
				}
				if check := planvalidate.ValidatePlanImpact(f, p); !check.Valid {
					t.Errorf("ordered %+v: %+v", tc, check)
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
					t.Errorf("verify %+v: got %t %+v", tc, check.Verified, check.Conflicts)
				}
				if replay := planvalidate.ValidatePlanImpact(f, p); replay.Valid != tc.parallel {
					t.Errorf("replay %+v: %+v", tc, replay)
				}
			}
		})
	}
}

// Both replacements drop out of range. Waiting for just the highest
// retiring provider would leave a second incorrect binding possible.
func TestPMSRetiringSlots(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			g := resolve.NewDepGraph()
			for _, lib := range []struct {
				version, slot string
				installed     bool
			}{
				{"5", "a", true}, {"4", "b", true}, {"3", "c", true}, {"1", "a", false}, {"2", "b", false},
			} {
				v := g.AddVersionFromRepository("cat/lib", lib.version, lib.slot, "stable", lib.installed, nil, "amd64", "test")
				v.EAPI, v.DependencyMetadataKnown = api, true
				if lib.installed {
					v.InstalledEAPI = api
				}
			}
			app := g.AddVersionFromRepository("cat/client", "1", "0", "0", false, nil, "amd64", "test")
			app.EAPI, app.DependencyMetadataKnown, app.Depend = api, true, ">=cat/lib-3:="
			for _, targets := range [][]string{{"=cat/lib-1", "=cat/lib-2", "cat/client"}, {"cat/client", "=cat/lib-2", "=cat/lib-1"}} {
				cfg := resolve.DefaultResolveConfig()
				cfg.Update = true
				result, err := resolve.Resolve(g, targets, cfg)
				if err != nil || !result.Verified || len(result.Install) != 3 {
					t.Errorf("resolve %v: %v %+v", targets, err, result)
					continue
				}
				f, p, err := Freeze(g, result, Options{Targets: targets, DomainsAliasToRoot: true})
				if err != nil {
					t.Fatal(err)
				}
				if check := planvalidate.ValidatePlanImpact(f, p); !check.Valid {
					t.Fatalf("ordered: %+v", check)
				}
				for _, i := range []int{0, 1} {
					result.Install[2].Prerequisites = []string{resolve.ActionIdentity(result.Install[i])}
					p.Actions[2].Prerequisites = []string{p.Actions[i].ID}
					check, err := resolve.VerifyTransaction(g, result.Install, nil, cfg)
					if err != nil || check.Verified {
						t.Errorf("only provider %d: %v %+v", i, err, check)
					}
					if replay := planvalidate.ValidatePlanImpact(f, p); replay.Valid {
						t.Errorf("replay with only provider %d accepted", i)
					}
				}
			}
		})
	}
}

// Independently enumerate the provider visible at every possible cut of a
// two-slot upgrade. Identical winners before and after do not rule out a
// transient switch when just one of the two upgrades has committed.
func TestPMSBindingSchedules(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			versions := [4]string{"1", "2", "3", "4"}
			var visit func(int)
			visit = func(start int) {
				if start == len(versions) {
					checkBindingSchedules(t, api, versions)
					return
				}
				for i := start; i < len(versions); i++ {
					versions[start], versions[i] = versions[i], versions[start]
					visit(start + 1)
					versions[start], versions[i] = versions[i], versions[start]
				}
			}
			visit(0)
		})
	}
}

func checkBindingSchedules(t *testing.T, api string, versions [4]string) {
	t.Helper()
	g := resolve.NewDepGraph()
	for i, version := range versions {
		slot := []string{"a", "b"}[i%2]
		lib := g.AddVersionFromRepository("cat/lib", version, slot, "stable", i < 2, nil, "amd64", "test")
		lib.EAPI, lib.DependencyMetadataKnown = api, true
		if i < 2 {
			lib.InstalledEAPI = api
		}
	}
	app := g.AddVersionFromRepository("cat/client", "1", "0", "0", false, nil, "amd64", "test")
	app.EAPI, app.DependencyMetadataKnown, app.Depend = api, true, "cat/lib:="
	targets := []string{"=cat/lib-" + versions[2], "=cat/lib-" + versions[3], "cat/client"}
	cfg := resolve.DefaultResolveConfig()
	cfg.Update = true
	result, err := resolve.Resolve(g, targets, cfg)
	if err != nil || !result.Verified || len(result.Install) != 3 || result.Install[2].Atom.CP() != "cat/client" {
		t.Errorf("resolve %v: %v %+v", versions, err, result)
		return
	}
	f, p, err := Freeze(g, result, Options{Targets: targets, DomainsAliasToRoot: true})
	if err != nil {
		t.Fatal(err)
	}
	for wait := 0; wait < 4; wait++ {
		result.Install[2].Prerequisites = nil
		p.Actions[2].Prerequisites = nil
		for i := 0; i < 2; i++ {
			bit := 1
			if result.Install[i].Slot == "b" {
				bit = 2
			}
			if wait&bit != 0 {
				result.Install[2].Prerequisites = append(result.Install[2].Prerequisites, resolve.ActionIdentity(result.Install[i]))
				p.Actions[2].Prerequisites = append(p.Actions[2].Prerequisites, p.Actions[i].ID)
			}
		}
		want := true
		for done := 0; done < 4; done++ {
			if done&wait != wait {
				continue
			}
			a, b := versions[0], versions[1]
			if done&1 != 0 {
				a = versions[2]
			}
			if done&2 != 0 {
				b = versions[3]
			}
			if (a > b) != (versions[2] > versions[3]) {
				want = false
			}
		}
		got, err := resolve.VerifyTransaction(g, result.Install, nil, cfg)
		if err != nil {
			t.Fatal(err)
		}
		if got.Verified != want {
			t.Errorf("resolve %v waits %d, want %t: %v %v", versions, wait, want, err, got.Verified)
		}
		if replay := planvalidate.ValidatePlanImpact(f, p); replay.Valid != want {
			t.Errorf("replay %v waits %d, want %t: %+v", versions, wait, want, replay)
		}
	}
}
