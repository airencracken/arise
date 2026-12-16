package planadapter

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/gentooling/pmscheck"
)

// PMS 8.2.3–5 count immediate children. An inactive direct conditional
// contributes nothing. An active conditional is one choice even if it
// has several children or all its nested conditionals are inactive.
func TestPMSUseChoices(t *testing.T) {
	runUseChoices(t, nil)
}

func runUseChoices(t *testing.T, emit func(api, expr, use string, allowed bool)) {
	cases := append(pmscheck.UseChoices(), pmscheck.DirectUseChoices()...)
	for _, api := range []string{"7", "8", "9"} {
		for _, op := range []struct{ name, syntax string }{{"any", "||"}, {"exactly", "^^"}, {"at-most", "??"}} {
			t.Run(api+"/"+op.name, func(t *testing.T) {
				count := 0
				for _, tc := range cases {
					if !strings.HasPrefix(tc.Expression, op.syntax) {
						continue
					}
					count++
					checkUseChoices(t, api, tc)
					if emit != nil {
						emit(api, tc.Expression, tc.Use, tc.Want)
					}
				}
				if count != 264 {
					t.Fatalf("got %d choices", count)
				}
			})
		}
	}
}

func checkUseChoices(t *testing.T, api string, tc pmscheck.UseChoice) {
	t.Helper()
	expr, iuse, use, want := tc.Expression, tc.IUSE, tc.Use, tc.Want
	flags := map[string]bool{}
	declared := map[string]bool{}
	for name := range strings.FieldsSeq(iuse) {
		flags[name] = false
		declared[name] = true
	}
	for name := range strings.FieldsSeq(use) {
		flags[name] = true
	}
	phaseErr := depstring.CheckPackageRequiredUse(expr, iuse, nil, use)
	if (phaseErr == nil) != want {
		t.Fatalf("%s, USE=%q: expected %v before phase, got %v", expr, use, want, phaseErr)
	}
	owner := planvalidate.Package{CPV: "cat/pkg-1", EAPI: api, Slot: "0", IUseEffectiveKnown: true, IUse: declared, Use: flags, RequiredUse: expr}
	issues := planvalidate.InstalledFindings([]planvalidate.Package{owner})
	if (len(issues) == 0) != want || len(issues) > 0 && issues[0].Kind != "required-use-violation" {
		t.Fatalf("%s, USE=%q: expected %v at audit, got %v", expr, use, want, issues)
	}
	g := resolve.NewDepGraph()
	v := g.AddVersionFromRepository("cat/pkg", "1", "0", "0", false, flags, "amd64", "test")
	v.EAPI, v.DependencyMetadataKnown, v.IUse, v.RequiredUse = api, true, iuse, expr
	result, err := resolve.Resolve(g, []string{"=cat/pkg-1"}, resolve.DefaultResolveConfig())
	if want && (err != nil || !result.Verified) || !want && (err == nil || !strings.Contains(err.Error(), "REQUIRED_USE")) {
		t.Fatalf("%s, USE=%q: expected %v during resolution, got %v %+v", expr, use, want, err, result)
	}
}

// An enabled conditional participates in the choice even when its only
// nested condition is disabled. An inactive direct alternative cannot.
func TestPMSConditionalAlternative(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, tc := range []struct {
			name, expr string
			ok         bool
		}{
			{"nested", "|| ( on? ( off? ( cat/missing ) ) cat/absent )", true},
			{"negated", "|| ( !off? ( !on? ( cat/missing ) ) cat/absent )", true},
			{"inactive", "|| ( off? ( on? ( cat/missing ) ) cat/absent )", false},
			{"incomplete", "|| ( on? ( off? ( cat/missing ) cat/required ) cat/absent )", false},
			{"nested-any", "|| ( on? ( || ( off? ( cat/missing ) ) ) cat/absent )", false},
			{"all", "|| ( ( off? ( cat/missing ) ) cat/absent )", true},
			{"all-negated", "|| ( ( !on? ( cat/missing ) off? ( cat/other ) ) cat/absent )", true},
			{"all-active", "|| ( ( on? ( cat/missing ) off? ( cat/other ) ) cat/absent )", false},
			{"all-nested-any", "|| ( ( || ( off? ( cat/missing ) ) ) cat/absent )", false},
			{"all-disabled", "|| ( off? ( ( off? ( cat/missing ) ) ) cat/absent )", false},
		} {
			t.Run(api+"/"+tc.name, func(t *testing.T) {
				g := resolve.NewDepGraph()
				flags := map[string]bool{"on": true, "off": false}
				client := g.AddVersionFromRepository("cat/client", "1", "0", "0", false, flags, "amd64", "test")
				client.EAPI, client.DependencyMetadataKnown, client.IUse, client.Rdepend = api, true, "on off", tc.expr
				targets := []string{"cat/client"}
				result, err := resolve.Resolve(g, targets, resolve.DefaultResolveConfig())
				if (err == nil && result.Verified) != tc.ok {
					t.Errorf("resolve %s: want %v, got %v %+v", tc.expr, tc.ok, err, result)
				}
				installed := planvalidate.Package{CPV: "cat/client-1", EAPI: api, Use: flags, Dependencies: map[string]string{"RDEPEND": tc.expr}}
				if issues := planvalidate.InstalledFindings([]planvalidate.Package{installed}); (len(issues) == 0) != tc.ok {
					t.Errorf("audit %s: %+v", tc.expr, issues)
				}
				if err == nil && result.Verified {
					f, p, err := Freeze(g, result, Options{Targets: targets, DomainsAliasToRoot: true})
					if err != nil {
						t.Fatal(err)
					}
					if check := planvalidate.ValidatePlanImpact(f, p); !check.Valid {
						t.Errorf("replay %s: %+v", tc.expr, check)
					}
				}
			})
		}
	}
}

