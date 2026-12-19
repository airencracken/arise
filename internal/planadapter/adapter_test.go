package planadapter

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/resolve"
)

func TestFreezeProducesIndependentlyValidUpgrade(t *testing.T) {
	graph, result := upgradeGraph(t)
	fixture, plan, err := Freeze(graph, result, Options{
		Operation: "update", Targets: []string{">=dev-libs/library-2"},
		PackagePolicy: func(cpv, slot, repository string) planvalidate.PackagePolicy {
			return planvalidate.PackagePolicy{
				BaseKeyword: "amd64", LicenseChanges: []string{"MIT"},
				MaskAtom: "=" + cpv, MaskSource: "package.unmask",
			}
		},
		DomainsAliasToRoot: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	validation := planvalidate.ValidateFinalState(fixture, plan)
	if !validation.Valid {
		t.Fatalf("adapted upgrade is invalid: %#v", validation)
	}
	if len(plan.Actions) != 1 || plan.Actions[0].Replaces != "dev-libs/library-1" {
		t.Fatalf("adapted actions = %#v", plan.Actions)
	}
	if len(fixture.Available) != 1 || fixture.Available[0].CPV != "dev-libs/library-2" {
		t.Fatalf("available authority snapshot = %#v", fixture.Available)
	}
	if plan.Actions[0].ID == "" || plan.Actions[0].Package.Policy.Masked ||
		plan.Actions[0].Package.Policy.MaskSource != "package.unmask" {
		t.Fatalf("action identity or policy provenance missing: %#v", plan.Actions[0])
	}
}

func TestFreezeChecksBinaryRuntime(t *testing.T) {
	graph, result := upgradeGraph(t)
	result.Install[0].MergeType = "binary"
	result.Install[0].BinaryRuntime = &binpkg.RuntimeDependencies{
		RDepend: ">=sys-libs/glibc-2.43", IDepend: "sys-libs/libcap", PDepend: "app-misc/post",
	}
	fixture, plan, err := Freeze(graph, result, Options{Operation: "update", DomainsAliasToRoot: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, pkg := range []planvalidate.Package{fixture.Available[0], plan.Actions[0].Package} {
		d := pkg.Dependencies
		if d["RDEPEND"] != ">=sys-libs/glibc-2.43" || d["IDEPEND"] != "sys-libs/libcap" || d["PDEPEND"] != "app-misc/post" {
			t.Fatal("missing concrete binary constraints", d)
		}
	}
	if v := planvalidate.ValidateFinalState(fixture, plan); v.Valid || !strings.Contains(fmt.Sprint(v.Violations), "glibc") {
		t.Fatalf("missing runtime provider passed independent validation: %+v", v)
	}
}

func TestFreezeMutationMissingActionIsRejected(t *testing.T) {
	graph, result := upgradeGraph(t)
	fixture, plan, err := Freeze(graph, result, Options{
		Operation: "update", Targets: []string{">=dev-libs/library-2"},
		DomainsAliasToRoot: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	plan.Actions = nil
	validation := planvalidate.ValidateFinalState(fixture, plan)
	if validation.Valid || !containsViolation(validation, "unsatisfied-request-target") {
		t.Fatalf("missing action mutation accepted: %#v", validation)
	}
}

func TestFreezeDoesNotApplyRepositoryRequiredUseToUnchangedInstalledPackage(t *testing.T) {
	graph := resolve.NewDepGraph()
	installed := graph.AddVersionFromRepository("net-misc/curl", "8.21.0", "0", "0", true,
		map[string]bool{"quic": true, "openssl": true, "curl_ssl_openssl": false}, "amd64", "gentoo")
	installed.Available = true
	installed.DependencyMetadataKnown = true
	installed.EAPI, installed.InstalledEAPI = "8", "8"
	installed.RequiredUse = "quic? ( ^^ ( openssl gnutls ) !mbedtls !rustls http3 ssl ) ssl? ( ^^ ( curl_ssl_gnutls curl_ssl_mbedtls curl_ssl_openssl curl_ssl_rustls ) )"
	installed.InstalledRequiredUse = ""

	fixture, plan, err := Freeze(graph, &resolve.ResolveResult{Verified: true, Verification: resolve.VerificationVerified}, Options{
		Operation: "update", Targets: []string{}, DomainsAliasToRoot: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(fixture.Installed) != 1 || fixture.Installed[0].RequiredUse != "" {
		t.Fatalf("installed package inherited repository REQUIRED_USE: %#v", fixture.Installed)
	}
	if validation := planvalidate.ValidateFinalState(fixture, plan); !validation.Valid {
		t.Fatalf("unchanged installed package rejected against repository REQUIRED_USE: %#v", validation)
	}
}

func TestFreezeValidatesInstalledPackageAgainstInstalledRequiredUse(t *testing.T) {
	graph := resolve.NewDepGraph()
	installed := graph.AddVersionFromRepository("app-misc/example", "1", "0", "0", true,
		map[string]bool{"left": true, "right": true}, "amd64", "gentoo")
	installed.DependencyMetadataKnown = true
	installed.InstalledEAPI = "8"
	installed.InstalledRequiredUse = "^^ ( left right )"
	fixture, plan, err := Freeze(graph, &resolve.ResolveResult{Verified: true, Verification: resolve.VerificationVerified}, Options{DomainsAliasToRoot: true})
	if err != nil {
		t.Fatal(err)
	}
	validation := planvalidate.ValidateFinalState(fixture, plan)
	if validation.Valid || !containsViolation(validation, "required-use-violation") {
		t.Fatalf("invalid installed REQUIRED_USE was not independently detected: %#v", validation)
	}
}

func TestFreezeRejectsSelectedIncompleteMetadata(t *testing.T) {
	graph, result := upgradeGraph(t)
	for _, version := range graph.Packages["dev-libs/library"].Versions {
		if version.Version.Raw == "2" {
			version.DependencyMetadataKnown = false
		}
	}
	fixture, plan, err := Freeze(graph, result, Options{
		Operation: "update", Targets: []string{">=dev-libs/library-2"},
		DomainsAliasToRoot: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	validation := planvalidate.ValidateFinalState(fixture, plan)
	if validation.Valid || !containsViolation(validation, "non-authoritative-package-source") {
		t.Fatalf("incomplete selected metadata accepted: %#v", validation)
	}
}

func TestFreezeIsDeterministicAndDoesNotMutateResolverData(t *testing.T) {
	graph, result := upgradeGraph(t)
	before, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	firstFixture, firstPlan, err := Freeze(graph, result, Options{Operation: "update", Targets: []string{">=dev-libs/library-2"}, DomainsAliasToRoot: true})
	if err != nil {
		t.Fatal(err)
	}
	secondFixture, secondPlan, err := Freeze(graph, result, Options{Operation: "update", Targets: []string{">=dev-libs/library-2"}, DomainsAliasToRoot: true})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(firstFixture, secondFixture) || !reflect.DeepEqual(firstPlan, secondPlan) {
		t.Fatal("adapter output is nondeterministic")
	}
	after, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("adapter mutated resolver result")
	}
}

func TestFreezeInfersReinstallReplacementFromFrozenInstalledState(t *testing.T) {
	graph := resolve.NewDepGraph()
	version := graph.AddVersionFromRepository("dev-perl/Example", "1.0.0", "0", "0", true, nil, "amd64", "gentoo")
	version.Available = true
	version.DependencyMetadataKnown = true
	version.EAPI = "8"
	version.InstalledEAPI = "8"
	selected, err := atom.Parse("dev-perl/Example-1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	result := &resolve.ResolveResult{
		Verified: true, Verification: resolve.VerificationVerified,
		Install: []resolve.PkgAction{{
			Atom: selected, Action: "reinstall", Slot: "0", Subslot: "0", Repository: "gentoo",
		}},
	}
	fixture, plan, err := Freeze(graph, result, Options{
		Operation: "update", Targets: []string{"dev-perl/Example"},
		DomainsAliasToRoot: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Actions) != 1 || plan.Actions[0].Replaces != "dev-perl/Example-1.0.0" {
		t.Fatalf("reinstall replacement = %#v", plan.Actions)
	}
	if validation := planvalidate.ValidateFinalState(fixture, plan); !validation.Valid {
		t.Fatalf("inferred reinstall rejected: %#v", validation)
	}
}

func TestFreezeEvaluatesPackagePolicyOnlyForSelectedActions(t *testing.T) {
	graph, result := upgradeGraph(t)
	extra := graph.AddVersionFromRepository("dev-libs/unused", "1", "0", "0", false, nil, "amd64", "gentoo")
	extra.Available = true
	extra.DependencyMetadataKnown = true
	extra.EAPI = "8"

	var evaluated []string
	fixture, plan, err := Freeze(graph, result, Options{
		Operation: "update", Targets: []string{">=dev-libs/library-2"},
		PackagePolicy: func(cpv, slot, repository string) planvalidate.PackagePolicy {
			evaluated = append(evaluated, cpv)
			return planvalidate.PackagePolicy{BaseKeyword: "amd64", LicenseChanges: []string{"MIT"}}
		},
		DomainsAliasToRoot: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, cpv := range evaluated {
		if cpv != "dev-libs/library-2" {
			t.Fatalf("policy evaluated unselected candidate %q in %v", cpv, evaluated)
		}
	}
	if len(evaluated) == 0 {
		t.Fatal("selected action policy was not frozen")
	}
	if len(fixture.Available) != 1 || fixture.Available[0].CPV != "dev-libs/library-2" {
		t.Fatalf("unselected candidates leaked into authority snapshot: %#v", fixture.Available)
	}
	if validation := planvalidate.ValidateFinalState(fixture, plan); !validation.Valid {
		t.Fatalf("selected policy snapshot is invalid: %#v", validation)
	}
}

func upgradeGraph(t *testing.T) (*resolve.DepGraph, *resolve.ResolveResult) {
	t.Helper()
	graph := resolve.NewDepGraph()
	old := graph.AddVersionFromRepository("dev-libs/library", "1", "0", "0", true, nil, "amd64", "gentoo")
	old.InstalledEAPI = "8"
	old.InstalledUseFlags = map[string]bool{}
	old.DependencyMetadataKnown = true
	next := graph.AddVersionFromRepository("dev-libs/library", "2", "0", "0", false, map[string]bool{"ssl": true}, "amd64", "gentoo")
	next.Available = true
	next.DependencyMetadataKnown = true
	next.EAPI = "8"
	next.IUse = "ssl"
	next.License = "MIT"
	selected, err := atom.Parse("dev-libs/library-2")
	if err != nil {
		t.Fatal(err)
	}
	result := &resolve.ResolveResult{
		Verified: true, Verification: resolve.VerificationVerified,
		Install: []resolve.PkgAction{{
			Atom: selected, Action: "update", Slot: "0", Subslot: "0",
			Repository: "gentoo", UseFlags: map[string]bool{"ssl": true},
			InstalledVersion: "1",
		}},
	}
	return graph, result
}

func containsViolation(result planvalidate.ValidationResult, kind string) bool {
	for _, violation := range result.Violations {
		if violation.Kind == kind {
			return true
		}
	}
	return false
}

func TestFreezePreservesMergeTypeInAuthoritativeEvidence(t *testing.T) {
	for _, mergeType := range []string{"source", "binary"} {
		t.Run(mergeType, func(t *testing.T) {
			graph, result := upgradeGraph(t)
			result.Install[0].MergeType = mergeType
			fixture, plan, err := Freeze(graph, result, Options{Operation: "update", Targets: []string{">=dev-libs/library-2"}, DomainsAliasToRoot: true})
			if err != nil {
				t.Fatal(err)
			}
			if plan.Actions[0].Package.MergeType != mergeType || fixture.Available[0].MergeType != mergeType {
				t.Fatalf("merge type lost: %#v %#v", fixture.Available, plan.Actions)
			}
			encoded, err := json.Marshal(plan)
			if err != nil {
				t.Fatal(err)
			}
			var decoded planvalidate.Plan
			if err := json.Unmarshal(encoded, &decoded); err != nil {
				t.Fatal(err)
			}
			if validation := planvalidate.ValidateFinalState(fixture, decoded); !validation.Valid {
				t.Fatalf("round-trip plan invalid: %#v", validation)
			}
		})
	}
}

func TestPMSExternalMutation(t *testing.T) {
	for _, domain := range []resolve.DependencyDomain{resolve.DomainBROOT, resolve.DomainSYSROOT, resolve.DomainSYSROOT7} {
		for _, remove := range []bool{false, true} {
			graph, result := upgradeGraph(t)
			result.Install[0].Domain = domain
			if remove {
				result.Uninstall = result.Install
				result.Install = nil
			}
			if _, _, err := Freeze(graph, result, Options{}); err == nil || !strings.Contains(err.Error(), string(domain)) {
				t.Errorf("external %s removal=%v: %v", domain, remove, err)
			}
		}
	}
}

func TestFreezeSubslotPolicy(t *testing.T) {
	graph, result := upgradeGraph(t)
	graph.Packages["dev-libs/library"].GetBestVersion().Subslot = "abi"
	result.Install[0].Subslot = "abi"
	fixture, plan, err := Freeze(graph, result, Options{
		Operation: "update", Targets: []string{">=dev-libs/library-2"},
		PackagePolicy: func(cpv, slot, repository string) planvalidate.PackagePolicy {
			return planvalidate.PackagePolicy{BaseKeyword: "arm64", Masked: slot != "0/abi", KeywordChanges: []string{"amd64"}}
		}, DomainsAliasToRoot: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if v := planvalidate.ValidateFinalState(fixture, plan); !v.Valid {
		t.Fatalf("subslot lost before validation: %+v", v)
	}
}
