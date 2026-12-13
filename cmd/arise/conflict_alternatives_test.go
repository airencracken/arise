package main

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
)

func TestValidateConflictAlternativesReResolvesAndIndependentlyValidates(t *testing.T) {
	graph := resolve.NewDepGraph()
	consumer := graph.AddVersion("x11-misc/redshift", "1", "0", "0", false, map[string]bool{"gtk": true}, "amd64")
	consumer.Rdepend = "gtk? ( dev-libs/libdbusmenu[gtk3] )"
	library := graph.AddVersion("dev-libs/libdbusmenu", "1", "0", "0", false, map[string]bool{"gtk3": false}, "amd64")
	consumer.IUse = "gtk"
	library.IUse = "gtk3"
	for _, version := range []*resolve.VersionInfo{consumer, library} {
		version.Repository = "gentoo"
		version.EAPI = "8"
		version.DependencyMetadataKnown = true
	}

	cfg := resolve.DefaultResolveConfig()
	cfg.PortageConfig = &portage.Config{MakeConf: map[string]string{"ARCH": "amd64"}, ACCEPT_KEYWORDS: []string{"amd64"}}
	result, err := resolve.Resolve(graph, []string{"x11-misc/redshift"}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	validateConflictAlternatives(context.Background(), graph, []string{"x11-misc/redshift"}, cfg, result)

	if len(result.ConflictDetails) != 1 || len(result.ConflictDetails[0].Alternatives) != 2 {
		t.Fatalf("validated alternatives = %#v", result.ConflictDetails)
	}
	for _, alternative := range result.ConflictDetails[0].Alternatives {
		if !alternative.Validated || alternative.Command == "" {
			t.Fatalf("unvalidated advice escaped: %#v", alternative)
		}
	}
}

func TestConfigWithPackageUseDoesNotMutateSource(t *testing.T) {
	source := &portage.Config{PackageUseRules: []portage.PackageUseRule{{
		Atom: "app-misc/existing", Flags: []string{"feature"},
	}}}
	cloned := configWithPackageUse(source, "dev-libs/library", []string{"gtk3"})
	cloned.PackageUseRules[0].Atom = "changed"

	if source.PackageUseRules[0].Atom != "app-misc/existing" {
		t.Fatalf("source policy was mutated: %#v", source.PackageUseRules)
	}
	if got := cloned.PackageUseRules[1]; got.Atom != "dev-libs/library" || !slices.Equal(got.Flags, []string{"gtk3"}) {
		t.Fatalf("appended policy = %#v", got)
	}
}

func TestExplicitRemovalCandidateRejectsDependencyAndMalformedTargets(t *testing.T) {
	world := &resolve.WorldSet{Entries: []string{"app-misc/world-package", "not an atom"}}
	if !explicitRemovalCandidate([]string{"=x11-misc/redshift-1"}, world, "x11-misc/redshift") {
		t.Fatal("exact direct target was not recognized")
	}
	if !explicitRemovalCandidate(nil, world, "app-misc/world-package") {
		t.Fatal("world target was not recognized")
	}
	if explicitRemovalCandidate([]string{"not an atom"}, world, "dev-libs/transitive") {
		t.Fatal("transitive package was offered as a removal target")
	}
}

func TestTargetsWithoutPackageIsAtomicAndSlotAware(t *testing.T) {
	source := []string{"=x11-misc/redshift-1", "dev-python/pyxdg", "@world"}
	got := targetsWithoutPackage(source, "x11-misc/redshift")
	if !slices.Equal(got, []string{"dev-python/pyxdg", "@world"}) {
		t.Fatalf("filtered targets = %v", got)
	}
	if source[0] != "=x11-misc/redshift-1" {
		t.Fatalf("source targets mutated: %v", source)
	}
}

func TestExactInstalledRemovalRejectsAmbiguousSlots(t *testing.T) {
	graph := resolve.NewDepGraph()
	first := graph.AddVersionFromRepository("dev-libs/library", "1", "1", "1", true, nil, "amd64", "gentoo")
	first.Installed = true
	if removal, ok := exactInstalledRemoval(graph, "dev-libs/library"); !ok ||
		removal.Atom.String() != "=dev-libs/library-1" || removal.Slot != "1" {
		t.Fatalf("exact removal = %#v, %t", removal, ok)
	}
	second := graph.AddVersionFromRepository("dev-libs/library", "2", "2", "2", true, nil, "amd64", "gentoo")
	second.Installed = true
	if _, ok := exactInstalledRemoval(graph, "dev-libs/library"); ok {
		t.Fatal("ambiguous slotted removal was accepted")
	}
}

func TestResolutionChoicesShowRequesterAndOnlyVerifiedAdvice(t *testing.T) {
	result := &resolve.ResolveResult{
		Conflicts:       []string{"incompatible versions"},
		DecisionHistory: []resolve.BacktrackDecision{{Kind: "conflict-rewind", From: "app/a", To: "app/b", Key: "virtual/demo"}},
		ConflictDetails: []resolve.ConflictDetail{{Message: "incompatible versions",
			Requirements: []resolve.ConflictRequirement{{Atom: "dev-libs/missing:2", Reason: "dependency of app/client"}},
			Alternatives: []resolve.ConflictAlternative{{Summary: "unverified advice"}, {Summary: "confirmed solution", Validated: true}},
		}},
	}
	var out strings.Builder
	printResolutionChoices(&out, result, resolve.ResolveConfig{Verbose: true, Quiet: true})
	if out.Len() != 0 {
		t.Fatalf("quiet mode: %s", out.String())
	}
	printResolutionChoices(&out, result, resolve.ResolveConfig{Verbose: true})
	for _, want := range []string{"app/a -> app/b", "dependency of app/client", "dev-libs/missing:2", "confirmed solution"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in %s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "unverified advice") {
		t.Fatal("offered unverified advice")
	}
}

func TestJointUsePreview(t *testing.T) {
	g := resolve.NewDepGraph()
	client := g.AddVersion("app/client", "1", "0", "0", false, nil, "amd64")
	client.Rdepend = "dev/a[ssl] dev/b[ssl]"
	for _, cp := range []string{"dev/a", "dev/b"} {
		lib := g.AddVersion(cp, "1", "0", "0", false, map[string]bool{"ssl": false}, "amd64")
		lib.IUse = "ssl"
	}
	for _, node := range g.Packages {
		for _, v := range node.Versions {
			v.EAPI = "8"
			v.Repository = "gentoo"
			v.DependencyMetadataKnown = true
		}
	}
	cfg := resolve.DefaultResolveConfig()
	cfg.PortageConfig = &portage.Config{MakeConf: map[string]string{"ARCH": "amd64"}, ACCEPT_KEYWORDS: []string{"amd64"}}
	targets := []string{"app/client"}
	result, err := resolve.Resolve(g, targets, cfg)
	if err != nil || len(result.ConflictDetails) != 2 {
		t.Fatalf("%v %+v", err, result)
	}
	validateConflictAlternatives(t.Context(), g, targets, cfg, result)
	if result.Verified || len(cfg.PortageConfig.PackageUseRules) != 0 {
		t.Fatal("preview altered policy or approved blocked plan")
	}
	var out strings.Builder
	printResolutionChoices(&out, result, cfg)
	if !strings.Contains(out.String(), "dev/a ssl\n") || !strings.Contains(out.String(), "dev/b ssl\n") || strings.Count(out.String(), "validated alternative") != 1 {
		t.Errorf("missing combined alternative: %s", out.String())
	}
	canceled, stop := context.WithCancel(t.Context())
	stop()
	validateConflictAlternatives(canceled, g, targets, cfg, result)
	for _, d := range result.ConflictDetails {
		if len(d.Alternatives) != 0 {
			t.Fatal("published advice after cancellation")
		}
	}
}

func TestCombinedPreviewRejectsContradictionsAndUnsafeRules(t *testing.T) {
	rules := previewPolicy{flags: map[string]string{}}
	cfg := resolve.DefaultResolveConfig()
	add := func(cp, flag string) bool {
		return rules.extend(&cfg, []resolve.ConflictDetail{{Alternatives: []resolve.ConflictAlternative{{Kind: "package-use", Package: cp, UseChanges: []string{flag}}}}})
	}
	if !add("dev/lib", "ssl") || !add("dev/lib", "ssl") || len(rules.lines) != 1 {
		t.Fatal("duplicate rule not merged")
	}
	if add("dev/lib", "-ssl") || add("dev/lib", "ssl bad") || add("dev/lib\nother/pkg", "ssl") {
		t.Fatal("accepted invalid edits")
	}
}

func TestCombinedPreviewIncludesRequiredUseWithoutChangingOriginalRequest(t *testing.T) {
	g := resolve.NewDepGraph()
	v := g.AddVersion("app/client", "1", "0", "0", false, map[string]bool{"ssl": false}, "amd64")
	v.RequiredUse, v.IUse, v.EAPI, v.Repository, v.DependencyMetadataKnown = "ssl", "ssl", "8", "gentoo", true
	cfg := resolve.DefaultResolveConfig()
	cfg.PortageConfig = &portage.Config{MakeConf: map[string]string{"ARCH": "amd64"}, ACCEPT_KEYWORDS: []string{"amd64"}}
	targets := []string{"app/client"}
	result, err := resolve.Resolve(g, targets, cfg)
	if err == nil || result == nil || len(result.ConflictDetails) != 1 {
		t.Fatal("missing REQUIRED_USE conflict")
	}
	a := combinedPreview(t.Context(), g, targets, cfg, result)
	if a == nil || !a.Validated || !slices.Equal(a.PackageUse, []string{"app/client ssl"}) || a.ActionCount != 1 || !slices.Equal(a.PreviewOptions, []string{"--pretend", "--update", "--complete-graph"}) {
		t.Fatalf("missing policy preview: %+v", a)
	}
	if cfg.Update || cfg.CompleteGraph || result.Verified || len(cfg.PortageConfig.PackageUseRules) > 0 {
		t.Fatal("diagnostic changed the original request")
	}
	cfg.Resume = true
	if a := combinedPreview(t.Context(), g, targets, cfg, result); a != nil {
		t.Fatalf("resume accepted: %+v", a)
	}
	cfg.Resume = false
	v.Rdepend = "dev/missing"
	if a := combinedPreview(t.Context(), g, targets, cfg, result); a != nil {
		t.Fatalf("proposed invalid install: %+v", a)
	}
}

func TestPreviewRuleDisplay(t *testing.T) {
	rules := []string{"dev/a ssl", "dev/b ssl", "dev/c ssl", "dev/d ssl", "dev/e ssl", "dev/f ssl", "dev/g ssl"}
	for _, verbose := range []bool{false, true} {
		var out strings.Builder
		printPreviewRules(&out, rules, verbose)
		if strings.Contains(out.String(), "dev/g ssl") != verbose || strings.Contains(out.String(), "--verbose") == verbose {
			t.Fatal(out.String())
		}
	}
}

func TestGroupedUseConflictsRetainOtherDiagnostics(t *testing.T) {
	r := &resolve.ResolveResult{}
	for _, cp := range []string{"dev/a", "dev/b", "dev/c", "dev/d", "dev/e", "dev/f", "dev/g"} {
		r.Conflicts = append(r.Conflicts, cp)
		r.ConflictDetails = append(r.ConflictDetails, resolve.ConflictDetail{Kind: "use-change", Message: cp})
	}
	r.ConflictDetails[0].Alternatives = []resolve.ConflictAlternative{*previewAdvice("dev/a", 7, nil)}
	var out strings.Builder
	printResolutionChoices(&out, r, resolve.ResolveConfig{})
	if !strings.Contains(out.String(), "7 USE conflicts") || strings.Contains(out.String(), "dev/g") {
		t.Fatal(out.String())
	}
	out.Reset()
	printResolutionChoices(&out, r, resolve.ResolveConfig{Verbose: true})
	if !strings.Contains(out.String(), "dev/g") {
		t.Fatal(out.String())
	}
	r.ConflictDetails[6].Kind = "slot-conflict"
	out.Reset()
	printResolutionChoices(&out, r, resolve.ResolveConfig{})
	if !strings.Contains(out.String(), "dev/g") {
		t.Fatal("lost slot conflict")
	}
}