// Exercise each possible installed set. Pin every provider as a target so
// the solver cannot make a false branch true by removing a package.
func TestPMSPackageChoices(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, tc := range []struct {
			name, expr string
			match      func(a, b, c, d bool) bool
		}{
			{"weak", "|| ( !cat/a cat/b )", func(a, b, c, d bool) bool { return !a || b }},
			{"strong", "|| ( !!cat/a cat/b )", func(a, b, c, d bool) bool { return !a || b }},
			{"pairs", "|| ( ( cat/a cat/b ) ( cat/c !cat/d ) )", func(a, b, c, d bool) bool { return a && b || c && !d }},
			{"nested", "|| ( ( cat/a || ( cat/b cat/c ) ) cat/d )", func(a, b, c, d bool) bool { return a && (b || c) || d }},
			{"conditional", "|| ( on? ( cat/a !cat/b ) !on? ( cat/d ) cat/c )", func(a, b, c, d bool) bool { return a && !b || c }},
			{"independent", "|| ( ( || ( cat/a cat/b ) || ( cat/c cat/d ) ) off? ( cat/a ) )", func(a, b, c, d bool) bool { return (a || b) && (c || d) }},
		} {
			t.Run(api+"/"+tc.name, func(t *testing.T) {
				for _, present := range []bool{false, true} {
					for bits := 0; bits < 16; bits++ {
						want := tc.match(bits&1 != 0, bits&2 != 0, bits&4 != 0, bits&8 != 0)
						flags := map[string]bool{"on": true, "off": false}
						installed := []planvalidate.Package{{CPV: "cat/client-1", Slot: "0", EAPI: api, Use: flags, Dependencies: map[string]string{"RDEPEND": tc.expr}}}
						g := resolve.NewDepGraph()
						targets := []string{}
						for i, cp := range []string{"cat/a", "cat/b", "cat/c", "cat/d"} {
							if bits&(1<<i) == 0 {
								continue
							}
							installed = append(installed, planvalidate.Package{CPV: cp + "-1", Slot: "0", EAPI: api})
							v := g.AddVersionFromRepository(cp, "1", "0", "0", present, nil, "amd64", "test")
							v.EAPI, v.DependencyMetadataKnown = api, true
							targets = append(targets, cp)
						}
						client := g.AddVersionFromRepository("cat/client", "1", "0", "0", false, flags, "amd64", "test")
						client.EAPI, client.DependencyMetadataKnown, client.IUse, client.Rdepend = api, true, "on off", tc.expr
						if present {
							if issues := planvalidate.InstalledFindings(installed); (len(issues) == 0) != want {
								t.Errorf("audit %s with %v: want %v, got %+v", tc.expr, targets, want, issues)
							}

							targets = append(targets, "cat/client")
						} else {
							targets = append([]string{"cat/client"}, targets...)
						}
						result, err := resolve.Resolve(g, targets, resolve.DefaultResolveConfig())
						if (err == nil && result.Verified) != want {
							t.Errorf("resolve %s with %v: want %v, got %v", tc.expr, targets, want, err)
						}
						if err == nil && result.Verified {
							f, p, err := Freeze(g, result, Options{Targets: targets, DomainsAliasToRoot: true})
							if err != nil {
								t.Fatal(err)
							}
							if check := planvalidate.ValidatePlanImpact(f, p); !check.Valid {
								t.Errorf("replay %s with %v: %+v", tc.expr, targets, check)
							}
						}
					}
				}
			})
		}
	}
}

// The provider can declare x enabled or disabled, or omit it entirely.
// Defaults apply only in the third case. The caller controls ? and =.
func TestPMSProviderFlags(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, caller := range []bool{false, true} {
				for _, state := range []string{"on", "off", "absent"} {
					for _, fallback := range []string{"", "(+)", "(-)"} {
						known := state != "absent" || fallback != ""
						on := state == "on" || state == "absent" && fallback == "(+)"
						for _, tc := range []struct {
							term string
							want bool
						}{
							{"x" + fallback, known && on},
							{"-x" + fallback, known && !on},
							{"x" + fallback + "=", known && caller == on},
							{"!x" + fallback + "=", known && caller != on},
							{"x" + fallback + "?", !caller || known && on},
							{"!x" + fallback + "?", caller || known && !on},
							{"x" + fallback + "?,!x" + fallback + "?", known && caller == on},
							{"x" + fallback + ",-x" + fallback, false},
						} {
							checkProviderFlags(t, api, caller, state, "cat/lib["+tc.term+"]", tc.want)
						}
					}
				}
			}
		})
	}
}

