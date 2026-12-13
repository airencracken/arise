package resolve

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/binpkg"
)

func focusedConflictGraph(kind string, noise int) (*DepGraph, []string) {
	g := makeGraph()
	root := pkg(g, "app-misc/client", "1", "0", "0", false, nil)
	first, second := "app-misc/backend-a", "app-misc/backend-b"
	switch kind {
	case "provider":
		root.Rdepend = "virtual/backend"
		g.AddProvider("virtual/backend", first)
		g.AddProvider("virtual/backend", second)
	case "version":
		root.Rdepend = "app-misc/backend"
		first, second = "app-misc/backend", "app-misc/backend"
	default:
		root.Rdepend = "|| ( " + first + " " + second + " )"
	}
	pkg(g, first, "2", "0", "0", false, nil).Rdepend = "app-misc/bridge"
	pkg(g, "app-misc/bridge", "1", "0", "0", false, nil).Rdepend = "=dev-libs/shared-1"
	pkg(g, second, "1", "0", "0", false, nil).Rdepend = "=dev-libs/shared-2"
	for i := range noise {
		cp := fmt.Sprintf("app-misc/noise%d", i)
		root.Rdepend += " " + cp
		pkg(g, cp, "1", "0", "0", false, nil)
		pkg(g, cp, "2", "0", "0", false, nil)
	}
	pkg(g, "dev-libs/shared", "1", "0", "0", false, nil)
	pkg(g, "dev-libs/shared", "2", "0", "0", false, nil)
	return g, []string{"app-misc/client", "=dev-libs/shared-2"}
}

func TestConflictRewindsCauseBeforeUnrelatedChoices(t *testing.T) {
	for _, kind := range []string{"version", "provider", "any-of"} {
		t.Run(kind, func(t *testing.T) {
			g, targets := focusedConflictGraph(kind, 12)
			cfg := DefaultResolveConfig()
			cfg.Backtrack = 1
			result, err := Resolve(g, targets, cfg)
			if err != nil || !result.Verified || result.BacktrackLevel != 1 || len(result.DecisionHistory) != 1 || !strings.Contains(result.DecisionHistory[0].From, "backend") {
				t.Fatalf("wrong rewind: %v verified=%v history=%v conflicts=%v", err, result.Verified, result.DecisionHistory, result.Conflicts)
			}
			if len(result.Install) != 15 || len(result.Uninstall) != 0 {
				t.Fatalf("unexpected plan: %v", collectCPV(result.Install))
			}
			for _, action := range result.Install {
				if strings.Contains(action.Atom.CP(), "noise") && action.Atom.Version.Raw != "2" {
					t.Fatalf("unrelated downgrade: %s", action.Atom)
				}
			}
		})
	}
}

func TestRetainedConsumerCanBePreservedByAlternative(t *testing.T) {
	g := makeGraph()
	pkg(g, "dev-libs/library", "1", "0", "0", true, nil)
	pkg(g, "dev-libs/library", "2", "0", "0", false, nil)
	pkg(g, "app-misc/existing", "1", "0", "0", true, nil).InstalledRdepend = "<dev-libs/library-2"
	pkg(g, "app-misc/existing", "1", "0", "0", false, nil)
	pkg(g, "app-misc/client", "1", "0", "0", false, nil).Rdepend = "|| ( app-misc/first app-misc/second )"
	pkg(g, "app-misc/first", "1", "0", "0", false, nil).Rdepend = ">=dev-libs/library-2"
	pkg(g, "app-misc/second", "1", "0", "0", false, nil)
	cfg := DefaultResolveConfig()
	cfg.DynamicDeps = false
	cfg.Backtrack = 1
	result, err := Resolve(g, []string{"app-misc/client"}, cfg)
	if err != nil || !result.Verified || len(result.Install) != 2 || len(result.Uninstall) != 0 || !strings.Contains(fmt.Sprint(collectCPV(result.Install)), "second") {
		t.Fatalf("error=%v conflicts=%v history=%v install=%v", err, result.Conflicts, result.DecisionHistory, collectCPV(result.Install))
	}
}

