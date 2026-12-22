package resolve

import (
	"slices"
	"strings"
	"testing"
)

func TestPMSPhaseOrder(t *testing.T)     { checkPhaseOrder(t, StrictnessPMS) }
func TestRelaxedPhaseOrder(t *testing.T) { checkPhaseOrder(t, StrictnessPortage) }

func checkPhaseOrder(t *testing.T, mode Strictness) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, class := range []string{"DEPEND", "BDEPEND", "IDEPEND", "RDEPEND"} {
				if api == "7" && class == "IDEPEND" {
					continue
				}
				t.Run(class, func(t *testing.T) {
					g := makeGraph()
					app := pkg(g, "cat/app", "1", "0", "0", false, nil)
					provider := pkg(g, "cat/tool", "1", "0", "0", false, nil)
					app.EAPI, provider.EAPI = api, api
					app.Pdepend = "cat/tool"
					switch class {
					case "DEPEND":
						app.Depend = "cat/tool"
					case "BDEPEND":
						app.Bdepend = "cat/tool"
					case "IDEPEND":
						app.Idepend = "cat/tool"
					case "RDEPEND":
						app.Rdepend = "cat/tool"
					}
					cfg := strictnessConfig(mode)
					result, err := Resolve(g, []string{"cat/app"}, cfg)
					if err != nil || !result.Verified || len(result.Install) != 2 {
						t.Fatalf("failed to resolve: %v %+v", err, result)
					}
					first, second := result.Install[0], result.Install[1]
					if first.Atom.CP() != "cat/tool" || !slices.Contains(second.Prerequisites, ActionIdentity(first)) {
						t.Errorf("%s must precede PDEPEND preference: %v", class, collectCPV(result.Install))
					}
					var tool, owner PkgAction
					for _, action := range result.Install {
						action.Prerequisites = nil
						if action.Atom.CP() == "cat/tool" {
							tool = action
						} else {
							owner = action
						}
					}
					for _, steps := range [][]PkgAction{{owner, tool}, {tool, owner}} {
						check, err := VerifyTransaction(g, steps, nil, cfg)
						if err != nil || check.Verified || !strings.Contains(strings.Join(check.Conflicts, " "), class) {
							t.Errorf("unsafe %s replay: %v err=%v conflicts=%v", class, collectCPV(steps), err, check.Conflicts)
						}
					}
					owner.Prerequisites = []string{ActionIdentity(tool)}
					check, err := VerifyTransaction(g, []PkgAction{tool, owner}, nil, cfg)
					if err != nil || !check.Verified {
						t.Fatalf("rejects correct barrier: %v %v", err, check.Conflicts)
					}
				})
			}
		})
	}
}

func TestPMSDependencyCycle(t *testing.T)     { checkDependencyCycle(t, StrictnessPMS) }
func TestRelaxedDependencyCycle(t *testing.T) { checkDependencyCycle(t, StrictnessPortage) }

func checkDependencyCycle(t *testing.T, mode Strictness) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, kind := range []string{"runtime", "build", "mixed", "old", "alternative", "partial-alternative"} {
				t.Run(kind, func(t *testing.T) {
					g := makeGraph()
					a := pkg(g, "cat/a", "2", "0", "0", false, nil)
					b := pkg(g, "cat/b", "2", "0", "0", false, nil)
					a.EAPI, b.EAPI = api, api
					a.Rdepend, b.Rdepend = "cat/b", "cat/a"
					want := api == "7" || mode == StrictnessPortage
					switch kind {
					case "build":
						a.Bdepend, b.Depend = a.Rdepend, b.Rdepend
						a.Rdepend, b.Rdepend = "", ""
						want = false
					case "mixed":
						a.Depend, a.Rdepend = "cat/b", ""
					case "old":
						pkg(g, "cat/a", "1", "0", "0", true, nil).InstalledEAPI = api
						want = true
					case "alternative", "partial-alternative":
						pkg(g, "cat/c", "1", "0", "0", true, nil).InstalledEAPI = api
						b.Rdepend = "|| ( ( cat/c || ( cat/missing cat/a ) ) cat/a )"
						if kind == "alternative" {
							b.Rdepend = "|| ( ( cat/c || ( cat/missing cat/c ) ) cat/a )"
							want = true
						}
					}
					cfg := strictnessConfig(mode)
					cfg.Update = true
					result, err := Resolve(g, []string{"=cat/a-2", "=cat/b-2"}, cfg)
					if err != nil || result.Verified != want || len(result.Install) != 2 {
						t.Fatalf("want verified %t, order %v: %v %v", want, collectCPV(result.Install), result.Conflicts, err)
					}
					if want && (kind == "old" || kind == "alternative" || kind == "mixed") && result.Install[0].Atom.CP() != "cat/b" {
						t.Fatalf("available bootstrap ignored: %v", collectCPV(result.Install))
					}
					if !want && !strings.Contains(strings.Join(result.Conflicts, " "), "DEPEND") {
						t.Fatalf("missing phase diagnostic: %v", result.Conflicts)
					}
				})
			}
		})
	}
}

// A syntactically present back edge in an impossible alternative cannot
// turn an ordinary RDEPEND into a circular one.
func TestPMSFalseCycle(t *testing.T)     { checkFalseCycle(t, StrictnessPMS) }
func TestRelaxedFalseCycle(t *testing.T) { checkFalseCycle(t, StrictnessPortage) }

func checkFalseCycle(t *testing.T, mode Strictness) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			g := makeGraph()
			a := pkg(g, "cat/a", "1", "0", "0", false, nil)
			b := pkg(g, "cat/b", "1", "0", "0", false, nil)
			pkg(g, "cat/c", "1", "0", "0", true, nil).InstalledEAPI = api
			a.EAPI, b.EAPI = api, api
			a.Rdepend = "cat/b"
			b.Rdepend = "|| ( cat/c ( cat/a cat/missing ) )"
			cfg := strictnessConfig(mode)
			plan, err := Resolve(g, []string{"cat/a"}, cfg)
			if err != nil || !plan.Verified || len(plan.Install) != 2 {
				t.Fatalf("resolve: %v %+v", err, plan)
			}
			for i := range plan.Install {
				plan.Install[i].Prerequisites = nil
			}
			check, err := VerifyTransaction(g, plan.Install, nil, cfg)
			if err != nil || check.Verified || !strings.Contains(strings.Join(check.Conflicts, " "), "RDEPEND") {
				t.Fatalf("missing barrier for non-circular dependency: %v %v", err, check.Conflicts)
			}
		})
	}
}