func checkProviderFlags(t *testing.T, api string, caller bool, state, expr string, want bool) {
	t.Helper()
	owner := planvalidate.Package{CPV: "cat/app-1", Slot: "0", EAPI: api, Use: map[string]bool{"x": caller}, IUse: map[string]bool{"x": true}, IUseEffectiveKnown: true, Dependencies: map[string]string{"RDEPEND": expr}}
	lib := planvalidate.Package{CPV: "cat/lib-1", Slot: "0", EAPI: api, Use: map[string]bool{}, IUse: map[string]bool{}, IUseEffectiveKnown: true}
	iuse := ""
	if state != "absent" {
		iuse = "x"
		lib.IUse["x"] = true
		lib.Use["x"] = state == "on"
	}
	if issues := planvalidate.InstalledFindings([]planvalidate.Package{owner, lib}); (len(issues) == 0) != want {
		t.Errorf("audit %s caller=%t provider=%s: want %v, got %v", expr, caller, state, want, issues)
	}
	g := resolve.NewDepGraph()
	app := g.AddVersionFromRepository("cat/app", "1", "0", "0", false, owner.Use, "amd64", "test")
	app.EAPI, app.DependencyMetadataKnown, app.Rdepend, app.IUse = api, true, expr, "x"
	provider := g.AddVersionFromRepository("cat/lib", "1", "0", "0", false, lib.Use, "amd64", "test")
	provider.EAPI, provider.DependencyMetadataKnown, provider.IUse = api, true, iuse
	targets := []string{"cat/app"}
	result, err := resolve.Resolve(g, targets, resolve.DefaultResolveConfig())
	if (err == nil && result.Verified) != want {
		t.Errorf("resolve %s caller=%t provider=%s: want %v, got %v", expr, caller, state, want, err)
	}
	if err == nil && result.Verified {
		f, p, err := Freeze(g, result, Options{Targets: targets, DomainsAliasToRoot: true})
		if err != nil {
			t.Fatal(err)
		}
		if check := planvalidate.ValidatePlanImpact(f, p); !check.Valid {
			t.Errorf("replay %s caller=%t provider=%s: %+v", expr, caller, state, check)
		}
	}
}

// A saved plan must remain valid under independent replay. Change both
// copies of the selection so a simple authority mismatch cannot catch it.
func TestPMSUseReplay(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, mode := range []string{"install", "nodeps", "build-only"} {
			t.Run(api+"/"+mode, func(t *testing.T) {
				g := resolve.NewDepGraph()
				v := g.AddVersionFromRepository("cat/pkg", "1", "0", "0", false, map[string]bool{"a": false, "b": false, "c": false}, "amd64", "test")
				v.EAPI, v.DependencyMetadataKnown, v.IUse, v.RequiredUse = api, true, "a b c", "^^ ( ( a? ( b ) ) c )"
				targets := []string{"cat/pkg"}
				result, err := resolve.Resolve(g, targets, resolve.DefaultResolveConfig())
				if err != nil || !result.Verified {
					t.Fatalf("resolve: %v", err)
				}
				opts := Options{Targets: targets, DomainsAliasToRoot: true, ImplicitIUSE: []string{}, BuildOnly: mode == "build-only"}
				if mode == "nodeps" {
					opts.PartialMode = mode
				}
				f, p, err := Freeze(g, result, opts)
				if err != nil {
					t.Fatal(err)
				}
				data, err := json.Marshal(p)
				if err != nil {
					t.Fatal(err)
				}
				var saved planvalidate.Plan
				if err := json.Unmarshal(data, &saved); err != nil {
					t.Fatal(err)
				}
				if len(f.Available) != 1 || len(saved.Actions) != 1 || saved.Actions[0].Package.RequiredUse != v.RequiredUse {
					t.Fatalf("lost action or assertion: %s", data)
				}
				check := func(want string) {
					t.Helper()
					for _, validate := range []func(planvalidate.Fixture, planvalidate.Plan) planvalidate.ValidationResult{planvalidate.ValidateFinalState, planvalidate.ValidatePlanImpact} {
						got := validate(f, saved)
						if got.Valid != (want == "") || want != "" && !containsViolation(got, want) {
							t.Fatalf("want %q: %+v", want, got)
						}
					}
				}
				check("")
				for _, pkg := range []*planvalidate.Package{&saved.Actions[0].Package, &f.Available[0]} {
					pkg.Use["c"] = true
				}
				check("required-use-violation")
				for _, pkg := range []*planvalidate.Package{&saved.Actions[0].Package, &f.Available[0]} {
					pkg.RequiredUse = "a? ( undeclared )"
				}
				check("invalid-required-use")
			})
		}
	}
}
