package plancompare

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/airencracken/arise/internal/planvalidate"
)

func TestClassifiedHarnessUsesIndependentFinalStateValidation(t *testing.T) {
	versionOne := planvalidate.Package{
		CPV: "dev-libs/library-1", Slot: "0", Repository: "gentoo",
		Authority: planvalidate.AuthorityEvaluated,
	}
	versionTwo := versionOne
	versionTwo.CPV = "dev-libs/library-2"
	fixture := planvalidate.Fixture{
		Schema:    planvalidate.SchemaVersion,
		Request:   planvalidate.Request{Operation: "install", Targets: []string{">=dev-libs/library-1"}},
		Available: []planvalidate.Package{versionOne, versionTwo},
	}
	arisePlan := planvalidate.Plan{Schema: planvalidate.SchemaVersion, Actions: []planvalidate.Action{{
		Kind: planvalidate.ActionInstall, Package: versionTwo,
	}}}
	portagePlan := planvalidate.Plan{Schema: planvalidate.SchemaVersion, Actions: []planvalidate.Action{{
		Kind: planvalidate.ActionInstall, Package: versionOne,
	}}}
	ariseValidation := planvalidate.ValidateFinalState(fixture, arisePlan)
	portageValidation := planvalidate.ValidateFinalState(fixture, portagePlan)
	arise := AssessmentFromValidation(ariseValidation, planvalidate.ApplyPlan(fixture.Installed, arisePlan).State)
	portage := AssessmentFromValidation(portageValidation, planvalidate.ApplyPlan(fixture.Installed, portagePlan).State)
	result, err := ClassifyFinalStates(arise, portage, ClassificationPolicy{
		PolicyEquivalentIdentities: []string{"dev-libs/library:0"},
	}, []Difference{{Identity: "dev-libs/library:0", Kind: "version"}})
	if err != nil {
		t.Fatal(err)
	}
	if result.Class != ClassValidDivergence || len(result.Differences) != 1 ||
		result.Differences[0].Classification != "policy-equivalent" {
		t.Fatalf("independently valid divergence = %#v", result)
	}

	invalidPortagePlan := planvalidate.Plan{Schema: planvalidate.SchemaVersion}
	invalidPortage := AssessmentFromValidation(
		planvalidate.ValidateFinalState(fixture, invalidPortagePlan),
		planvalidate.ApplyPlan(fixture.Installed, invalidPortagePlan).State,
	)
	result, err = ClassifyFinalStates(arise, invalidPortage, ClassificationPolicy{
		RequiredIdentities: []string{"dev-libs/library:0"},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Class != ClassAriseValidPortageInvalid ||
		len(result.Differences) != 1 || result.Differences[0].Classification != "required" {
		t.Fatalf("invalid Portage state classification = %#v", result)
	}
}

func TestAssessmentComparesOnlyDeclaredUse(t *testing.T) {
	pkg := planvalidate.Package{
		CPV: "dev-libs/library-1", Slot: "0",
		Use:  map[string]bool{"feature": true, "amd64": true},
		IUse: map[string]bool{"feature": true},
	}
	assessment := AssessmentFromValidation(
		planvalidate.ValidationResult{Valid: true},
		planvalidate.State{Packages: []planvalidate.Package{pkg}},
	)
	got := assessment.Packages[0].EffectiveUse
	if len(got) != 1 || !got["feature"] {
		t.Fatalf("effective declared USE = %#v", got)
	}
}

func TestStateUseComparisonIgnoresDifferentImplicitDomains(t *testing.T) {
	got := stateUseMismatches(
		map[string]bool{"feature": true, "elibc_glibc": true},
		map[string]bool{"feature": false, "amd64": true},
	)
	if len(got) != 1 || got[0] != "feature" {
		t.Fatalf("comparable USE mismatches = %v", got)
	}
}

func TestClassifiedAssessmentComparesPredictedCommittedBindings(t *testing.T) {
	provider := planvalidate.Package{
		CPV: "dev-libs/provider-2", Slot: "0", Subslot: "2", Repository: "test",
	}
	repaired := planvalidate.Package{
		CPV: "app-misc/consumer-1", Slot: "0", Repository: "test",
		Dependencies: map[string]string{"RDEPEND": "dev-libs/provider:="},
	}
	stale := repaired
	stale.Dependencies = map[string]string{"RDEPEND": "dev-libs/provider:0/1="}
	validation := planvalidate.ValidationResult{Valid: true}
	left := AssessmentFromValidation(validation, planvalidate.State{Packages: []planvalidate.Package{provider, repaired}})
	right := AssessmentFromValidation(validation, planvalidate.State{Packages: []planvalidate.Package{provider, stale}})
	result, err := ClassifyFinalStates(left, right, ClassificationPolicy{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result.Class != ClassValidDivergence || len(result.Differences) != 1 ||
		result.Differences[0].Kind != "dependency" ||
		len(result.Differences[0].DependencyMismatch) != 1 ||
		result.Differences[0].DependencyMismatch[0] != "RDEPEND" {
		t.Fatalf("committed binding classification = %#v", result)
	}
}

func TestStateDocumentBindsSeparateProviders(t *testing.T) {
	owner := planvalidate.Package{CPV: "app/client-1", Slot: "0", EAPI: "8", Authority: planvalidate.AuthorityEvaluated,
		Dependencies: map[string]string{"DEPEND": "cat/lib:=", "RDEPEND": "cat/lib:=", "BDEPEND": "cat/lib:="}}
	lib := func(version, slot string) planvalidate.Package {
		return planvalidate.Package{CPV: "cat/lib-" + version, Slot: "0", Subslot: slot, EAPI: "8", Authority: planvalidate.AuthorityVDB}
	}
	f := planvalidate.Fixture{Schema: planvalidate.SchemaVersion, Request: planvalidate.Request{Operation: "install", Targets: []string{"app/client"}}, Available: []planvalidate.Package{owner}, Installed: []planvalidate.Package{lib("2", "target")}, Domains: map[string][]planvalidate.Package{planvalidate.DomainSysroot: {lib("1", "target")}, planvalidate.DomainBroot: {lib("3", "host")}}}
	plan := planvalidate.Plan{Schema: planvalidate.SchemaVersion, Actions: []planvalidate.Action{{Kind: planvalidate.ActionInstall, Package: owner}}}
	raw, err := json.Marshal(StateDocument{Schema: StateSchemaVersion, Fixture: f, Plan: plan})
	if err != nil {
		t.Fatal(err)
	}
	assessment, err := DecodeStateDocument(bytes.NewReader(raw))
	if err != nil || !assessment.Valid {
		t.Fatalf("assessment: %+v %v", assessment, err)
	}
	for _, p := range assessment.Packages {
		if p.CP == "app/client" {
			if p.Dependencies["BDEPEND"] != "cat/lib:0/host=" || p.Dependencies["DEPEND"] != "cat/lib:0/target=" || p.Dependencies["RDEPEND"] != "cat/lib:0/target=" {
				t.Errorf("wrong binding roots: %v", p.Dependencies)
			}
			return
		}
	}
	t.Fatal("missing client")
}
