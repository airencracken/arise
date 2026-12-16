package planvalidate

import (
	"fmt"
	"testing"
)

func TestPredictCommittedStateBindsSelectedProviderSubslot(t *testing.T) {
	provider := pkg("dev-libs/provider-2", nil)
	provider.Slot, provider.Subslot = "0", "2"
	consumer := pkg("app-misc/consumer-1", map[string]string{
		"RDEPEND": "feature? ( dev-libs/provider:= )",
	})
	consumer.Authority = AuthorityEvaluated
	consumer.Use, consumer.IUse = map[string]bool{"feature": true}, map[string]bool{"feature": true}
	input := State{Packages: []Package{consumer, provider}}

	predicted, err := PredictCommittedState(input)
	if err != nil {
		t.Fatal(err)
	}
	var got string
	for _, candidate := range predicted.Packages {
		if candidate.CPV == consumer.CPV {
			got = candidate.Dependencies["RDEPEND"]
		}
	}
	if got != "feature? ( dev-libs/provider:0/2= )" {
		t.Fatalf("predicted binding = %q", got)
	}
	if input.Packages[0].Dependencies["RDEPEND"] != "feature? ( dev-libs/provider:= )" {
		t.Fatal("prediction mutated its input")
	}
}

func TestPredictCommittedStateSelectsBestProviderAndFailsClosedOnTie(t *testing.T) {
	first := pkg("dev-libs/provider-1", nil)
	first.Slot, first.Subslot = "0", "1"
	second := pkg("dev-libs/provider-2", nil)
	second.Slot, second.Subslot = "1", "2"
	consumer := pkg("app-misc/consumer-1", map[string]string{"RDEPEND": "dev-libs/provider:="})
	consumer.Authority = AuthorityEvaluated
	predicted, err := PredictCommittedState(State{Packages: []Package{consumer, first, second}})
	if err != nil {
		t.Fatal(err)
	}
	if got := predicted.Packages[0].Dependencies["RDEPEND"]; got != "dev-libs/provider:1/2=" {
		t.Fatalf("best provider binding = %q", got)
	}
	tied := second
	tied.CPV, tied.Repository = first.CPV, "other"
	if _, err := PredictCommittedState(State{Packages: []Package{consumer, first, tied}}); err == nil {
		t.Fatal("tied best built-slot provider accepted")
	}
}

func TestPredictCommittedStatePreservesLegacyVDBExpressionsButRejectsEvaluatedOnes(t *testing.T) {
	legacy := pkg("app-misc/legacy-1", map[string]string{"RDEPEND": "${DEPEND}"})
	legacy.Authority = AuthorityVDB
	predicted, err := PredictCommittedState(State{Packages: []Package{legacy}})
	if err != nil || predicted.Packages[0].Dependencies["RDEPEND"] != "${DEPEND}" {
		t.Fatalf("legacy VDB expression = %#v, %v", predicted, err)
	}
	legacy.Authority = AuthorityEvaluated
	if _, err := PredictCommittedState(State{Packages: []Package{legacy}}); err == nil {
		t.Fatal("malformed evaluated dependency expression accepted")
	}
}

