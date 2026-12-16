package planvalidate

import "testing"

func TestPMSPlanAtomGrammar(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			lib := pkg("cat/lib-1", nil)
			lib.EAPI, lib.Subslot = api, "1"
			for _, tc := range []struct {
				class, expr   string
				source, built bool
			}{
				{"IDEPEND", "off?( cat/lib )", api == "7", api == "7"},
				{"DEPEND", "off? ( cat/lib[x]:0 )", false, false},
				{"BDEPEND", "=cat/lib-1.*", false, false},
				{"RDEPEND", "=cat/lib-1*:0/1", true, true},
				{"RDEPEND", "!off? ( cat/lib:0/1= )", false, true},
				{"RDEPEND", "off? ( cat/lib:0/1= )", false, true},
				{"RDEPEND", "off? ( || ( cat/lib:= cat/missing ) )", false, false},
				{"PDEPEND", "off? ( cat/lib:0= )", false, false},
				{"RDEPEND", "off?( cat/lib )", false, false},
				{"RDEPEND", "off? ( cat/lib[x]:0 )", false, false},
				{"RDEPEND", "off? ( >cat/lib-1* )", false, false},
			} {
				for _, binary := range []bool{false, true} {
					owner := pkg("app/client-1", map[string]string{tc.class: tc.expr})
					owner.EAPI, owner.Authority, owner.IUse = api, AuthorityEvaluated, map[string]bool{"off": true}
					want := tc.source
					if binary {
						owner.MergeType = "binary"
						want = tc.built
					}
					f := Fixture{Schema: SchemaVersion, Request: Request{Operation: "install", Targets: []string{"app/client"}}, DomainsAliasToRoot: true, Installed: []Package{lib}, Available: []Package{owner}}
					plan := Plan{Schema: SchemaVersion, Actions: []Action{{Kind: ActionInstall, Package: owner}}}
					if !binary {
						_, err := PredictCommittedState(State{Packages: []Package{owner, lib}})
						if (err == nil) != want {
							t.Errorf("prediction of %s %q: want valid %v, got %v", tc.class, tc.expr, want, err)
						}
					}
					if got := ValidatePlanImpact(f, plan); got.Valid != want || !want && !hasViolation(got, "invalid-dependency-expression") {
						t.Errorf("%s %q binary=%v: want valid %v, got %+v", tc.class, tc.expr, binary, want, got)
					}
				}
			}
		})
	}
}
