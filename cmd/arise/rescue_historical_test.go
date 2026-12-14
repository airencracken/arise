package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/vdb"
)

func TestRepairRetainedDependencyDrift(t *testing.T) {
	nodes, cfg := effortFixture(0)
	app := nodes["cat/app"].AvailableVersions[0]
	app.RDEPEND = "cat/runtime"
	installed := vdb.Package{Category: "cat", Package: "runtime", Version: "1", Slot: "0", EAPI: "8", Repository: "gentoo"}
	recipe := installed.Metadata()
	recipe.KEYWORDS = "amd64"
	recipe.RDEPEND = "cat/unavailable"
	nodes["cat/runtime"] = &graph.PkgNode{InstalledVersions: []vdb.Package{installed}, AvailableVersions: []*metadata.PackageMetadata{recipe}}
	targets := []string{"cat/app"}
	p, err := solveRepairs(t.Context(), nodes, targets, cfg, repairPlan{})
	if err != nil || !p.Verified || len(p.Stages) != 1 || len(p.Stages[0].Actions) != 1 || p.Stages[0].Actions[0].CPV != "cat/app-1" || !slices.Equal(p.Stages[0].Targets, targets) {
		t.Fatalf("expected only the requested package to be rebuilt: %+v err=%v", p, err)
	}
	if !cfg.DynamicDeps || !cfg.Deep || len(p.Changes) != 0 {
		t.Fatal("request or policy changed")
	}
	if p.Search == nil || !p.Search.InstalledDependencies || p.Attempts != 2 {
		t.Fatalf("unexpected search: %+v after %d attempts", p.Search, p.Attempts)
	}
	approval := rescueApproval{repairPlan: p}
	install := approval.steps()[0]
	for _, mode := range []string{"--pretend", "--approve-plan-sha256=example"} {
		args := approval.command(t.Context(), install, mode).Args
		for _, flag := range []string{"--deep", "--complete-graph", "--dynamic-deps=false", "--oneshot", mode} {
			if !slices.Contains(args, flag) {
				t.Fatalf("missing %s in %v", flag, args)
			}
		}
	}
	args := approval.command(t.Context(), rescueStep{operation: "uninstall"}).Args
	if slices.Contains(args, "--dynamic-deps=false") || slices.Contains(args, "--deep") {
		t.Fatalf("install flags leaked into cleanup: %v", args)
	}
	digest, err := approval.digest()
	if err != nil {
		t.Fatal(err)
	}
	approval.Search.InstalledDependencies = false
	if other, err := approval.digest(); err != nil || other == digest {
		t.Fatalf("dependency selection must be bound to approval: %s, %v", other, err)
	}
	update := cfg
	update.Update = true
	p, err = solveRepairs(t.Context(), nodes, targets, update, repairPlan{})
	if err != nil || p.Search == nil || p.Search.InstalledDependencies || p.Verified {
		t.Fatalf("used installed dependencies for an update: %+v %v", p, err)
	}
	nodes["cat/runtime"].InstalledVersions[0].RDepend = "cat/gone"
	p, err = solveRepairs(t.Context(), nodes, targets, cfg, repairPlan{})
	if err != nil || p.Verified || len(p.Stages) > 0 {
		t.Fatalf("accepted a broken retained dependency: %+v %v", p, err)
	}
	nodes["cat/runtime"].InstalledVersions[0].RDepend = ""
	p, err = solveRepairs(t.Context(), nodes, []string{"cat/runtime"}, cfg, repairPlan{})
	if err != nil || p.Verified {
		t.Fatalf("ignored dependencies of a rebuilt recipe: %+v %v", p, err)
	}
}

func TestRescueExplainsBlockerRemoval(t *testing.T) {
	nodes, cfg := effortFixture(0)
	nodes["cat/app"].AvailableVersions[0].RDEPEND = "!cat/old"
	nodes["cat/old"] = &graph.PkgNode{InstalledVersions: []vdb.Package{{Category: "cat", Package: "old", Version: "1", Slot: "0", EAPI: "8", Repository: "gentoo"}}}
	result, _, err := checkedStage(t.Context(), nodes.ToResolveGraph(), []string{"cat/app"}, cfg)
	if err == nil || !strings.Contains(err.Error(), "cat/old-1") || !strings.Contains(err.Error(), "cat/app") {
		t.Fatalf("missing blocker details: err=%v removals=%+v", err, result.Uninstall)
	}
}
