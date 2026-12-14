package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/vdb"
)

func effortFixture(count int) (graph.ResolverNodes, resolve.ResolveConfig) {
	cfg := resolve.DefaultResolveConfig()
	cfg.CompleteGraph, cfg.ExplicitReinstall, cfg.Oneshot, cfg.Pretend = true, true, true, true
	cfg.PortageConfig = &portage.Config{MakeConf: map[string]string{"ARCH": "amd64"}, ACCEPT_KEYWORDS: []string{"amd64"}, ACCEPT_LICENSE: []string{"*"}}
	app := &metadata.PackageMetadata{Repository: "gentoo", Category: "cat", Package: "app", Version: "1", SLOT: "0", EAPI: "8", KEYWORDS: "amd64", LICENSE: "MIT"}
	nodes := graph.ResolverNodes{"cat/app": {AvailableVersions: []*metadata.PackageMetadata{app}}}
	for i := 0; i < count; i++ {
		leaf := *app
		leaf.Package, leaf.IUSE, leaf.RDEPEND = fmt.Sprintf("leaf%d", i), "ssl", ""
		nodes["cat/"+leaf.Package] = &graph.PkgNode{AvailableVersions: []*metadata.PackageMetadata{&leaf}}
		app.RDEPEND += " cat/" + leaf.Package + "[ssl]"
	}
	return nodes, cfg
}

func TestAdaptiveRepairBeyondThreeEntries(t *testing.T) {
	nodes, cfg := effortFixture(5)
	p, err := solveRepairs(context.Background(), nodes, []string{"cat/app"}, cfg, repairPlan{})
	if err != nil || !p.Verified || !p.Search.Escalated || p.Search.Effort != "deep" || len(p.Changes) != 5 || len(p.Stages) != 1 || len(p.Stages[0].Actions) != 6 || len(cfg.PortageConfig.PackageUseRules) != 0 {
		t.Fatalf("expected a conditional repair with all five entries, verified=%v attempts=%d changes=%v err=%v", p.Verified, p.Attempts, p.Changes, err)
	}
}

func ladderFixture(top int) (graph.ResolverNodes, resolve.ResolveConfig) {
	_, cfg := effortFixture(0)
	old := vdb.Package{Category: "cat", Package: "tool", Version: "1", Slot: "0", EAPI: "8", Repository: "gentoo"}
	node := &graph.PkgNode{InstalledVersions: []vdb.Package{old}}
	for i := 2; i <= top; i++ {
		m := old.Metadata()
		m.Version, m.KEYWORDS = fmt.Sprint(i), "amd64"
		if i > 2 {
			m.BDEPEND = fmt.Sprintf(">=cat/tool-%d", i-1)
		}
		node.AvailableVersions = append(node.AvailableVersions, m)
	}
	return graph.ResolverNodes{"cat/tool": node}, cfg
}

