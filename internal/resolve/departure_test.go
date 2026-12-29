package resolve

import (
	"slices"
	"strings"
	"testing"
)

func TestPMSDeparture(t *testing.T)     { checkDeparture(t, StrictnessPMS) }
func TestRelaxedDeparture(t *testing.T) { checkDeparture(t, StrictnessPortage) }

func checkDeparture(t *testing.T, mode Strictness) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, tc := range []struct {
				name, expr string
				protect    bool
			}{
				{"version", "=cat/lib-1", true},
				{"binding", "cat/lib:0/1=", true},
				{"flags", "enabled? ( cat/lib[ssl] )", true},
				{"inactive", "!enabled? ( =cat/lib-1 )", false},
				{"compatible", ">=cat/lib-1", false},
				{"alternative", "|| ( ( =cat/lib-1 cat/helper ) cat/helper )", false},
				{"partial", "|| ( =cat/lib-1 ( cat/helper cat/missing ) )", true},
				{"broken", "cat/missing", false},
			} {
				t.Run(tc.name, func(t *testing.T) {
					g := makeGraph()
					for _, cp := range []string{"cat/lib", "cat/zclient", "cat/helper"} {
						old := pkg(g, cp, "1", "0", "1", true, map[string]bool{"enabled": true, "ssl": true})
						old.InstalledEAPI, old.InstalledDepsKnown = api, true
						if cp == "cat/helper" {
							continue
						}
						v := pkg(g, cp, "2", "0", "2", false, map[string]bool{"enabled": false, "ssl": false})
						v.EAPI, v.DependencyMetadataKnown = api, true
						if cp == "cat/zclient" {
							old.InstalledRdepend = tc.expr
						}
					}
					cfg := strictnessConfig(mode)
					cfg.Update = true
					plan, err := Resolve(g, []string{"=cat/lib-2", "=cat/zclient-2"}, cfg)
					if err != nil || !plan.Verified || len(plan.Install) != 2 {
						t.Fatalf("resolution: %v %+v", err, plan)
					}
					first, last := plan.Install[0], plan.Install[1]
					if tc.protect && (first.Atom.CP() != "cat/zclient" || !slices.Contains(last.Prerequisites, ActionIdentity(first))) {
						t.Errorf("lost removal provider: %v waits %v", collectCPV(plan.Install), last.Prerequisites)
					}
					if !tc.protect && len(last.Prerequisites) > 0 {
						t.Errorf("unnecessary wait: %v", last.Prerequisites)
					}
					first.Prerequisites, last.Prerequisites = nil, nil
					refused := tc.protect
					for _, steps := range [][]PkgAction{{first, last}, {last, first}} {
						check, err := VerifyTransaction(g, steps, nil, cfg)
						if err != nil || check.Verified == refused || refused && !strings.Contains(strings.Join(check.Conflicts, " "), "pkg_prerm") {
							t.Errorf("unprotected replay %v: %v %v", collectCPV(steps), err, check.Conflicts)
						}
					}
				})
			}
		})
	}
}

func TestPMSDepartureConflict(t *testing.T)     { checkDepartureConflict(t, StrictnessPMS) }
func TestRelaxedDepartureConflict(t *testing.T) { checkDepartureConflict(t, StrictnessPortage) }

func checkDepartureConflict(t *testing.T, mode Strictness) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, none := range []bool{false, true} {
				g := makeGraph()
				pkg(g, "cat/lib", "1", "0", "1", true, nil).InstalledEAPI = api
				pkg(g, "cat/lib", "2", "0", "2", false, nil).EAPI = api
				old := pkg(g, "cat/client", "1", "0", "0", true, nil)
				old.InstalledEAPI, old.InstalledRdepend, old.InstalledNoRemovalHooks = api, "cat/lib:0/1=", none
				next := pkg(g, "cat/client", "2", "0", "0", false, nil)
				next.EAPI, next.Rdepend = api, ">=cat/lib-2"
				result, err := Resolve(g, []string{"=cat/client-2", "=cat/lib-2"}, strictnessConfig(mode))
				accepted := none || mode == StrictnessPortage
				if err != nil || result.Verified != accepted {
					t.Fatalf("no hooks=%v: %v %+v", none, err, result)
				}
				if warned := strings.Contains(strings.Join(result.Warnings, " "), "removal hooks of cat/client-1"); warned != (accepted && !none) {
					t.Fatalf("no hooks=%v: warnings %v", none, result.Warnings)
				}
				if accepted && result.Install[0].Atom.CP() != "cat/lib" {
					t.Fatal("client must see new provider")
				}
				if !accepted && !strings.Contains(strings.Join(result.Conflicts, " "), "phase order") {
					t.Fatalf("missing conflict: %v", result.Conflicts)
				}
			}
		})
	}
}

