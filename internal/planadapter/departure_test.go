package planadapter

import (
	"slices"
	"testing"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/resolve"
)

func TestPMSFreezeBlocker(t *testing.T)     { checkFreezeBlocker(t, resolve.StrictnessPMS) }
func TestRelaxedFreezeBlocker(t *testing.T) { checkFreezeBlocker(t, resolve.StrictnessPortage) }

func checkFreezeBlocker(t *testing.T, mode resolve.Strictness) {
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
			result, err := resolve.Resolve(g, targets, resolve.ResolveConfig{Strictness: mode})
			if err != nil || !result.Verified || len(result.Uninstall) != 1 {
				t.Fatalf("resolution: %v %+v", err, result)
			}
			f, plan, err := Freeze(g, result, Options{Strictness: mode, Targets: targets, DomainsAliasToRoot: true})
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
func TestPMSMixedDeparture(t *testing.T)     { checkMixedDeparture(t, resolve.StrictnessPMS) }
func TestRelaxedMixedDeparture(t *testing.T) { checkMixedDeparture(t, resolve.StrictnessPortage) }

func checkMixedDeparture(t *testing.T, mode resolve.Strictness) {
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
				cfg.Strictness = mode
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
				f, plan, err := Freeze(g, result, Options{Strictness: mode, Targets: targets, DomainsAliasToRoot: true})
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
func TestPMSJointRemoval(t *testing.T)     { checkJointRemoval(t, resolve.StrictnessPMS) }
func TestRelaxedJointRemoval(t *testing.T) { checkJointRemoval(t, resolve.StrictnessPortage) }

func checkJointRemoval(t *testing.T, mode resolve.Strictness) {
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
				cfg.Strictness = mode
				var result *resolve.ResolveResult
				var err error
				opts := Options{Strictness: mode, DomainsAliasToRoot: true}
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
						t.Errorf("accepted late client removal: %v %v", err, check.Conflicts)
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
func TestPMSUnmergePermutations(t *testing.T) { checkUnmergePermutations(t, resolve.StrictnessPMS) }
func TestRelaxedUnmergePermutations(t *testing.T) {
	checkUnmergePermutations(t, resolve.StrictnessPortage)
}

func checkUnmergePermutations(t *testing.T, mode resolve.Strictness) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			names := [3]string{"cat/a", "cat/b", "cat/c"}
			permutations := [][3]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}}
			cfg := resolve.DefaultResolveConfig()
			cfg.Strictness = mode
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
					f, p, err := Freeze(g, r, Options{Strictness: mode, Operation: "remove", Targets: names[:], DomainsAliasToRoot: true})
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
func TestPMSInheritedRemoval(t *testing.T)     { checkInheritedRemoval(t, resolve.StrictnessPMS) }
func TestRelaxedInheritedRemoval(t *testing.T) { checkInheritedRemoval(t, resolve.StrictnessPortage) }

func checkInheritedRemoval(t *testing.T, mode resolve.Strictness) {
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
			cfg.Strictness = mode
			cfg.Update = true
			result, err := resolve.Resolve(g, targets, cfg)
			if err != nil || !result.Verified || len(result.Install) != 3 || len(result.Uninstall) != 2 {
				t.Fatalf("resolution: %v %+v", err, result)
			}
			if result.Install[0].Atom.CP() != "cat/client" {
				t.Fatalf("missing client replacement: %+v", result.Install)
			}
			f, p, err := Freeze(g, result, Options{Strictness: mode, Targets: targets, DomainsAliasToRoot: true})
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

// The old client can switch providers, but the new client cannot build
// until lib-1 is gone. A branch must be ready as a whole before cleanup.
func TestPMSRemovalAlternative(t *testing.T) { checkRemovalAlternative(t, resolve.StrictnessPMS) }
func TestRelaxedRemovalAlternative(t *testing.T) {
	checkRemovalAlternative(t, resolve.StrictnessPortage)
}

func checkRemovalAlternative(t *testing.T, mode resolve.Strictness) {
	// The new client builds against lib-2, so the plan replaces lib first.
	for _, api := range []string{"7", "8", "9"} {
		for _, tc := range []struct {
			name, branch string
			invalid      bool
		}{
			{"same-slot", "=cat/lib-2", false},
			{"independent", "( cat/helper cat/new )", false},
			{"unblocked", "( cat/new !!cat/absent )", false},
			{"blocked", "( cat/new !!cat/new )", true},
			{"transitive", "cat/new", false},
			{"overlap", "cat/new", false},
			{"partial", "( cat/new cat/missing )", true},
			{"binding", "cat/new:0/1=", true},
			{"use", "cat/new[ssl]", true},
			{"cycle", "cat/new", true},
			{"self", "=cat/zclient-2", true},
		} {
			t.Run(api+"/"+tc.name, func(t *testing.T) {
				g := resolve.NewDepGraph()
				add := func(cp, ver string, installed bool) *resolve.VersionInfo {
					v := g.AddVersionFromRepository("cat/"+cp, ver, "0", ver, installed, nil, "amd64", "test")
					if installed {
						v.InstalledEAPI, v.InstalledDepsKnown = api, true
					} else {
						v.EAPI, v.DependencyMetadataKnown = api, true
					}
					return v
				}
				add("lib", "1", true)
				add("helper", "1", true)
				add("zclient", "1", true).InstalledRdepend = "|| ( =cat/lib-1 " + tc.branch + " )"
				lib := add("lib", "2", false)
				client := add("zclient", "2", false)
				if tc.name != "overlap" {
					client.Depend = "=cat/lib-2"
				}
				next := add("new", "2", false)
				switch tc.name {
				case "transitive", "overlap":
					lib.Depend = "cat/new"
				case "cycle":
					next.Depend = "=cat/zclient-2"
				}
				targets := []string{"=cat/lib-2", "=cat/zclient-2", "cat/new"}
				cfg := resolve.DefaultResolveConfig()
				cfg.Strictness = mode
				cfg.Update = true
				result, err := resolve.Resolve(g, targets, cfg)
				// A choice containing a strong blocker cannot be waived.
				relaxed := mode == resolve.StrictnessPortage && tc.name != "blocked"
				if err != nil || result.Verified == (tc.invalid && !relaxed) {
					t.Fatalf("resolution: %v %+v", err, result)
				}
				if tc.invalid {
					if len(result.Conflicts) == 0 && !relaxed {
						t.Fatal("missing phase conflict")
					}
					return
				}
				if tc.name == "overlap" {
					// Only lib needs to wait. At every possible commit the
					// client will have either lib-1 or the new provider.
					for _, a := range result.Install {
						if a.Atom.CP() != "cat/lib" && len(a.Prerequisites) != 0 || a.Atom.CP() == "cat/lib" && len(a.Prerequisites) != 1 {
							t.Fatalf("unexpected wait for %s: %v", a.Atom, a.Prerequisites)
						}
					}
				}
				f, plan, err := Freeze(g, result, Options{Strictness: mode, Targets: targets, DomainsAliasToRoot: true})
				if err != nil {
					t.Fatal(err)
				}
				if check := planvalidate.ValidatePlanImpact(f, plan); !check.Valid {
					t.Fatalf("safe change rejected: %+v", check)
				}
				if v, err := resolve.VerifyTransaction(g, result.Install, nil, cfg); err != nil || !v.Verified {
					t.Fatalf("replay: %v %+v", err, v)
				}
				// A build can need the lost wait too. That stays an error.
				lost := "removal-phase-order"

				if mode == resolve.StrictnessPortage && (tc.name == "same-slot" || tc.name == "transitive") {
					lost = "phase-order"
				}
				// Keep display order, lose only the new provider's guarantee.
				cp := "cat/new"
				if tc.name == "same-slot" {
					cp = "cat/lib"
				}
				i := slices.IndexFunc(result.Install, func(a resolve.PkgAction) bool { return a.Atom.CP() == cp })
				if i < 0 {
					t.Fatal("provider absent")
				}
				id := resolve.ActionIdentity(result.Install[i])
				for j := range result.Install {
					remove := func(s string) bool { return s == id }
					result.Install[j].Prerequisites = slices.DeleteFunc(result.Install[j].Prerequisites, remove)
					plan.Actions[j].Prerequisites = slices.DeleteFunc(plan.Actions[j].Prerequisites, remove)
				}
				if check := planvalidate.ValidatePlanImpact(f, plan); check.Valid || !slices.ContainsFunc(check.Violations, func(v planvalidate.Violation) bool { return v.Kind == lost }) {
					t.Errorf("lost wait accepted: %+v", check)
				}
				if v, err := resolve.VerifyTransaction(g, result.Install, nil, cfg); err != nil || v.Verified {
					t.Errorf("lost wait replay: %v %+v", err, v)
				}
			})
		}
	}
}

func TestPMSDepartingBlock(t *testing.T)     { checkDepartingBlock(t, resolve.StrictnessPMS) }
func TestRelaxedDepartingBlock(t *testing.T) { checkDepartingBlock(t, resolve.StrictnessPortage) }

func checkDepartingBlock(t *testing.T, mode resolve.Strictness) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			g := resolve.NewDepGraph()
			old := g.AddVersionFromRepository("cat/old", "1", "0", "0", true, nil, "amd64", "test")
			old.InstalledEAPI, old.InstalledDepsKnown, old.InstalledRdepend = api, true, "!!cat/incoming"
			targets := []string{"cat/incoming", "cat/trigger"}
			for _, cp := range targets {
				v := g.AddVersionFromRepository(cp, "1", "0", "0", false, nil, "amd64", "test")
				v.EAPI, v.DependencyMetadataKnown = api, true
				if cp == "cat/trigger" {
					v.Rdepend = "!cat/old"
				}
			}
			cfg := resolve.DefaultResolveConfig()
			cfg.Strictness = mode
			result, err := resolve.Resolve(g, targets, cfg)
			if err != nil || !result.Verified || len(result.Uninstall) != 1 || len(result.Install) != 2 {
				t.Fatalf("resolution: %v %+v", err, result)
			}
			if !slices.Equal(result.Uninstall[0].RemovalBefore, targets) {
				t.Errorf("blocked package could arrive during removal: %v", result.Uninstall[0].RemovalBefore)
			}
			f, plan, err := Freeze(g, result, Options{Strictness: mode, Targets: targets, DomainsAliasToRoot: true})
			if err != nil {
				t.Fatal(err)
			}
			if check := planvalidate.ValidatePlanImpact(f, plan); !check.Valid {
				t.Fatalf("safe order rejected: %+v", check)
			}
			plan.Actions[2].RemovalBefore = []string{"cat/trigger"}
			result.Uninstall[0].RemovalBefore = []string{"cat/trigger"}
			if check := planvalidate.ValidatePlanImpact(f, plan); check.Valid || !slices.ContainsFunc(check.Violations, func(v planvalidate.Violation) bool { return v.Kind == "removal-phase-order" }) {
				t.Errorf("missing deadline: %+v", check)
			}
			if v, err := resolve.VerifyTransaction(g, result.Install, result.Uninstall, cfg); err != nil || v.Verified {
				t.Errorf("missing deadline replay: %v %+v", err, v)
			}
		})
	}
}

