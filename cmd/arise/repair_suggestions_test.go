package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
)

func TestRepairSuggestionExceptions(t *testing.T) {
	for _, mask := range []bool{false, true} {
		nodes, cfg := effortFixture(0)
		want, line := "keyword-exception", "=cat/app-1::gentoo ~amd64"
		if mask {
			nodes["cat/app"].AvailableVersions[0].SLOT = "0/7"
			cfg.PortageConfig.PackageMaskRules = []portage.PackageMaskRule{{Atom: "cat/app:0/7", Source: "profile/package.mask", Reason: "broken build"}}
			want, line = "mask-exception", "=cat/app-1::gentoo"
		} else {
			nodes["cat/app"].AvailableVersions[0].KEYWORDS = "~amd64"
		}
		g := nodes.ToResolveGraph()
		targets := []string{"cat/app"}
		r, _ := resolve.ResolveContext(t.Context(), g, targets, cfg)
		if r == nil || len(r.Conflicts) == 0 {
			t.Fatalf("expected conflict for %s", want)
		}
		suggest := func(ctx context.Context, cfg resolve.ResolveConfig) []repairSuggestion {
			return repairSuggestions(ctx, nodes, g, targets, cfg, r)
		}
		items := suggest(t.Context(), cfg)
		if len(items) != 1 || items[0].Kind != want || !items[0].Verified || !items[0].RequiresApproval || items[0].Change.After != line || items[0].Impact.Installs != 1 || items[0].Impact.Removals != 0 {
			t.Fatalf("%s: %+v", want, items)
		}
		if mask && (items[0].Source.Rule != "cat/app:0/7" || !strings.Contains(repairHints(items, targets, cfg)[0], "broken build")) {
			t.Fatal(items[0].Source)
		}
		if len(cfg.PortageConfig.PackageUnmask)+len(cfg.PortageConfig.PackageAcceptKeywordRules) != 0 {
			t.Fatal("trial changed policy")
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if len(suggest(ctx, cfg)) != 0 {
			t.Fatal("published interrupted preview")
		}
		cfg.UsePkgOnly = true
		if len(suggest(t.Context(), cfg)) != 0 {
			t.Fatal("published source preview in binary mode")
		}
	}
}

func TestRepairSuggestionIntermediate(t *testing.T) {
	nodes, cfg := ladderFixture(3)
	g := nodes.ToResolveGraph()
	targets := []string{"=cat/tool-3"}
	r, _ := resolve.ResolveContext(t.Context(), g, targets, cfg)
	if r == nil || len(r.Conflicts) == 0 {
		t.Fatal("expected phase conflict")
	}
	if got := repairSuggestions(withEffort(t.Context(), quickSearch), nodes, g, targets, cfg, r); len(got) != 0 {
		t.Fatal("quick budget exceeded")
	}
	got := repairSuggestions(t.Context(), nodes, g, targets, cfg, r)
	if len(got) != 1 || got[0].Kind != "intermediate-upgrade" || got[0].Selected != "cat/tool-3" || !got[0].Verified || len(got[0].Stages) != 2 || !slices.Equal(got[0].Stages[0], []string{"=cat/tool-2::gentoo"}) || !slices.Equal(got[0].Stages[1], targets) || got[0].Impact.Installs != 2 {
		t.Fatalf("stages: %+v", got)
	}
	if nodes["cat/tool"].InstalledVersions[0].Version != "1" {
		t.Fatal("projection leaked")
	}
}

func TestRepairSuggestionMovedUse(t *testing.T) {
	root, vdb, repo, config := writeMoveInstCommandFixture(t)
	defer setMoveInstGlobals(t, root, vdb, repo, config)()
	path := filepath.Join(config, "package.use")
	const contents = "# local\ncat/old\tfeature\n"
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	_, cfg := effortFixture(0)
	cfg.Update = true
	pc := cfg.PortageConfig
	var err error
	if pc.PackageUse, err = portage.ParsePackageUse(path); err != nil {
		t.Fatal(err)
	}
	if pc.PackageUseRules, err = portage.ParsePackageUseRules(path); err != nil {
		t.Fatal(err)
	}
	g := resolve.NewDepGraph()
	for _, v := range []*resolve.VersionInfo{
		g.AddVersionFromRepository("new/pkg", "1", "0", "0", true, nil, "amd64", "gentoo"),
		g.AddVersionFromRepository("new/pkg", "2", "0", "0", false, nil, "amd64", "gentoo"),
	} {
		v.EAPI = "8"
		v.DependencyMetadataKnown = true
		v.IUse = "feature"
		v.RequiredUse = "feature"
	}
	targets := []string{"=new/pkg-2"}
	r, _ := resolve.ResolveContext(t.Context(), g, targets, cfg)
	if r == nil || len(r.Conflicts) == 0 {
		t.Fatal("expected USE conflict")
	}
	got := repairSuggestions(t.Context(), nil, g, targets, cfg, r)
	if len(got) != 1 || got[0].Kind != "stale-use-rule" || !got[0].Verified || got[0].Source.Line != 2 || got[0].Change.After != "new/pkg\tfeature" {
		t.Fatalf("conflicts=%+v suggestions=%+v", r.ConflictDetails, got)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != contents || pc.PackageUseRules[0].Atom != "cat/old" || pc.PackageUse["new/pkg"] != nil {
		t.Fatal("changed original USE")
	}
	if err := os.WriteFile(path, []byte("cat/old -feature\n"), 0600); err != nil {
		t.Fatal(err)
	}
	got = repairSuggestions(t.Context(), nil, g, targets, cfg, r)
	if len(got) != 1 || got[0].Status != "ambiguous" || got[0].Change != nil || got[0].Verified {
		t.Fatalf("stale source: %+v", got)
	}
}

func TestRepairSuggestionRanking(t *testing.T) {
	items := []repairSuggestion{
		{Kind: "uncertain"},
		{Kind: "remove", Verified: true, Impact: &repairImpact{Removals: 1}},
		{Kind: "downgrade", Verified: true, Impact: &repairImpact{Downgrades: []string{"cat/lib"}}},
		{Kind: "exception", Verified: true, Impact: &repairImpact{}, Change: &policyChange{Family: "package.unmask"}},
		{Kind: "preserve", Verified: true, Impact: &repairImpact{Installs: 3}},
	}
	slices.SortFunc(items, rankSuggestions)
	for i, want := range []string{"preserve", "exception", "downgrade", "remove", "uncertain"} {
		if items[i].Kind != want {
			t.Fatalf("%d: %s", i, items[i].Kind)
		}
	}
}

func TestRepairSuggestionRetainedConsumer(t *testing.T) {
	_, cfg := effortFixture(0)
	cfg.CompleteGraph, cfg.Oneshot = false, false
	g := resolve.NewDepGraph()
	add := func(cp, version, subslot string, installed bool, dep string) {
		v := g.AddVersionFromRepository(cp, version, "0", subslot, installed, nil, "amd64", "gentoo")
		v.EAPI, v.DependencyMetadataKnown, v.Rdepend = "8", true, dep
		if installed {
			v.InstalledDepsKnown, v.InstalledRdepend = true, dep
		}
	}
	add("cat/lib", "1", "1", true, "")
	add("cat/lib", "2", "2", false, "")
	add("cat/tool", "1", "0", true, "cat/lib:0/1=")
	add("cat/tool", "2", "0", false, "")
	add("cat/app", "1", "0", false, ">=cat/lib-2")
	targets := []string{"cat/app"}
	r, _ := resolve.ResolveContext(t.Context(), g, targets, cfg)
	if r == nil || len(r.Conflicts) == 0 {
		t.Fatal("expected broken retained consumer")
	}
	got := repairSuggestions(t.Context(), nil, g, targets, cfg, r)
	if len(got) != 1 || got[0].Kind != "update-consumer" || got[0].Selected != "cat/tool-2" || !slices.Equal(got[0].Stages[0], []string{"cat/app", "cat/tool"}) || got[0].Impact.Installs != 3 || got[0].Change != nil {
		t.Fatalf("conflicts=%+v suggestions=%+v", r.ConflictDetails, got)
	}
	validateConflictAlternatives(t.Context(), g, targets, cfg, r)
	if len(r.ConflictDetails[0].Alternatives) != 1 || len(repairSuggestions(t.Context(), nil, g, targets, cfg, r)) != 0 {
		t.Fatal("duplicate consumer advice")
	}
}