// The old hook can use either slot. An arbitrary map order must not change
// the chosen provider, the worker barriers or the approved plan digest.
func TestPMSDepartureSlots(t *testing.T)     { checkDepartureSlots(t, StrictnessPMS) }
func TestRelaxedDepartureSlots(t *testing.T) { checkDepartureSlots(t, StrictnessPortage) }

func checkDepartureSlots(t *testing.T, mode Strictness) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			var signature string
			for trial := 0; trial < 32; trial++ {
				g := makeGraph()
				for _, pair := range [][2]string{{"1", "3"}, {"2", "4"}} {
					pkg(g, "cat/lib", pair[0], pair[0], pair[0], true, nil).InstalledEAPI = api
					pkg(g, "cat/lib", pair[1], pair[0], pair[0], false, nil).EAPI = api
				}
				client := pkg(g, "cat/client", "1", "0", "0", true, nil)
				client.InstalledEAPI, client.InstalledRdepend = api, "<cat/lib-3"
				pkg(g, "cat/client", "2", "0", "0", false, nil).EAPI = api
				result, err := Resolve(g, []string{"=cat/lib-3:1", "=cat/lib-4:2", "=cat/client-2"}, strictnessConfig(mode))
				if err != nil || !result.Verified || len(result.Install) != 3 {
					t.Fatalf("resolution: %v %+v", err, result)
				}
				waits := ""
				for _, act := range result.Install {
					if len(act.Prerequisites) > 0 {
						waits += act.Atom.CPV() + "=" + strings.Join(act.Prerequisites, ",")
					}
				}
				if waits == "" || trial > 0 && waits != signature {
					t.Fatalf("unstable barrier: %q then %q", signature, waits)
				}
				signature = waits
			}
		})
	}
}

func TestPMSUnmergeChoices(t *testing.T)     { checkUnmergeChoices(t, StrictnessPMS) }
func TestRelaxedUnmergeChoices(t *testing.T) { checkUnmergeChoices(t, StrictnessPortage) }