func TestValidateCommittedStateDetectsIdentityUseDependencyAndAtomicityMutations(t *testing.T) {
	base := pkg("app-misc/consumer-1", map[string]string{"RDEPEND": "dev-libs/provider:0/2="})
	base.Subslot = "1"
	base.Use, base.IUse = map[string]bool{"feature": true}, map[string]bool{"feature": true}
	predicted := State{Packages: []Package{base}}
	if result := ValidateCommittedState(predicted, predicted); !result.Valid {
		t.Fatalf("identical committed state rejected: %#v", result)
	}
	emptyMetadata := cloneJSON(t, predicted)
	emptyMetadata.Packages[0].Dependencies["DEPEND"] = "  "
	if result := ValidateCommittedState(predicted, emptyMetadata); !result.Valid {
		t.Fatalf("empty dependency metadata representation rejected: %#v", result)
	}
	tests := []struct {
		name string
		edit func(*State)
		kind string
	}{
		{"missing", func(state *State) { state.Packages = nil }, "missing-actual-package"},
		{"unexpected", func(state *State) {
			extra := base
			extra.CPV = "app-misc/extra-1"
			state.Packages = append(state.Packages, extra)
		}, "unexpected-actual-package"},
		{"version", func(state *State) { state.Packages[0].CPV = "app-misc/consumer-2" }, "actual-package-identity-mismatch"},
		{"subslot", func(state *State) { state.Packages[0].Subslot = "2" }, "actual-package-identity-mismatch"},
		{"repository", func(state *State) { state.Packages[0].Repository = "other" }, "actual-package-identity-mismatch"},
		{"use", func(state *State) { state.Packages[0].Use["feature"] = false }, "actual-use-mismatch"},
		{"binding", func(state *State) { state.Packages[0].Dependencies["RDEPEND"] = "dev-libs/provider:0/1=" }, "actual-dependency-mismatch"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			actual := cloneJSON(t, predicted)
			test.edit(&actual)
			result := ValidateCommittedState(predicted, actual)
			if result.Valid || !hasViolation(result, test.kind) {
				t.Fatalf("mutation accepted: %#v", result)
			}
			if predicted.Packages[0].CPV != base.CPV ||
				predicted.Packages[0].Dependencies["RDEPEND"] != base.Dependencies["RDEPEND"] {
				t.Fatal("comparison mutated predicted state")
			}
		})
	}
}

func TestCommittedImplicitSubslot(t *testing.T) {
	a := pkg("dev-db/sqlite-3", nil)
	a.Slot = "3"
	b := a
	for _, sub := range []string{"3", "4"} {
		b.Subslot = sub
		got := ValidateCommittedState(State{Packages: []Package{a}}, State{Packages: []Package{b}})
		if got.Valid != (sub == "3") {
			t.Fatalf("subslot %s: %+v", sub, got)
		}
	}
}

func TestPMSInactiveSlotBinding(t *testing.T) {
	provider := pkg("dev-libs/provider-1", nil)
	provider.Slot, provider.Subslot = "0", "1"
	consumer := pkg("app-misc/consumer-1", map[string]string{"RDEPEND": "ssl? ( dev-libs/provider:= ) !ssl? ( dev-libs/provider:= )"})
	consumer.Authority = AuthorityEvaluated
	consumer.Use = map[string]bool{"ssl": true}
	predicted, err := PredictCommittedState(State{Packages: []Package{consumer, provider}})
	if err != nil {
		t.Fatal(err)
	}
	if got := predicted.Packages[0].Dependencies["RDEPEND"]; got != "ssl? ( dev-libs/provider:0/1= ) !ssl? ( dev-libs/provider:= )" {
		t.Fatalf("binding: %s", got)
	}
}

func TestPMSPredictedSlotBinding(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			owner := pkg("app/consumer-1", map[string]string{"RDEPEND": "ssl? ( cat/lib:= )"})
			owner.Authority, owner.EAPI, owner.Use = AuthorityEvaluated, api, map[string]bool{"ssl": true}
			provider := pkg("cat/lib-1", nil)
			provider.EAPI = api
			for _, slot := range []string{"", "0/1", "invalid slot", "3"} {
				provider.Slot = slot
				got, err := PredictCommittedState(State{Packages: []Package{owner, provider}})
				if slot == "3" {
					if err != nil || got.Packages[0].Dependencies["RDEPEND"] != "ssl? ( cat/lib:3/3= )" {
						t.Errorf("implicit subslot: %+v %v", got, err)
					}
				} else if err == nil {
					t.Errorf("accepted invalid slot %q", slot)
				}
			}
			if _, err := PredictCommittedState(State{Packages: []Package{owner}}); err == nil {
				t.Error("accepted missing provider")
			}
			owner.Use["ssl"] = false
			if _, err := PredictCommittedState(State{Packages: []Package{owner}}); err != nil {
				t.Errorf("inactive operator: %v", err)
			}
		})
	}
}

