package planvalidate

import "testing"

func TestStrictnessPhaseRules(t *testing.T) {
	check := func(label, strictness string, want bool, kind string, f Fixture, steps ...Action) {
		t.Helper()
		f.Request.Strictness = strictness
		result := ValidatePlanImpact(f, Plan{Schema: SchemaVersion, Actions: steps, Decisions: testDecisionLedger(t, steps)})
		if result.Valid != want || !want && !hasViolation(result, kind) {
			t.Errorf("%s %q: want valid=%v got %+v", label, strictness, want, result)
		}
	}
	for _, class := range []string{"RDEPEND", "DEPEND"} {
		a, b := pkg("cat/a-1", map[string]string{class: "cat/b"}), pkg("cat/b-1", map[string]string{class: "cat/a"})
		for _, p := range []*Package{&a, &b} {
			p.EAPI, p.Authority = "8", AuthorityEvaluated
		}
		f := Fixture{Schema: SchemaVersion, Request: Request{Operation: "install", Targets: []string{"cat/a", "cat/b"}}, Available: []Package{a, b}, DomainsAliasToRoot: true}
		first, second := Action{ID: "a", Kind: ActionInstall, Package: a}, Action{ID: "b", Kind: ActionInstall, Package: b, Prerequisites: []string{"a"}}
		check(class+" cycle", "", false, "phase-order", f, first, second)
		check(class+" cycle", "pms", false, "phase-order", f, first, second)
		check(class+" cycle", "portage", class == "RDEPEND", "phase-order", f, first, second)
		check(class+" cycle", "loose", false, "unsupported-strictness", f, first, second)
	}

	old := pkg("cat/client-1", map[string]string{"RDEPEND": "=cat/lib-1"})
	old.EAPI = "8"
	client, lib := pkg("cat/client-2", map[string]string{"RDEPEND": "=cat/lib-2"}), pkg("cat/lib-2", nil)
	for _, p := range []*Package{&client, &lib} {
		p.EAPI, p.Authority = "8", AuthorityEvaluated
	}
	f := Fixture{Schema: SchemaVersion, Request: Request{Operation: "update", Targets: []string{"cat/client", "cat/lib"}}, Installed: []Package{old, pkg("cat/lib-1", nil)}, Available: []Package{client, lib}, DomainsAliasToRoot: true}
	first := Action{ID: "lib", Kind: ActionInstall, Package: lib, Replaces: "cat/lib-1"}
	second := Action{ID: "client", Kind: ActionInstall, Package: client, Replaces: old.CPV, Prerequisites: []string{"lib"}}
	check("departure", "pms", false, "removal-phase-order", f, first, second)
	check("departure", "portage", true, "", f, first, second)
	unordered := second
	unordered.Prerequisites = nil
	client.Dependencies["RDEPEND"] = ""
	check("unordered departure", "portage", false, "removal-phase-order", f, first, unordered)
	client.Dependencies["RDEPEND"] = "=cat/lib-2"
	// The relaxed policy must still reject a missing library.
	second.Prerequisites = nil
	check("broken final state", "portage", false, "unsatisfied-dependency", f, second)
}