func TestEffortArguments(t *testing.T) {
	for _, args := range [][]string{{"--effort", "deep", "plan", "cat/app"}, {"plan", "--effort=deep", "cat/app"}, {"plan", "cat/app", "--effort", "deep"}} {
		ctx, got, err := commandEffort(t.Context(), "rescue", args)
		if err != nil || !slices.Equal(got, []string{"plan", "cat/app"}) || effortFor(ctx).budget != deepSearch || effortFor(ctx).adaptive {
			t.Fatalf("%v: %v %v", args, got, err)
		}
	}
	for _, args := range [][]string{{"--effort"}, {"plan", "--effort="}, {"apply", "--effort", "unknown"}, {"--effort=normal", "--effort", "quick"}, {"work", "--effort=quick"}, {"plan", "--binary", "--effort", "deep"}, {"cache", "--effort", "deep"}} {
		if _, _, err := commandEffort(t.Context(), "rescue", args); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}

func withEffort(ctx context.Context, b effortBudget) context.Context {
	return context.WithValue(ctx, effortKey{}, effortSettings{budget: b})
}

func TestEffortLimitsAndLadders(t *testing.T) {
	for _, tc := range []struct {
		b    effortBudget
		top  int
		want bool
	}{
		{quickSearch, 3, false}, {normalSearch, 3, true}, {normalSearch, 4, false}, {deepSearch, 4, true}, {deepSearch, 5, false}, {exhaustiveSearch, 5, true}, {exhaustiveSearch, 7, false},
	} {
		t.Run(fmt.Sprintf("%s-to-%d", tc.b.name, tc.top), func(t *testing.T) {
			nodes, cfg := ladderFixture(tc.top)
			p, err := solveRepairs(withEffort(t.Context(), tc.b), nodes, []string{fmt.Sprintf("=cat/tool-%d", tc.top)}, cfg, repairPlan{})
			if err != nil || p.Verified != tc.want || p.Attempts > tc.b.attempts || p.Search.Escalated || p.Search.Effort != tc.b.name {
				t.Fatalf("verified=%v attempts=%d problems=%v err=%v", p.Verified, p.Attempts, p.Problems, err)
			}
			if !p.Verified && len(p.Stages) > 0 || p.Verified && len(p.Stages) != tc.top-1 {
				t.Fatalf("unexpected stages: %+v", p.Stages)
			}
			for i, stage := range p.Stages {
				if len(stage.Actions) != 1 || stage.Actions[0].CPV != fmt.Sprintf("cat/tool-%d", i+2) {
					t.Fatalf("invalid intermediate %v", stage.Actions)
				}
			}
			if nodes["cat/tool"].InstalledVersions[0].Version != "1" {
				t.Fatal("projected state escaped")
			}
		})
	}
}

func TestEffortRankedPolicyAlternatives(t *testing.T) {
	nodes, cfg := effortFixture(2)
	app := nodes["cat/app"].AvailableVersions[0]
	app.IUSE, app.REQUIRED_USE, app.RDEPEND = "large small", "^^ ( large small )", "large? ( cat/leaf0 cat/leaf1 ) small? ( cat/leaf0 )"
	p, err := solveRepairs(withEffort(t.Context(), deepSearch), nodes, []string{"cat/app"}, cfg, repairPlan{})
	if err != nil || !p.Verified || !slices.Equal(p.Changes, []string{"package.use cat/app small"}) || len(p.Search.Alternatives) != 1 || p.Search.Alternatives[0].Actions != 3 || p.Search.Reason == "" {
		t.Fatalf("expected cheaper second solution, got %+v %+v %v", p, p.Search, err)
	}
	var out strings.Builder
	p.printSearch(&out)
	if !strings.Contains(out.String(), "Fewer package actions") || !strings.Contains(out.String(), "package.use cat/app large") {
		t.Fatal(out.String())
	}
}

type cancelOnVerified struct {
	cancel context.CancelFunc
	strings.Builder
}

func (w *cancelOnVerified) Write(b []byte) (int, error) {
	if strings.Contains(string(b), "Best verified repair") {
		w.cancel()
	}
	return w.Builder.Write(b)
}

func TestEffortInterruptRetainsReviewOnly(t *testing.T) {
	nodes, cfg := effortFixture(5)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	w := &cancelOnVerified{cancel: cancel}
	ctx = context.WithValue(ctx, effortKey{}, effortSettings{budget: deepSearch, progress: w})
	p, err := solveRepairs(ctx, nodes, []string{"cat/app"}, cfg, repairPlan{})
	if err != nil || !p.Verified || !p.interrupted() || len(p.Stages) != 1 || !strings.Contains(w.String(), "Comparing policy changes") {
		t.Fatalf("%v %v %v", p.Search, w.String(), err)
	}
	q, err := solveRepairs(ctx, nodes, []string{"cat/app"}, cfg, repairPlan{})
	if err != context.Canceled || q.Verified || len(q.Stages) != 0 {
		t.Fatalf("canceled before solving: %+v %v", q, err)
	}
}

func TestEffortProfileAndApproval(t *testing.T) {
	nodes, cfg := effortFixture(5)
	cfg.PortageConfig.UseMask = []string{"ssl"}
	p, err := solveRepairs(withEffort(t.Context(), exhaustiveSearch), nodes, []string{"cat/app"}, cfg, repairPlan{})
	if err != nil || p.Verified || len(p.Stages) > 0 {
		t.Fatalf("ignored forced limitation: %v %v", p, err)
	}
	approval := rescueFixture()
	approval.Search = &repairSearchReport{Effort: "normal"}
	a, err := approval.digest()
	if err != nil {
		t.Fatal(err)
	}
	approval.Search.Effort = "deep"
	b, err := approval.digest()
	if err != nil || a == b {
		t.Fatal("approval did not bind effort")
	}
}

func TestEffortPolicyChecks(t *testing.T) {
	if consistentEdits([]string{"package.use cat/lib ssl", "package.use cat/lib threads -ssl"}) {
		t.Fatal("conflicting USE lines accepted")
	}
	nodes, cfg := effortFixture(5)
	nodes["cat/broken"] = &graph.PkgNode{InstalledVersions: []vdb.Package{{Category: "cat", Package: "broken", Repository: "gentoo", Version: "1", Slot: "0", EAPI: "8", RDepend: "cat/gone"}}}
	p, err := solveRepairs(withEffort(t.Context(), deepSearch), nodes, []string{"cat/app"}, cfg, repairPlan{})
	if err != nil || p.Verified || len(p.Stages) > 0 || !strings.Contains(strings.Join(p.Limits, " "), "cat/broken") {
		t.Fatalf("missing retained package rejection: %+v %v", p, err)
	}
}

func TestEffortRankDowngrades(t *testing.T) {
	a := repairStrategy{Actions: 5, Changes: []string{"package.use cat/app feature"}}
	b := repairStrategy{Actions: 1, Downgrades: []string{"cat/app:0 2 -> 1"}}
	if rankRepair(a, b) >= 0 || rankRepair(b, a) <= 0 || !strings.Contains(repairReason(a, b), "downgrades") {
		t.Fatal("failed to prioritize avoiding a downgrade")
	}
}

func BenchmarkRescueEffort(b *testing.B) {
	for _, budget := range []effortBudget{quickSearch, normalSearch, deepSearch, exhaustiveSearch} {
		b.Run(budget.name, func(b *testing.B) {
			for _, scenario := range []string{"direct", "one-use", "five-use", "two-stage", "three-stage", "four-stage", "masked-use"} {
				b.Run(scenario, func(b *testing.B) {
					count := map[string]int{"one-use": 1, "five-use": 5, "masked-use": 1}[scenario]
					top := map[string]int{"two-stage": 3, "three-stage": 4, "four-stage": 5}[scenario]
					nodes, cfg := effortFixture(count)
					targets := []string{"cat/app"}
					if top > 0 {
						nodes, cfg = ladderFixture(top)
						targets = []string{fmt.Sprintf("=cat/tool-%d", top)}
					}
					if scenario == "masked-use" {
						cfg.PortageConfig.UseMask = []string{"ssl"}
					}
					ctx := withEffort(b.Context(), budget)
					want := scenario != "masked-use" && top <= budget.stages+1 && count <= max(budget.edits, budget.grouped)
					var result repairPlan
					for b.Loop() {
						p, err := solveRepairs(ctx, nodes, targets, cfg, repairPlan{})
						if err != nil || p.Verified != want || p.Attempts > budget.attempts {
							b.Fatalf("unexpected result: %v %v", p, err)
						}
						result = p
					}
					b.ReportMetric(float64(result.Attempts), "attempts")
					b.ReportMetric(float64(len(result.Changes)), "edits")
					b.ReportMetric(float64(len(result.Stages)), "stages")
				})
			}
		})
	}
}

func TestEffortOnlyReducesDependencyRebuilds(t *testing.T) {
	nodes, cfg := effortFixture(0)
	var pkgs []vdb.Package
	for _, name := range []string{"app", "lib"} {
		old := vdb.Package{Category: "cat", Package: name, Version: "1", Repository: "gentoo", EAPI: "8", Slot: "0"}
		if name == "app" {
			old.RDepend = ">=cat/lib-2"
		}
		v := old.Metadata()
		v.Version, v.KEYWORDS = "2", "amd64"
		nodes["cat/"+name] = &graph.PkgNode{InstalledVersions: []vdb.Package{old}, AvailableVersions: []*metadata.PackageMetadata{v}}
		pkgs = append(pkgs, old)
	}
	for _, payload := range []bool{false, true} {
		s := repairScenario{automatic: true, nodes: nodes, pkgs: pkgs, cfg: cfg, needs: map[string]bool{"cat/app-1": true, "cat/lib-1": true}, payload: map[string]bool{"cat/app-1": payload, "cat/lib-1": true}}
		p, err := s.plan(withEffort(t.Context(), deepSearch))
		if err != nil || !p.Verified || len(p.Stages) != 1 {
			t.Fatalf("plan failed %v %v", err, p)
		}
		if payload && len(p.Stages[0].Actions) != 2 {
			t.Fatalf("dropped damaged owner: %v", p.Stages[0].Targets)
		}
		if !payload && (!slices.Equal(p.Stages[0].Targets, []string{"cat/lib:0"}) || len(p.Search.Alternatives) != 1) {
			t.Fatalf("expected one provider action: %v %v", p.Stages[0].Targets, p.Search)
		}
	}
}

func TestEffortCannotApproveInterruptedOrConditionalPlans(t *testing.T) {
	for _, kind := range []string{"interrupted", "conditional", "incomplete"} {
		p := rescueFixture()
		switch kind {
		case "interrupted":
			p.Search = &repairSearchReport{Effort: "deep", Stopped: context.Canceled.Error()}
		case "conditional":
			p.Changes = []string{"package.use cat/app ssl"}
		case "incomplete":
			p.Complete = false
		}
		var err error
		p.Digest, err = p.digest()
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		if _, err := savePlanDocument("review", dir, data); err != nil {
			t.Fatal(err)
		}
		if _, err := reviewedRescueDigest("", "review", dir); err == nil {
			t.Fatalf("accepted %s plan", kind)
		}
	}
}

func TestQuickEffortDoesNotExpandInstallAdvice(t *testing.T) {
	g, cfg := previewChoiceGraph("mgr? ( dev/a[ssl] dev/b[ssl] )")
	targets := []string{"app/client"}
	blocked, err := resolve.Resolve(g, targets, cfg)
	if err == nil || blocked == nil {
		t.Fatal("expected conflict")
	}
	for _, level := range []string{"quick", "normal", "deep", "exhaustive"} {
		ctx, args, err := commandEffort(t.Context(), "install", []string{"--effort=" + level, targets[0]})
		if err != nil || !slices.Equal(args, targets) {
			t.Fatalf("request changed: %v %v", args, err)
		}
		main, extra := combinedPreviews(ctx, g, args, cfg, blocked)
		if main == nil || (extra == nil) != (level == "quick") || blocked.Verified {
			t.Fatalf("%s advice: %v %v", level, main, extra)
		}
	}
}
