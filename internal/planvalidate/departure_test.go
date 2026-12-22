package planvalidate

import "testing"

func TestPMSRemovalAvailability(t *testing.T)     { checkRemovalAvailability(t, "pms") }
func TestRelaxedRemovalAvailability(t *testing.T) { checkRemovalAvailability(t, "portage") }

func checkRemovalAvailability(t *testing.T, mode string) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			old := pkg("cat/client-1", map[string]string{"RDEPEND": "flag? ( =cat/lib-1 )"})
			old.EAPI, old.Use, old.IUse = api, map[string]bool{"flag": true}, map[string]bool{"flag": true}
			client := pkg("cat/client-2", nil)
			lib := pkg("cat/lib-2", nil)
			for _, p := range []*Package{&client, &lib} {
				p.EAPI, p.Authority = api, AuthorityEvaluated
			}
			f := Fixture{Schema: SchemaVersion, Request: Request{Operation: "update", Targets: []string{"cat/client", "cat/lib"}, Strictness: mode}, Installed: []Package{old, pkg("cat/lib-1", nil), pkg("cat/other-1", nil)}, Available: []Package{client, lib}, DomainsAliasToRoot: true}
			a := Action{ID: "client", Kind: ActionInstall, Package: client, Replaces: old.CPV}
			b := Action{ID: "lib", Kind: ActionInstall, Package: lib, Replaces: "cat/lib-1"}
			check := func(label string, want bool, steps ...Action) {
				t.Helper()
				result := ValidatePlanImpact(f, Plan{Schema: SchemaVersion, Actions: steps, Decisions: testDecisionLedger(t, steps)})
				if result.Valid != want || !want && !hasViolation(result, "removal-phase-order") {
					t.Errorf("%s: want valid=%v got %+v", label, want, result)
				}
			}
			check("parallel", false, a, b)
			check("reversed", false, b, a)
			b.Prerequisites = []string{"client"}
			check("protected", true, a, b)
			b.Prerequisites = nil
			old.Use["flag"] = false
			check("disabled", true, b, a)
			old.Dependencies["RDEPEND"] = "|| ( =cat/lib-1 cat/other )"
			check("alternative", true, b, a)
			old.Dependencies["RDEPEND"] = "|| ( =cat/lib-1 ( cat/other cat/missing ) )"
			check("incomplete alternative", false, b, a)
			old.Dependencies["RDEPEND"] = "|| ( =cat/lib-1 ( =cat/lib-2 !!=cat/lib-2 ) )"
			a.Prerequisites = []string{"lib"}
			check("replacement also blocked", false, b, a) // the plan alone cannot justify losing lib
			old.Dependencies["RDEPEND"] = "|| ( =cat/lib-1 ( =cat/lib-2 !!cat/absent ) )"
			check("absent blocker", true, b, a)
			a.Prerequisites = nil
			old.Dependencies["RDEPEND"] = "!!=cat/lib-2"
			check("parallel blocked arrival", false, a, b)
			b.Prerequisites = []string{"client"}
			check("delayed blocked arrival", true, a, b)
			b.Prerequisites = nil
			old.Dependencies["RDEPEND"] = "cat/lib"
			check("compatible", true, b, a)
			old.Dependencies["RDEPEND"] = "cat/missing"
			check("existing damage", true, b, a)
		})
	}
}