func BenchmarkFocusedConflict(b *testing.B) {
	g, targets := focusedConflictGraph("any-of", 6)
	cfg := DefaultResolveConfig()
	cfg.Backtrack = 100
	b.ReportAllocs()
	for b.Loop() {
		result, err := Resolve(g, targets, cfg)
		if err != nil || !result.Verified || len(result.Install) != 9 {
			b.Fatalf("%v %v", err, result.Conflicts)
		}
		b.ReportMetric(float64(result.BacktrackLevel), "rewinds/op")
	}
}

func BenchmarkBinaryPlan(b *testing.B) {
	base := b.TempDir()
	image := b.TempDir()
	if err := os.WriteFile(filepath.Join(image, "data"), []byte("payload"), 0644); err != nil {
		b.Fatal(err)
	}
	g := makeGraph()
	var targets []string
	for i := range 24 {
		name := fmt.Sprintf("demo%d", i)
		path := filepath.Join(base, "app-misc", name, name+"-1-1.gpkg.tar")
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			b.Fatal(err)
		}
		meta := map[string][]byte{"CATEGORY": []byte("app-misc"), "PF": []byte(name + "-1"), "SLOT": []byte("0"), "EAPI": []byte("8")}
		if err := binpkg.CreateGPKG(b.Context(), binpkg.GPKGCreateRequest{Path: path, Basename: name + "-1", ImageRoot: image, Metadata: meta}); err != nil {
			b.Fatal(err)
		}
		pkg(g, "app-misc/"+name, "1", "0", "0", false, nil)
		if i < 12 {
			targets = append(targets, "app-misc/"+name)
		}
	}
	cfg := DefaultResolveConfig()
	cfg.UsePkg, cfg.UsePkgOnly, cfg.BinpkgDir = true, true, base
	b.ReportAllocs()
	for b.Loop() {
		result, err := Resolve(g, targets, cfg)
		if err != nil || !result.Verified || len(result.Install) != len(targets) {
			b.Fatalf("invalid plan: %v", err)
		}
		for _, action := range result.Install {
			if action.MergeType != "binary" || filepath.Base(action.BinaryPath) != action.Atom.Package+"-1-1.gpkg.tar" {
				b.Fatal(action)
			}
		}
	}
}

func TestVerifierDoesNotRetryIndependentChoices(t *testing.T) {
	g := makeGraph()
	pkg(g, "dev-libs/library", "1", "0", "0", true, nil)
	pkg(g, "dev-libs/library", "2", "0", "0", false, nil)
	pkg(g, "app-misc/existing", "1", "0", "0", true, nil).InstalledRdepend = "<dev-libs/library-2"
	pkg(g, "app-misc/existing", "1", "0", "0", false, nil)
	pkg(g, "app-misc/client", "1", "0", "0", false, nil).Rdepend = "app-misc/unrelated"
	pkg(g, "app-misc/unrelated", "1", "0", "0", false, nil)
	pkg(g, "app-misc/unrelated", "2", "0", "0", false, nil)
	cfg := DefaultResolveConfig()
	cfg.Update = true
	cfg.DynamicDeps = false
	result, err := Resolve(g, []string{"app-misc/client", "=dev-libs/library-2"}, cfg)
	if err != nil || result.Verified || len(result.DecisionHistory) != 0 || !strings.Contains(strings.Join(result.Conflicts, " "), "app-misc/existing") {
		t.Fatalf("lost explicit conflict: %v %+v", err, result)
	}
}

func TestRejectedBranchDoesNotLeaveDependencyOrigins(t *testing.T) {
	r := &resolver{}
	r.recordDependencyOrigin("app/leaf", "app/stable", "")
	outer := r.beginTransaction()
	r.recordDependencyOrigin("app/leaf", "app/candidate", "")
	inner := r.beginTransaction()
	r.recordDependencyOrigin("app/leaf", "app/inner", "")
	r.recordDependencyOrigin("app/other", "app/inner", "")
	r.commitTransaction(inner)
	r.rollbackTransaction(outer)
	if len(r.dependencyProvenance) != 1 || len(r.dependencyProvenance["app/leaf"]) != 1 || r.dependencyProvenance["app/leaf"][0].parent != "app/stable" {
		t.Fatalf("stale origins: %v", r.dependencyProvenance)
	}
}

