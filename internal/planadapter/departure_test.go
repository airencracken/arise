package planadapter

import (
	"slices"
	"testing"

	"github.com/airencracken/arise/internal/atom"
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

// Make lexical order unsafe. Neither scripts nor data dependencies have an
// ELF edge that could otherwise catch a missing provider.
func TestPMSJointRemoval(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, kind := range []string{"explicit", "merge", "build", "split", "chain"} {
			t.Run(api+"/"+kind, func(t *testing.T) {
				g := resolve.NewDepGraph()
				var removals []resolve.PkgAction
				for _, cp := range []string{"cat/lib", "cat/zclient", "cat/zzfront"} {
					v := g.AddVersionFromRepository(cp, "1", "0", "1", true, nil, "amd64", "test")
					v.InstalledEAPI, v.InstalledDepsKnown = api, true
					switch cp {
					case "cat/zclient":
						v.InstalledRdepend = "cat/missing cat/lib:0/1="
					case "cat/zzfront":
						v.InstalledRdepend = "|| ( cat/zclient ( cat/missing cat/lib ) )"
					}
					id, err := atom.Parse(cp + "-1")
					if err != nil {
						t.Fatal(err)
					}
					removals = append(removals, resolve.PkgAction{Action: "uninstall", Atom: id})
				}
				cfg := resolve.DefaultResolveConfig()
				var result *resolve.ResolveResult
				var err error
				opts := Options{DomainsAliasToRoot: true}
				if kind == "explicit" {
					opts.Operation = "remove"
					opts.Targets = []string{"cat/lib", "cat/zclient", "cat/zzfront"}
					if bad, err := resolve.VerifyTransaction(g, nil, removals, cfg); err != nil || bad.Verified {
						t.Errorf("accepted provider-first explicit order: %v %+v", err, bad)
					}
					slices.Reverse(removals)
					result, err = resolve.VerifyTransaction(g, nil, removals, cfg)
				} else {
					opts.Targets = []string{"cat/trigger"}
					v := g.AddVersionFromRepository("cat/trigger", "1", "0", "0", false, nil, "amd64", "test")
					v.EAPI, v.DependencyMetadataKnown = api, true
					switch kind {
					case "merge":
						v.Rdepend = "!cat/lib !cat/zclient !cat/zzfront"
					case "build":
						v.Bdepend = "!!cat/lib !!cat/zclient !!cat/zzfront"
					case "split":
						v.Bdepend, v.Rdepend = "!!cat/lib", "!cat/zclient !cat/zzfront"
					case "chain":
						v.Bdepend = "!!cat/lib"
						for _, target := range []string{"cat/remove-client", "cat/remove-front"} {
							opts.Targets = append(opts.Targets, target)
							u := g.AddVersionFromRepository(target, "1", "0", "0", false, nil, "amd64", "test")
							u.EAPI, u.DependencyMetadataKnown, u.Rdepend = api, true, "!cat/zclient"
							if target == "cat/remove-front" {
								u.Rdepend = "!cat/zzfront"
							}
						}
					}
					result, err = resolve.Resolve(g, opts.Targets, cfg)
				}
				if err != nil || !result.Verified || len(result.Uninstall) != 3 {
					t.Fatalf("failed %s: %v %+v", kind, err, result)
				}
				for i, cp := range []string{"cat/zzfront", "cat/zclient", "cat/lib"} {
					if result.Uninstall[i].Atom.CP() != cp {
						t.Fatalf("wrong removal order: %+v", result.Uninstall)
					}
				}
				if check, err := resolve.VerifyTransaction(g, result.Install, result.Uninstall, cfg); err != nil || !check.Verified {
					t.Fatalf("cannot replay: %v %+v", err, check)
				}
				f, p, err := Freeze(g, result, opts)
				if err != nil {
					t.Fatal(err)
				}
				if check := planvalidate.ValidatePlanImpact(f, p); !check.Valid {
					t.Fatalf("unsafe plan: %+v", check)
				}
				if kind == "split" || kind == "chain" {
					index := slices.IndexFunc(result.Install, func(a resolve.PkgAction) bool { return a.Atom.CP() == "cat/trigger" })
					id := resolve.ActionIdentity(result.Uninstall[0])
					if index < 0 || !slices.Contains(result.Install[index].BeforeBuildRemovals, id) {
						t.Fatal("missing early client unmerge")
					}
					short := slices.DeleteFunc(slices.Clone(result.Install[index].BeforeBuildRemovals), func(v string) bool { return v == id })
					changed := slices.Clone(result.Install)
					changed[index].BeforeBuildRemovals = short
					if check, err := resolve.VerifyTransaction(g, changed, result.Uninstall, cfg); err != nil || check.Verified {
						t.Errorf("accepted late client removal: %v %+v", err, check)
					}
					original := p.Actions[index].BeforeBuildRemovals
					p.Actions[index].BeforeBuildRemovals = short
					if check := planvalidate.ValidatePlanImpact(f, p); check.Valid || !slices.ContainsFunc(check.Violations, func(v planvalidate.Violation) bool { return v.Kind == "removal-phase-order" }) {
						t.Errorf("missed late client unmerge: %+v", check)
					}
					p.Actions[index].BeforeBuildRemovals = original
				}
				slices.Reverse(p.Actions[len(result.Install):])
				if check := planvalidate.ValidatePlanImpact(f, p); check.Valid || !slices.ContainsFunc(check.Violations, func(v planvalidate.Violation) bool { return v.Kind == "removal-phase-order" }) {
					t.Errorf("missed reversed removals: %+v", check)
				}
				slices.Reverse(result.Uninstall)
				if check, err := resolve.VerifyTransaction(g, result.Install, result.Uninstall, cfg); err != nil || check.Verified {
					t.Errorf("accepted reversed plan: %v %+v", err, check)
				}
			})
		}
	}
}

