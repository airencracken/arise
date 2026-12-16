package planvalidate

import "testing"

func TestBuildOnlyValidatesInstalledBuildToolsWithoutChangingRuntimeState(t *testing.T) {
	for _, class := range []string{"DEPEND", "BDEPEND", "IDEPEND", "RDEPEND", "PDEPEND"} {
		t.Run(class, func(t *testing.T) {
			owner := pkg("app/pkg-2", map[string]string{class: "dev/tool"})
			owner.Authority = AuthorityEvaluated
			owner.EAPI = "8"
			fixture := Fixture{Schema: 1, Request: Request{Operation: "install", Targets: []string{"app/pkg"}, BuildOnly: true}, Available: []Package{owner}, DomainsAliasToRoot: true}
			plan := Plan{Schema: 1, Actions: []Action{{Kind: ActionInstall, Package: owner}}}
			result := ValidatePlanImpact(fixture, plan)
			wantValid := class != "DEPEND" && class != "BDEPEND"
			if result.Valid != wantValid {
				t.Fatalf("valid=%v want %v: %#v", result.Valid, wantValid, result)
			}
			tool := pkg("dev/tool-1", nil)
			tool.Authority = AuthorityEvaluated
			fixture.Available = append(fixture.Available, tool)
			fixture.Request.Targets = append(fixture.Request.Targets, "dev/tool")
			plan.Actions = append(plan.Actions, Action{Kind: ActionInstall, Package: tool})
			if result := ValidatePlanImpact(fixture, plan); result.Valid != wantValid {
				t.Fatalf("building tool must not install it: %#v", result)
			}
			fixture.Installed = []Package{pkg("dev/tool-1", nil)}
			if result := ValidatePlanImpact(fixture, plan); !result.Valid {
				t.Fatalf("installed build tool rejected: %#v", result)
			}
		})
	}
}

func TestBuildOnlyCannotBreakRetainedRuntimeOrBypassAuthority(t *testing.T) {
	old := pkg("dev/lib-1", nil)
	old.Subslot = "1"
	owner := pkg("app/client-1", map[string]string{"RDEPEND": "dev/lib:0/1="})
	next := pkg("dev/lib-2", nil)
	next.Authority = AuthorityEvaluated
	next.Subslot = "2"
	fixture := Fixture{Schema: 1, Request: Request{Operation: "install", Targets: []string{"dev/lib"}, BuildOnly: true}, Installed: []Package{old, owner}, Available: []Package{next}, DomainsAliasToRoot: true}
	plan := Plan{Schema: 1, Actions: []Action{{Kind: ActionInstall, Package: next, Replaces: old.CPV}}}
	if result := ValidatePlanImpact(fixture, plan); !result.Valid {
		t.Fatalf("building library incorrectly replaces installed provider: %#v", result)
	}
	plan.Actions[0].Package.EAPI = "invalid"
	if result := ValidatePlanImpact(fixture, plan); result.Valid {
		t.Fatal("build-only bypassed frozen metadata")
	}
}

func TestBuildOnlyDoesNotWaiveBrokenRequiredUseOnRebuild(t *testing.T) {
	owner := pkg("app/pkg-1", nil)
	owner.RequiredUse = "feature"
	owner.IUse = map[string]bool{"feature": true}
	fixture := Fixture{Schema: 1, Request: Request{Operation: "install", Targets: []string{"app/pkg"}, BuildOnly: true}, Installed: []Package{owner}, DomainsAliasToRoot: true}
	owner.Authority = AuthorityEvaluated
	fixture.Available = []Package{owner}
	result := ValidatePlanImpact(fixture, Plan{Schema: 1, Actions: []Action{{Kind: ActionInstall, Package: owner, Replaces: owner.CPV}}})
	if result.Valid || !hasViolation(result, "required-use-violation") {
		t.Fatalf("invalid build waived as historical defect: %#v", result)
	}
}

func TestPMSArchiveGrammar(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, class := range []string{"RDEPEND", "IDEPEND", "PDEPEND"} {
				for _, expr := range []string{"off? ( cat/lib[ssl]:2 )", "unknown? ( cat/lib )", ">cat/lib-1*", "|| ( )", "cat/lib-1"} {
					app := pkg("cat/app-1", map[string]string{class: expr})
					app.EAPI, app.IUse, app.Authority = api, map[string]bool{"off": true}, AuthorityEvaluated
					f := Fixture{Schema: SchemaVersion, Request: Request{Operation: "install", Targets: []string{"cat/app"}, BuildOnly: true}, Available: []Package{app}, DomainsAliasToRoot: true}
					got := ValidatePlanImpact(f, Plan{Schema: SchemaVersion, Actions: []Action{{Kind: ActionInstall, Package: app}}})
					want := class == "IDEPEND" && api == "7"
					if got.Valid != want || !want && !hasViolation(got, "invalid-dependency-expression") {
						t.Errorf("%s %q: want valid %v, got %+v", class, expr, want, got)
					}
				}
			}
		})
	}
}

// A pre-existing violation on an unrelated installed package must not
// prevent a repair. Rebuilding that package must satisfy its assertion.
func TestPMSUseRecovery(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			old := pkg("app/broken-1", nil)
			old.EAPI, old.RequiredUse = api, "^^ ( ( a? ( b ) ) c )"
			old.IUseEffectiveKnown = true
			old.IUse = map[string]bool{"a": true, "b": true, "c": true}
			old.Use = map[string]bool{"c": true}
			tool := pkg("app/helper-1", nil)
			tool.EAPI, tool.Authority = api, AuthorityEvaluated
			f := Fixture{Schema: SchemaVersion, Request: Request{Operation: "install", Targets: []string{"app/helper"}}, Installed: []Package{old}, Available: []Package{tool}, DomainsAliasToRoot: true}
			p := Plan{Schema: SchemaVersion, Actions: []Action{{Kind: ActionInstall, Package: tool}}}
			if got := ValidateFinalState(f, p); got.Valid || !hasViolation(got, "required-use-violation") {
				t.Fatalf("lost diagnosis: %+v", got)
			}
			if got := ValidatePlanImpact(f, p); !got.Valid || got.PreExisting != 1 {
				t.Fatalf("blocked unrelated repair: %+v", got)
			}
			next := old
			next.Authority = AuthorityEvaluated
			f.Request.Targets = []string{"app/broken"}
			f.Available[0] = next
			p.Actions[0] = Action{Kind: ActionInstall, Package: next, Replaces: old.CPV}
			if got := ValidatePlanImpact(f, p); got.Valid || !hasViolation(got, "required-use-violation") {
				t.Fatalf("waived rebuild: %+v", got)
			}
			next.Use = map[string]bool{}
			f.Available[0], p.Actions[0].Package = next, next
			if got := ValidatePlanImpact(f, p); !got.Valid || got.PreExisting != 0 {
				t.Fatalf("blocked correction: %+v", got)
			}
		})
	}
}