func TestMissingSlottedDependencyKeepsRequesterWithoutGlobalSearch(t *testing.T) {
	g := makeGraph()
	pkg(g, "app-misc/client", "1", "0", "0", false, nil).Rdepend = "dev-libs/missing:2"
	for i := range 100 {
		pkg(g, fmt.Sprintf("dev-libs/other%d", i), "1", "2", "2", false, nil)
	}
	result, err := Resolve(g, []string{"app-misc/client"}, DefaultResolveConfig())
	if err == nil || result == nil || result.Verified || len(result.ConflictDetails) != 1 {
		t.Fatalf("missing dependency: %v %v", err, result)
	}
	d := result.ConflictDetails[0]
	if d.Package != "dev-libs/missing" || d.Slot != "2" || len(d.Requirements) != 1 || d.Requirements[0].Reason != "dependency of app-misc/client" || result.Metrics.CandidateCacheMisses > 4 {
		t.Fatalf("detail=%+v metrics=%+v", d, result.Metrics)
	}
}

func TestParallelReplaysDoNotEvaluateUnreachableBranches(t *testing.T) {
	g := makeGraph()
	client := pkg(g, "app-misc/client", "1", "0", "0", false, nil)
	client.Rdepend = "|| ( app-misc/first app-misc/second app-misc/third app-misc/fourth )"
	for i, name := range []string{"first", "second", "third", "fourth"} {
		candidate := pkg(g, "app-misc/"+name, "1", "0", "0", false, nil)
		if i < 2 {
			candidate.Rdepend = "=dev-libs/shared-1"
		}
	}
	pkg(g, "dev-libs/shared", "1", "0", "0", false, nil)
	pkg(g, "dev-libs/shared", "2", "0", "0", false, nil)
	cfg := DefaultResolveConfig()
	cfg.Backtrack, cfg.Jobs = 2, 4
	result, err := Resolve(g, []string{"app-misc/client", "=dev-libs/shared-2"}, cfg)
	if err != nil || !result.Verified || result.BacktrackLevel != 2 || len(result.BranchEvaluations) != 2 || !strings.Contains(result.BranchEvaluations[1].Option, "third") {
		t.Fatalf("budget 2: %v, evaluations %v", err, result.BranchEvaluations)
	}
}

func TestDirectUseConflictSkipsUnrelatedReplays(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		g := makeGraph()
		app := pkg(g, "app-misc/client", "2", "0", "0", false, map[string]bool{"gui": true})
		app.Rdepend = "gui? ( dev-libs/display[wayland] ) || ( app-misc/noise-a app-misc/noise-b )"
		pkg(g, "dev-libs/display", "1", "0", "0", false, map[string]bool{"wayland": false})
		for _, name := range []string{"a", "b"} {
			pkg(g, "app-misc/noise-"+name, "1", "0", "0", false, nil)
		}
		target := "app-misc/client"
		if fallback {
			target = "app-misc/root"
			pkg(g, target, "1", "0", "0", false, nil).Rdepend = "app-misc/client"
			pkg(g, "app-misc/client", "1", "0", "0", false, nil)
		}
		result, err := Resolve(g, []string{target}, DefaultResolveConfig())
		if err != nil {
			t.Fatal(err)
		}
		if fallback {
			if !result.Verified || len(result.Install) != 2 || !strings.Contains(fmt.Sprint(collectCPV(result.Install)), "app-misc/client-1") {
				t.Fatalf("lost valid target version: %+v %v", result.DecisionHistory, result.Conflicts)
			}
		} else if result.Verified || len(result.DecisionHistory) != 0 || len(result.ConflictDetails) == 0 || result.ConflictDetails[0].Kind != "use-change" {
			t.Errorf("unrelated replay or missing diagnosis: %+v %v", result.DecisionHistory, result.Conflicts)
		}
	}
}