// Try each display order with all 64 subsets of the six possible waits.
// A plan must work for every commit order its workers can actually take.
func TestPMSUpgradePermutations(t *testing.T) { checkUpgradePermutations(t, resolve.StrictnessPMS) }
func TestRelaxedUpgradePermutations(t *testing.T) {
	checkUpgradePermutations(t, resolve.StrictnessPortage)
}

func checkUpgradePermutations(t *testing.T, mode resolve.Strictness) {
	orders := fourCommitOrders()
	if len(orders) != 24 {
		t.Fatal("expected all 24 commit orders")
	}
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, branch := range []string{"cat/new", "( cat/new cat/extra )", "( cat/new !!cat/extra )", "!!cat/extra"} {
				g := resolve.NewDepGraph()
				targets := []string{"cat/client", "cat/lib", "cat/new", "cat/extra"}
				for _, cp := range targets {
					if cp == "cat/client" || cp == "cat/lib" {
						v := g.AddVersionFromRepository(cp, "1", "0", "1", true, nil, "amd64", "test")
						v.InstalledEAPI, v.InstalledDepsKnown = api, true
						if cp == "cat/client" {
							v.InstalledRdepend = "|| ( =cat/lib-1 " + branch + " )"
						}
					}
					v := g.AddVersionFromRepository(cp, "2", "0", "2", false, nil, "amd64", "test")
					v.EAPI, v.DependencyMetadataKnown = api, true
				}
				cfg := resolve.DefaultResolveConfig()
				cfg.Strictness = mode
				cfg.Update = true
				base, err := resolve.Resolve(g, targets, cfg)
				if err != nil || !base.Verified || len(base.Install) != 4 {
					t.Fatalf("resolve %v %+v", err, base)
				}
				for _, order := range orders {
					var actions [4]resolve.PkgAction
					for i, j := range order {
						actions[i] = base.Install[j]
					}
					for mask := 0; mask < 64; mask++ {
						edges := applyUpgradeWaits(actions[:], mask)
						want := safeUpgradeOrders(branch, actions[:], orders, edges)
						got, err := resolve.VerifyTransaction(g, actions[:], nil, cfg)
						if err != nil {
							t.Fatal(err)
						}
						f, p, err := Freeze(g, got, Options{Strictness: mode, Targets: targets, DomainsAliasToRoot: true})
						if err != nil {
							t.Fatal(err)
						}
						checked := planvalidate.ValidatePlanImpact(f, p)
						if got.Verified != want || checked.Valid != want {
							t.Fatalf("branch %s order %v waits %06b want %v replay %v %v frozen %v %v", branch, order, mask, want, got.Verified, got.Conflicts, checked.Valid, checked.Violations)
						}
					}
				}
			}
		})
	}
}