// Fix the number of bindings while varying the size of the installed set.
func BenchmarkPredictBindings(b *testing.B) {
	for _, size := range []int{128, 1292} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			var in State
			for i := 0; i < size-32; i++ {
				lib := pkg(fmt.Sprintf("dev-libs/lib%d-1", i), nil)
				lib.EAPI = "8"
				in.Packages = append(in.Packages, lib)
			}
			for j := 0; j < 32; j++ {
				dep := fmt.Sprintf("dev-libs/lib%d:=", j)
				app := pkg(fmt.Sprintf("app/client%d-1", j), map[string]string{"DEPEND": dep, "RDEPEND": dep})
				app.EAPI, app.Authority = "8", AuthorityEvaluated
				in.Packages = append(in.Packages, app)
			}
			b.ReportAllocs()
			for b.Loop() {
				out, err := PredictCommittedState(in)
				if err != nil || len(out.Packages) != size || out.Packages[0].Dependencies["RDEPEND"] != "dev-libs/lib0:0/0=" {
					b.Fatal("unexpected prediction", err)
				}
			}
		})
	}
}

func TestPMSBindingRoots(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			owner := pkg("app/client-1", map[string]string{"RDEPEND": "cat/lib:=", "DEPEND": "cat/lib", "BDEPEND": "cat/tool:="})
			owner.EAPI, owner.Authority = api, AuthorityEvaluated
			root := pkg("cat/lib-4", nil)
			root.EAPI, root.Subslot = api, "runtime"
			build := pkg("cat/lib-3", nil)
			build.EAPI, build.Subslot = api, "build"
			tool := pkg("cat/tool-1", nil)
			tool.EAPI, tool.Subslot = api, "host"
			domain := DomainSysroot
			if api == "7" {
				domain = DomainSysroot7
			}
			f := Fixture{Schema: SchemaVersion, Request: Request{Operation: "install", Targets: []string{"app/client"}}, Available: []Package{owner}, Installed: []Package{root}, Domains: map[string][]Package{DomainBroot: {tool}, DomainSysroot: {root}}}
			f.Domains[domain] = []Package{build}
			plan := Plan{Schema: SchemaVersion, Actions: []Action{{Kind: ActionInstall, Package: owner}}}
			check := func(label string, want bool) {
				t.Helper()
				got := ValidatePlanImpact(f, plan)
				if got.Valid != want {
					t.Errorf("%s: want valid %t, got %+v", label, want, got)
				}
			}
			check("different ABI", false)
			compatible := root
			compatible.CPV = "cat/lib-2"
			compatible.Subslot = "build"
			f.Installed = []Package{compatible}
			check("same ABI, different versions", true)
			f.Installed = []Package{root}
			owner.Dependencies["RDEPEND"] = "off? ( cat/lib:= )"
			owner.IUse = map[string]bool{"off": true}
			f.Available[0], plan.Actions[0].Package = owner, owner
			check("inactive binding", true)
			owner.Dependencies["RDEPEND"] = "cat/lib:="
			delete(owner.Dependencies, "DEPEND")
			f.Domains[domain] = nil
			check("missing build provider", false)
			owner.Dependencies["RDEPEND"] = "off? ( cat/lib:= )"
			check("inactive without build provider", true)
			owner.Dependencies["RDEPEND"] = "cat/lib:="
			f.Request.BuildOnly = true
			check("cannot bind an archive against ROOT", false)
			f.Domains[domain] = []Package{build}
			check("archive need not run on ROOT", true)
			owner.Dependencies["IDEPEND"] = "cat/installer:="
			check("installer binding depends on EAPI", api == "7")
			owner.Dependencies["IDEPEND"] = "cat/installer"
			check("ordinary installer can wait", true)
			owner.Dependencies["PDEPEND"] = "cat/lib:="
			check("post dependencies cannot bind", false)
			delete(owner.Dependencies, "PDEPEND")
			owner.Dependencies["RDEPEND"] = "|| ( cat/lib:= cat/other )"
			check("alternative cannot bind", false)
		})
	}
}
