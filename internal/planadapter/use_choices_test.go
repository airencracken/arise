package planadapter

import (
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/resolve"
)

// PMS 8.2.3–5 count immediate children. An inactive direct conditional
// contributes nothing. An active conditional is one choice even if it
// has several children or all its nested conditionals are inactive.
func TestPMSUseChoices(t *testing.T) {
	runUseChoices(t, nil)
}

func runUseChoices(t *testing.T, emit func(api, expr, use string, allowed bool)) {
	for _, api := range []string{"7", "8", "9"} {
		for _, op := range []struct {
			name, syntax string
			matches      func(int) bool
		}{
			{"any", "||", func(n int) bool { return n >= 1 }},
			{"exactly", "^^", func(n int) bool { return n == 1 }},
			{"at-most", "??", func(n int) bool { return n <= 1 }},
		} {
			t.Run(api+"/"+op.name, func(t *testing.T) {
				for bits := 0; bits < 32; bits++ {
					a, b, c, d, e := bits&1 != 0, bits&2 != 0, bits&4 != 0, bits&8 != 0, bits&16 != 0
					flags := map[string]bool{"a": a, "b": b, "c": c, "d": d, "e": e}
					for _, tc := range []struct {
						terms        string
						trueChildren []bool
					}{
						{"a b !c", []bool{a, b, !c}},
						{"a? ( b !c ) !b? ( d ) e", []bool{a && b && !c, !b && d, e}},
						{"a? ( b ) !c? ( d e )", []bool{a && b, !c && d && e}},
						{"( a b ) ( c !d ) e", []bool{a && b, c && !d, e}},
						{"a? ( b? ( c ) ) d", []bool{a && (!b || c), d}},
						{"( a? ( b ) ) c", []bool{!a || b, c}},
						{"|| ( a b ) ^^ ( c d ) !e", []bool{a || b, c != d, !e}},
						{"?? ( a b ) c? ( d ) !e", []bool{!a || !b, c && d, !e}},
					} {
						n := 0
						for _, matched := range tc.trueChildren {
							if matched {
								n++
							}
						}
						expr, want := op.syntax+" ( "+tc.terms+" )", op.matches(n)
						use := checkUseChoices(t, api, expr, flags, want)
						if emit != nil {
							emit(api, expr, use, want)
						}
					}
				}
			})
		}
	}
}

func checkUseChoices(t *testing.T, api, expr string, flags map[string]bool, want bool) string {
	t.Helper()
	const iuse = "a b c d e"
	var enabled []string
	for _, name := range strings.Fields(iuse) {
		if flags[name] {
			enabled = append(enabled, name)
		}
	}
	use := strings.Join(enabled, " ")
	phaseErr := depstring.CheckPackageRequiredUse(expr, iuse, nil, use)
	if (phaseErr == nil) != want {
		t.Fatalf("%s, USE=%q: expected %v before phase, got %v", expr, use, want, phaseErr)
	}
	owner := planvalidate.Package{CPV: "cat/pkg-1", EAPI: api, Slot: "0", IUseEffectiveKnown: true, IUse: map[string]bool{"a": true, "b": true, "c": true, "d": true, "e": true}, Use: flags, RequiredUse: expr}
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
	return use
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