func fourCommitOrders() [][4]int {
	var out [][4]int
	var visit func([4]int, int)
	visit = func(order [4]int, i int) {
		if i == len(order) {
			out = append(out, order)
			return
		}
		for j := i; j < len(order); j++ {
			order[i], order[j] = order[j], order[i]
			visit(order, i+1)
			order[i], order[j] = order[j], order[i]
		}
	}
	visit([4]int{0, 1, 2, 3}, 0)
	return out
}

func applyUpgradeWaits(actions []resolve.PkgAction, mask int) [][2]int {
	var edges [][2]int
	for j := range actions {
		actions[j].Prerequisites = nil
		for i := 0; i < j; i++ {
			if mask&1 != 0 {
				edges = append(edges, [2]int{i, j})
				actions[j].Prerequisites = append(actions[j].Prerequisites, resolve.ActionIdentity(actions[i]))
			}
			mask >>= 1
		}
	}
	return edges
}

func safeUpgradeOrders(branch string, actions []resolve.PkgAction, orders [][4]int, edges [][2]int) bool {
next:
	for _, times := range orders {
		for _, edge := range edges {
			if times[edge[0]] > times[edge[1]] {
				continue next
			}
		}
		pos := map[string]int{}
		for i, a := range actions {
			pos[a.Atom.CP()] = times[i]
		}
		client := pos["cat/client"]
		if client < pos["cat/lib"] {
			continue
		} // lib-1 is still installed
		newReady, extraReady := pos["cat/new"] < client, pos["cat/extra"] < client
		valid := false
		switch branch {
		case "cat/new":
			valid = newReady
		case "( cat/new cat/extra )":
			valid = newReady && extraReady
		case "( cat/new !!cat/extra )":
			valid = newReady && !extraReady
		case "!!cat/extra":
			valid = !extraReady
		}
		if !valid {
			return false
		}
	}
	return true
}