func checkUnmergeChoices(t *testing.T, mode Strictness) {
	for _, api := range []string{"7", "8", "9"} {
		for _, kind := range []string{"alternative", "elf", "cycle", "damaged", "inactive", "hookless", "retained"} {
			t.Run(api+"/"+kind, func(t *testing.T) {
				g := makeGraph()
				var actions []PkgAction
				add := func(cp, ver string, remove bool) *VersionInfo {
					v := pkg(g, cp, ver, "0", "1", true, nil)
					v.InstalledEAPI, v.InstalledDepsKnown = api, true
					if remove {
						actions = append(actions, PkgAction{Atom: mustParse(cp + "-" + ver), Action: "uninstall"})
					}
					return v
				}
				a := add("cat/a", "1", true)
				b := add("cat/b", "1", true)
				add("cat/c", "1", kind != "retained")
				b.InstalledRdepend = "cat/a"
				want := "cat/b-1 cat/a-1 cat/c-1"
				var elf map[string][]string
				switch kind {
				case "cycle":
					a.InstalledRdepend = "cat/b"
				case "alternative":
					a.InstalledRdepend = "|| ( cat/b cat/c )"
				case "elf":
					b.InstalledRdepend = ""
					elf = map[string][]string{"cat/a-1": {"cat/b-1"}}
					a.InstalledRdepend = "|| ( cat/b cat/c )"
				case "damaged":
					b.InstalledRdepend = "=cat/a-1"
					add("cat/a", "2", false)
				case "inactive":
					b.InstalledRdepend = "disabled? ( cat/a )"
					want = "cat/a-1 cat/b-1 cat/c-1"
				case "hookless":
					b.InstalledNoRemovalHooks = true
					want = "cat/a-1 cat/b-1 cat/c-1"
				case "retained":
					b.InstalledRdepend = "|| ( cat/a cat/c )"
					want = "cat/a-1 cat/b-1"
				}
				ordered, err := OrderUninstalls(g, actions, elf)
				if kind == "cycle" {
					if err == nil || !strings.Contains(err.Error(), "cyclic") {
						t.Fatalf("accepted cycle: %v %+v", err, ordered)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				var ids []string
				for _, a := range ordered {
					ids = append(ids, a.Atom.CPV())
				}
				if got := strings.Join(ids, " "); got != want {
					t.Errorf("want %s, got %s", want, got)
				}
				if r, err := VerifyTransaction(g, nil, ordered, strictnessConfig(mode)); err != nil || !r.Verified {
					t.Fatalf("replay: %v %+v", err, r)
				}
			})
		}
	}
}

func TestDepartureCanKeepAnotherSlot(t *testing.T) {
	for _, mode := range []Strictness{StrictnessPMS, StrictnessPortage} {
		for _, required := range []string{"=cat/lib-3:1", "=cat/lib-4:2"} {
			g := makeGraph()
			for _, pair := range [][2]string{{"1", "3"}, {"2", "4"}} {
				pkg(g, "cat/lib", pair[0], pair[0], pair[0], true, nil).InstalledEAPI = "8"
				pkg(g, "cat/lib", pair[1], pair[0], pair[0], false, nil).EAPI = "8"
			}
			old := pkg(g, "cat/client", "1", "0", "0", true, nil)
			old.InstalledEAPI, old.InstalledRdepend = "8", "<cat/lib-3"
			client := pkg(g, "cat/client", "2", "0", "0", false, nil)
			client.EAPI, client.Depend = "8", required
			r, err := Resolve(g, []string{"=cat/lib-3:1", "=cat/lib-4:2", "=cat/client-2"}, strictnessConfig(mode))
			if err != nil || !r.Verified || len(r.Warnings) > 0 || len(r.Install) != 3 || r.Install[1].Atom.CP() != "cat/client" {
				t.Errorf("%s %s: %v %v %v", mode, required, err, r.Conflicts, r.Warnings)
			}
		}
	}
}

func TestVimRemovalWarningDistinguishesInstalledNeedFromIncomingCore(t *testing.T) {
	g := makeGraph()
	for _, cp := range []string{"app-editors/vim", "app-editors/vim-core"} {
		old := pkg(g, cp, "9.2.1275", "0", "0", true, nil)
		old.InstalledEAPI, old.InstalledDepsKnown = "8", true
		next := pkg(g, cp, "9.2.1342", "0", "0", false, nil)
		next.EAPI, next.DependencyMetadataKnown = "8", true
		if cp == "app-editors/vim" {
			old.InstalledRdepend = "~app-editors/vim-core-9.2.1275"
			next.Depend = "~app-editors/vim-core-9.2.1342"
			next.Rdepend = next.Depend
		}
	}
	cfg := strictnessConfig(StrictnessPortage)
	cfg.Update, cfg.Deep, cfg.NewUse = true, true, true
	plan, err := Resolve(g, []string{"app-editors/vim"}, cfg)
	if err != nil || !plan.Verified || len(plan.Install) != 2 || plan.Install[0].Atom.CP() != "app-editors/vim-core" {
		t.Fatalf("expected a verified core-first upgrade: %v %+v", err, plan)
	}
	const want = "The removal hooks of app-editors/vim-9.2.1275 may need ~app-editors/vim-core-9.2.1275. This plan installs app-editors/vim-core-9.2.1342 first."
	if !slices.Equal(plan.Warnings, []string{want}) {
		t.Fatalf("misleading Vim warning: %v", plan.Warnings)
	}
}