// Enumerate all 125 graphs where each of three packages requires neither,
// either, both, or one particular other package. Check every permutation
// against a model that knows only which of the other two packages remain.
func TestPMSUnmergePermutations(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			names := [3]string{"cat/a", "cat/b", "cat/c"}
			permutations := [][3]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}}
			cfg := resolve.DefaultResolveConfig()
			for n := 0; n < 125; n++ {
				g := resolve.NewDepGraph()
				kind := [3]int{n % 5, n / 5 % 5, n / 25}
				var all [3]resolve.PkgAction
				for i, cp := range names {
					x, y := names[(i+1)%3], names[(i+2)%3]
					v := g.AddVersionFromRepository(cp, "1", "0", "1", true, nil, "amd64", "test")
					v.InstalledEAPI, v.InstalledDepsKnown = api, true
					v.InstalledRdepend = []string{"", x, y, x + " " + y, "|| ( " + x + " " + y + " )"}[kind[i]]
					a, err := atom.Parse(cp + "-1")
					if err != nil {
						t.Fatal(err)
					}
					all[i] = resolve.PkgAction{Atom: a, Action: "uninstall"}
				}
				valid := map[[3]string]bool{}
				for _, perm := range permutations {
					live := [3]bool{true, true, true}
					ok := true
					var removals []resolve.PkgAction
					var key [3]string
					for j, i := range perm {
						x, y := live[(i+1)%3], live[(i+2)%3]
						ok = ok && [5]bool{true, x, y, x && y, x || y}[kind[i]]
						live[i] = false
						removals = append(removals, all[i])
						key[j] = names[i]
					}
					if ok {
						valid[key] = true
					}
					r, err := resolve.VerifyTransaction(g, nil, removals, cfg)
					if err != nil || r.Verified != ok {
						t.Fatalf("verification graph %v order %v want %t: %v %+v", kind, perm, ok, err, r)
					}
					f, p, err := Freeze(g, r, Options{Operation: "remove", Targets: names[:], DomainsAliasToRoot: true})
					if err != nil {
						t.Fatal(err)
					}
					if check := planvalidate.ValidatePlanImpact(f, p); check.Valid != ok {
						t.Fatalf("independent audit graph %v order %v want %t: %+v", kind, perm, ok, check)
					}
				}
				ordered, err := resolve.OrderUninstalls(g, all[:], nil)
				if len(valid) == 0 && err != nil {
					continue
				}
				if err != nil || len(ordered) != 3 {
					t.Fatalf("graph %v, valid orders %v: %v", kind, valid, err)
				}
				got := [3]string{ordered[0].Atom.CP(), ordered[1].Atom.CP(), ordered[2].Atom.CP()}
				if !valid[got] {
					t.Fatalf("graph %v: got %v, valid orders %v", kind, got, valid)
				}
			}
		})
	}
}

// Replacing a client must finish before either job can take away its
// provider, including a deadline inherited from another unmerge.
func TestPMSInheritedRemoval(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			g := resolve.NewDepGraph()
			for _, cp := range []string{"cat/tool", "cat/module", "cat/client"} {
				old := g.AddVersionFromRepository(cp, "1", "0", "0", true, nil, "amd64", "test")
				old.InstalledEAPI, old.InstalledDepsKnown = api, true
				if cp == "cat/module" {
					old.InstalledRdepend = "cat/tool"
				}
				if cp == "cat/client" {
					old.InstalledRdepend = "cat/module"
				}
			}
			targets := []string{"cat/client", "cat/first", "cat/second"}
			for _, cp := range targets {
				v := g.AddVersionFromRepository(cp, "2", "0", "0", false, nil, "amd64", "test")
				v.EAPI, v.DependencyMetadataKnown = api, true
				if cp == "cat/first" {
					v.Bdepend = "!!cat/tool"
				}
				if cp == "cat/second" {
					v.Rdepend = "!cat/module"
				}
			}
			cfg := resolve.DefaultResolveConfig()
			cfg.Update = true
			result, err := resolve.Resolve(g, targets, cfg)
			if err != nil || !result.Verified || len(result.Install) != 3 || len(result.Uninstall) != 2 {
				t.Fatalf("resolution: %v %+v", err, result)
			}
			if result.Install[0].Atom.CP() != "cat/client" {
				t.Fatalf("missing client replacement: %+v", result.Install)
			}
			f, p, err := Freeze(g, result, Options{Targets: targets, DomainsAliasToRoot: true})
			if err != nil {
				t.Fatal(err)
			}
			if check := planvalidate.ValidatePlanImpact(f, p); !check.Valid {
				t.Fatalf("audit: %+v", check)
			}
			for i := 1; i <= 2; i++ {
				original := p.Actions[i].Prerequisites
				p.Actions[i].Prerequisites = nil
				if check := planvalidate.ValidatePlanImpact(f, p); check.Valid {
					t.Errorf("unprotected requester %d accepted", i)
				}
				p.Actions[i].Prerequisites = original
			}
		})
	}
}