// A replacement cannot wait for its own removal phases. The old instance
// is still present at pkg_preinst, even in a one-action plan.
func TestPMSReplacementBlock(t *testing.T)     { checkReplacementBlock(t, resolve.StrictnessPMS) }
func TestRelaxedReplacementBlock(t *testing.T) { checkReplacementBlock(t, resolve.StrictnessPortage) }

func checkReplacementBlock(t *testing.T, mode resolve.Strictness) {
	// Keep the per-EAPI result used by the published PMS evidence manifest.
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, noHooks := range []bool{false, true} {
				name := "with-hooks"
				if noHooks {
					name = "without-hooks"
				}
				t.Run(name, func(t *testing.T) {
					g := resolve.NewDepGraph()
					old := g.AddVersionFromRepository("cat/client", "1", "0", "0", true, nil, "amd64", "test")
					old.InstalledEAPI, old.InstalledDepsKnown = api, true
					next := g.AddVersionFromRepository("cat/client", "2", "0", "0", false, nil, "amd64", "test")
					next.EAPI, next.DependencyMetadataKnown = api, true
					targets := []string{"=cat/client-2"}
					cfg := resolve.DefaultResolveConfig()
					cfg.Strictness = mode
					cfg.Update = true
					old.InstalledNoRemovalHooks = noHooks
					old.InstalledRdepend = "|| ( !!=cat/client-2 cat/absent )"
					got, err := resolve.Resolve(g, targets, cfg)
					if err != nil || len(got.Install) != 1 {
						t.Fatalf("resolution: %v %+v", err, got)
					}
					if got.Verified {
						t.Error("approved an in-place replacement blocked by its predecessor")
					}
					f, p, err := Freeze(g, got, Options{Strictness: mode, Targets: targets, DomainsAliasToRoot: true})
					if err != nil {
						t.Fatal(err)
					}
					if checked := planvalidate.ValidatePlanImpact(f, p); checked.Valid || !slices.ContainsFunc(checked.Violations, func(v planvalidate.Violation) bool { return v.Kind == "removal-phase-order" }) {
						t.Errorf("missing conflict: %+v", checked)
					}
				})
			}
		})
	}
}

