package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/vdb"
)

func TestAnalysisCLI(t *testing.T) {
	db := cleanupFixture(t)
	*jsonOutput = true
	run := func(cmd string, dst any, args ...string) {
		t.Helper()
		out, rc := captureInfoOutput(t, func() int { return runAnalysis(t.Context(), cmd, args) })
		if err := json.Unmarshal([]byte(out), dst); rc != 0 || err != nil {
			t.Fatalf("%s %v: %d %q %v", cmd, args, rc, out, err)
		}
	}
	var why whyReport
	run("why", &why, "--installed", "cat/old:0")
	if why.Schema != 1 || len(why.Results) != 1 || len(why.Results[0].Runtime) != 1 || why.Results[0].Runtime[0].From != "cat/client-1" {
		t.Fatalf("%+v", why)
	}
	var sim simulation
	run("simulate", &sim, "--remove", "cat/old")
	if !slices.Equal(sim.Changed, []string{"cat/old-1"}) || len(sim.New) != 1 || sim.New[0].Package != "cat/client-1" || len(sim.Risks) != 1 {
		t.Fatalf("%+v", sim)
	}
	run("simulate", &sim, "--remove", "cat/new")
	if len(sim.Risks) == 0 || len(sim.New) != 0 {
		t.Fatalf("missed world protection: %+v", sim)
	}
	for _, args := range [][]string{{"--remove"}, {"--remove", "cat/absent"}, {"--disable-use", "-bad"}, {"--enable-use", "ssl", "@world"}, {"--fix", "cat/old"}} {
		if _, err := simulateInstalled(t.Context(), args); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
	for _, args := range [][]string{{"--keep"}, {"--keep", "cat/absent"}, {"--minimize-rebuilds", "cat/new"}, {"--prefer-binary", "@world"}, {"--fix"}} {
		if _, _, err := parseSolve(args); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
	opt, args, err := parseSolve([]string{"--keep", "cat/old", "--no-downgrades", "--no-removals", "@world"})
	if err != nil || !opt.NoDowngrades || !opt.NoRemovals || !slices.Equal(opt.Keep, []string{"cat/old-1"}) || !slices.Equal(args, []string{"@world"}) {
		t.Fatalf("%v %v %v", opt, args, err)
	}
	if b, err := os.ReadFile(filepath.Join(db, "cat/client-1/RDEPEND")); err != nil || string(b) != "cat/old:0\n" {
		t.Fatalf("modified state: %q %v", b, err)
	}
}

func TestSimulationDeltas(t *testing.T) {
	client := planvalidate.Package{CPV: "cat/client-1", EAPI: "8", Slot: "0", Dependencies: map[string]string{"RDEPEND": "cat/lib[ssl] cat/missing", "BDEPEND": "cat/lib[ssl]"}}
	lib := planvalidate.Package{CPV: "cat/lib-1", EAPI: "8", Slot: "0", Use: map[string]bool{"ssl": true}, IUse: map[string]bool{"ssl": true}}
	pkgs := []planvalidate.Package{client, lib}
	s := simulation{Scenario: "disable-use", Flag: "ssl"}
	s.project(pkgs, []string{lib.CPV})
	if s.Before != 1 || s.After != 2 || len(s.New) != 1 || len(s.Build) != 1 || !lib.Use["ssl"] || len(s.Gone) != 0 {
		t.Fatalf("%+v", s)
	}
	s = simulation{Scenario: "remove"}
	s.project(pkgs, []string{client.CPV})
	if s.Removed != 1 || len(s.Gone) != 0 || s.After != 0 {
		t.Fatalf("counted deleted finding as repaired: %+v", s)
	}
	s = simulation{Scenario: "enable-use", Flag: "ssl"}
	s.project(pkgs, nil)
	if len(s.Changed) != 0 || len(s.New) != 0 {
		t.Fatalf("changed undeclared USE: %+v", s)
	}
}

func TestSolveConstraintsAndRanking(t *testing.T) {
	pkg := vdb.Package{Category: "cat", Package: "app", Version: "10", Repository: "repo", Slot: "0"}
	opt := solveOptions{NoDowngrades: true}
	if opt.allows(pkg, "9", "repo") || !opt.allows(pkg, "10-r1", "repo") {
		t.Fatal("incorrect version order")
	}
	opt.Keep = []string{pkg.CPV()}
	if opt.allows(pkg, "10", "other") || opt.allows(pkg, "11", "repo") {
		t.Fatal("lost hold")
	}
	nodes := graph.ResolverNodes{"cat/app": {InstalledVersions: []vdb.Package{pkg}, AvailableVersions: []*metadata.PackageMetadata{{Version: "11", SLOT: "0/11", Repository: "repo"}, {Version: "1", SLOT: "1", Repository: "repo"}}}}
	filtered := opt.restrict(nodes)["cat/app"]
	if len(nodes["cat/app"].AvailableVersions) != 2 || len(filtered.AvailableVersions) != 1 || filtered.AvailableVersions[0].SLOT != "1" {
		t.Fatal("hold affected other slot or input")
	}
	r := solutionReport{Options: opt}
	r.add("bad", repairPlan{Verified: true, Stages: []rescueStage{{Actions: []jsonAction{{CPV: "cat/app-11", Slot: "0", Repository: "repo"}}}}}, []vdb.Package{pkg})
	if len(r.Solutions) != 0 || len(r.Rejected) != 1 || !strings.Contains(r.Rejected[0], "cat/app-11") {
		t.Fatalf("%+v", r)
	}
	opt.Binary = true
	if opt.rank(solution{Binaries: 2}, solution{Builds: 1}) >= 0 || opt.rank(solution{Removals: 1}, solution{Builds: 1}) <= 0 {
		t.Fatal("binary preference outweighed retention or was ignored")
	}
}

func TestNewSlotConsumers(t *testing.T) {
	lib, _ := atom.Parse("cat/lib-2")
	app, _ := atom.Parse("cat/app-2")
	provider := resolve.PkgAction{Atom: lib, Slot: "2", Repository: "repo"}
	consumer := resolve.PkgAction{Atom: app, Slot: "0", Prerequisites: []string{resolve.ActionIdentity(provider)}}
	pkgs := []vdb.Package{{Category: "cat", Package: "lib", Version: "1", Slot: "1"}, {Category: "cat", Package: "app", Version: "1", Slot: "0"}}
	actions := []resolve.PkgAction{provider, consumer}
	if holds := newSlotConsumers(actions, pkgs); !slices.Equal(holds, []string{"cat/app-1"}) {
		t.Fatalf("%v", holds)
	}
	actions[0].Repository = "other"
	if holds := newSlotConsumers(actions, pkgs); len(holds) != 0 {
		t.Fatalf("matched wrong provider %v", holds)
	}
}

func TestWorldProjectionAndHolds(t *testing.T) {
	cleanupFixture(t)
	p := vdb.Package{Category: "cat", Package: "new", Version: "1", Slot: "0", Repository: "gentoo", EAPI: "8"}
	cfg := resolve.DefaultResolveConfig()
	cfg.Update, cfg.Pretend, cfg.CompleteGraph, cfg.Oneshot = true, true, true, true
	cfg.WorldSet = &resolve.WorldSet{Entries: []string{"cat/new"}}
	cfg.PortageConfig = &portage.Config{SystemSet: []string{"cat/base"}, MakeConf: map[string]string{"ARCH": "amd64"}, ACCEPT_KEYWORDS: []string{"amd64"}, ACCEPT_LICENSE: []string{"*"}}
	nodes := graph.ResolverNodes{"cat/new": {InstalledVersions: []vdb.Package{p}, AvailableVersions: []*metadata.PackageMetadata{{Category: "cat", Package: "new", Version: "2", SLOT: "0", Repository: "gentoo", KEYWORDS: "amd64", LICENSE: "MIT", EAPI: "8"}}}}
	s := repairScenario{pkgs: []vdb.Package{p}, nodes: nodes, targets: []string{"@world"}, cfg: cfg}
	w := projectWorld(t.Context(), s)
	if !w.Verified || len(w.Actions) != 1 || w.Actions[0].CPV != "cat/new-2" {
		t.Fatalf("world: %+v", w)
	}
	var report solutionReport
	report.worldTrial(t.Context(), s, repairPlan{}, "trial", solveOptions{existingSlots: true, Keep: []string{p.CPV()}})
	if len(report.Solutions) != 1 || len(report.Solutions[0].Holds) != 0 || report.Solutions[0].Builds != 1 {
		t.Fatalf("unnecessary hold: %+v", report)
	}
	broken := vdb.Package{Category: "cat", Package: "client", Version: "1", Slot: "0", RDepend: "cat/absent", EAPI: "8", Repository: "gentoo"}
	nodes["cat/client"] = &graph.PkgNode{InstalledVersions: []vdb.Package{broken}}
	s.pkgs = append(s.pkgs, broken)
	w = projectWorld(t.Context(), s)
	if w.Verified || w.Before != 1 || len(w.Added) != 0 {
		t.Fatalf("old damage: %+v", w)
	}
}

func TestSolutionSummaryPreservesConditions(t *testing.T) {
	old := *verbose
	t.Cleanup(func() { *verbose = old })
	r := solutionReport{Solutions: []solution{{Strategy: "Stay in installed slots", Holds: []string{"cat/app-1"}, Plan: repairPlan{Verified: true, Changes: []string{"package.use cat/app ssl"}, Stages: []rescueStage{{Targets: []string{"@world"}, Actions: []jsonAction{{CPV: "cat/lib-2"}}}}, Limits: []string{"Check files independently"}}}}}
	for _, full := range []bool{false, true} {
		*verbose = full
		out, _ := captureInfoOutput(t, func() int { r.print(); return 0 })
		for _, required := range []string{"cat/app-1", "package.use cat/app ssl", "@world", "Check files independently"} {
			if !strings.Contains(out, required) {
				t.Fatalf("missing %q in %s", required, out)
			}
		}
		if strings.Contains(out, "cat/lib-2") != full {
			t.Fatalf("wrong action detail: %s", out)
		}
	}
}

func TestWorldRankingPrefersFewerHoldsAfterSafety(t *testing.T) {
	full := solution{Builds: 99}
	held := solution{Builds: 75, Holds: []string{"dev-lang/go-1", "www-client/firefox-1"}}
	opt := solveOptions{}
	if opt.rank(full, held) >= 0 || opt.rank(held, full) <= 0 {
		t.Error("smaller plan deferred upgrades ahead of unconstrained solution")
	}
	full.Removals = 1
	if opt.rank(full, held) <= 0 {
		t.Error("lifting holds outweighed avoiding removals")
	}
}

func TestWorldSeparatesBuildConsumersFromBrokenRuntimeConsumers(t *testing.T) {
	pkgs := []vdb.Package{
		{Category: "dev", Package: "tool", Version: "1", Slot: "0"},
		{Category: "dev", Package: "compiler", Version: "1", Slot: "0", Subslot: "1"},
		{Category: "app", Package: "runtime", Version: "1", Slot: "0"},
		{Category: "dev", Package: "lib", Version: "1", Slot: "0", Subslot: "2"},
	}
	probe := worldSimulation{
		Rejected: []planvalidate.Violation{
			{Kind: "unjustified-action", Package: "dev/tool-2"},
			{Kind: "unsatisfied-dependency", Package: "app/runtime-1", Requirement: "dev/lib:0/2="},
		},
		Actions:  []jsonAction{{CPV: "dev/tool-2", Slot: "0"}},
		Bindings: []planvalidate.Violation{{Package: "dev/tool-1", Requirement: "dev/compiler:0/1="}},
	}
	all, pins, build := probe.options(pkgs)
	if !slices.Equal(all, []string{"app/runtime:0", "dev/tool:0"}) || !slices.Equal(pins, []string{"dev/compiler-1", "dev/lib-1"}) || !slices.Equal(build, []string{"dev/tool:0"}) {
		t.Fatalf("consumers=%v pins=%v build=%v", all, pins, build)
	}
}
