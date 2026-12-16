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