// Both auditors must derive necessity from the packages, even if a supplied
// plan explicitly serializes every worker in an unsafe order.
func TestProviderLossNeedsARealCycle(t *testing.T) {
	for _, tc := range []struct {
		name, old, a, b, z   string
		pms, portage, forced bool
	}{
		{"unnecessary", "=cat/a-1", "", "", "", true, true, false},
		{"deferrable", "=cat/a-1", "=cat/b-2", "=cat/a-2", "", false, true, false},
		{"alternative", "|| ( =cat/a-1 =cat/z-1 )", "", "=cat/a-2", "", true, true, false},
		{"reversed choice", "|| ( =cat/z-1 =cat/a-1 )", "", "=cat/a-2", "", true, true, false},
		{"mixed blocker", "|| ( !!cat/z =cat/a-1 )", "", "=cat/a-2 =cat/z-2", "", false, false, false},
		{"transitive", "=cat/a-1", "", "=cat/z-2", "=cat/a-2", false, true, true},
	} {
		for _, mode := range []resolve.Strictness{resolve.StrictnessPMS, resolve.StrictnessPortage} {
			t.Run(tc.name+"/"+string(mode), func(t *testing.T) {
				g := resolve.NewDepGraph()
				targets := []string{"=cat/a-2", "=cat/b-2", "=cat/z-2"}
				for cp, run := range map[string]string{"cat/a": tc.a, "cat/b": tc.b, "cat/z": tc.z} {
					if tc.name != "mixed blocker" || cp != "cat/z" {
						old := g.AddVersionFromRepository(cp, "1", "0", "1", true, nil, "amd64", "test")
						old.InstalledEAPI, old.InstalledDepsKnown = "8", true
						if cp == "cat/b" {
							old.InstalledRdepend = tc.old
						}
					}
					v := g.AddVersionFromRepository(cp, "2", "0", "2", false, nil, "amd64", "test")
					v.EAPI, v.DependencyMetadataKnown, v.Rdepend = "8", true, run
				}
				cfg := resolve.DefaultResolveConfig()
				cfg.Update, cfg.Strictness = true, mode
				r, err := resolve.Resolve(g, targets, cfg)
				if err != nil || len(r.Install) != 3 {
					t.Fatalf("resolve: %v %+v", err, r)
				}
				want, forced := tc.pms, false
				if mode == resolve.StrictnessPortage {
					want, forced = tc.portage, tc.forced
				}
				if r.Verified != want || (len(r.Warnings) > 0) != forced {
					t.Fatalf("generated plan: %v %v", r.Conflicts, r.Warnings)
				}
				check := func(steps []resolve.PkgAction, want bool) {
					t.Helper()
					replay, err := resolve.VerifyTransaction(g, steps, nil, cfg)
					if err != nil {
						t.Fatal(err)
					}
					f, p, err := Freeze(g, replay, Options{Strictness: mode, Targets: targets, DomainsAliasToRoot: true})
					if err != nil {
						t.Fatal(err)
					}
					independent := planvalidate.ValidatePlanImpact(f, p)
					if replay.Verified != want || independent.Valid != want {
						t.Fatalf("want %v, replay %v %v, independent %v %v", want, replay.Verified, replay.Conflicts, independent.Valid, independent.Violations)
					}
				}
				if want {
					check(r.Install, true)
				}
				byCP := map[string]resolve.PkgAction{}
				for _, a := range r.Install {
					a.Prerequisites = nil
					byCP[a.Atom.CP()] = a
				}
				a, b, z := byCP["cat/a"], byCP["cat/b"], byCP["cat/z"]
				z.Prerequisites = []string{resolve.ActionIdentity(a)}
				b.Prerequisites = []string{resolve.ActionIdentity(z)}
				check([]resolve.PkgAction{a, z, b}, forced)
				if tc.name == "alternative" || tc.name == "reversed choice" {
					z.Prerequisites = nil
					b.Prerequisites = []string{resolve.ActionIdentity(a)}
					check([]resolve.PkgAction{a, b, z}, false)
				}
			})
		}
	}
}
