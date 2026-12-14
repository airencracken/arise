package main

import (
	"slices"
	"testing"

	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/vdb"
)

func TestRetiredConsumerMigration(t *testing.T) {
	pkg := func(id, rdep string) planvalidate.Package {
		return planvalidate.Package{CPV: id, Slot: "0", EAPI: "8", Authority: planvalidate.AuthorityVDB, Dependencies: map[string]string{"RDEPEND": rdep}}
	}
	retired := pkg("dev-python/retired-1", "<dev-python/provider-2")
	old := []planvalidate.Package{retired, pkg("dev-python/consumer-1", "dev-python/retired"), pkg("dev-python/provider-1", "")}
	for _, tc := range []string{"released", "world", "system", "elf", "retained", "reinstalled"} {
		t.Run(tc, func(t *testing.T) {
			final := []planvalidate.Package{retired, pkg("dev-python/consumer-2", ""), pkg("dev-python/provider-2", "")}
			var world, system []string
			elf := map[string][]string{}
			switch tc {
			case "world":
				world = []string{"dev-python/retired"}
			case "system":
				system = []string{"dev-python/retired"}
			case "elf":
				elf[retired.CPV] = []string{"dev-python/consumer-1"}
			case "retained":
				final[1] = old[1]
			case "reinstalled":
				final[0].Authority = planvalidate.AuthorityEvaluated
			}
			var m worldMigration
			if err := m.compare(old, final, []string{retired.CPV}, world, system, elf); err != nil {
				t.Fatal(err)
			}
			if tc == "released" {
				if m.Before != 1 || m.After != 0 || len(m.Review) != 1 || m.Review[0].Protection != "required by dev-python/consumer-1" {
					t.Fatalf("lost transition: %+v", m)
				}
			} else if len(m.Review) > 0 || tc != "reinstalled" && m.Protected[retired.CPV] == "" {
				t.Fatalf("protection lost: %+v", m)
			}
		})
	}
}

func TestDeepWorldBlockersRemainUnverified(t *testing.T) {
	old := vdb.Package{Category: "cat", Package: "old", Version: "1", Slot: "0", EAPI: "8", Repository: "gentoo"}
	m := &metadata.PackageMetadata{Repository: "gentoo", Category: "cat", Package: "app", Version: "1", SLOT: "0", KEYWORDS: "amd64", EAPI: "8", LICENSE: "MIT", RDEPEND: "!cat/old"}
	nodes := graph.ResolverNodes{"cat/app": {AvailableVersions: []*metadata.PackageMetadata{m}}, old.CP(): {InstalledVersions: []vdb.Package{old}}}
	cfg := resolve.DefaultResolveConfig()
	cfg.Update, cfg.Deep, cfg.Pretend, cfg.CompleteGraph = true, true, true, true
	cfg.SystemSet = &resolve.WorldSet{Entries: []string{"cat/app"}}
	cfg.WorldSet = &resolve.WorldSet{Entries: []string{"cat/app"}}
	cfg.PortageConfig = &portage.Config{SystemSet: cfg.SystemSet.Entries, MakeConf: map[string]string{"ARCH": "amd64"}, ACCEPT_KEYWORDS: []string{"amd64"}, ACCEPT_LICENSE: []string{"*"}}
	s := repairScenario{nodes: nodes, pkgs: []vdb.Package{old}, cfg: cfg, targets: []string{"@world"}}
	w, audit := worldProjection(t.Context(), s, true)
	if w.Verified || audit == nil || w.Failure == "" || w.OrderFailure != "" || !slices.Equal(w.Blockers, []string{old.CPV()}) || len(w.Actions) != 1 {
		t.Fatalf("inspection: %+v", w)
	}
	strict := projectWorld(t.Context(), s)
	if strict.Verified || strict.Actions != nil || strict.Failure == "" {
		t.Fatalf("solver accepted removal: %+v", strict)
	}
}

func TestRenamedConsumerExcludedFromRetirement(t *testing.T) {
	root, db, repo, config := writeMoveInstCommandFixture(t)
	t.Cleanup(setMoveInstGlobals(t, root, db, repo, config))
	pkgs := []vdb.Package{{Category: "cat", Package: "old", Version: "1", Repository: "gentoo"}, {Category: "dev-python", Package: "retired", Version: "1"}}
	var m worldMigration
	remaining, err := m.excludeMoves(pkgs, []string{"cat/old-1", "dev-python/retired-1"})
	if err != nil || m.Moves["cat/old-1"] != "new/pkg" || !slices.Equal(remaining, []string{"dev-python/retired-1"}) {
		t.Fatalf("retirement candidates %v, moves %v, error %v", remaining, m.Moves, err)
	}
}

func TestMigrationDoesNotTradeRuntimeFindingsForNewBlockers(t *testing.T) {
	original := worldSimulation{After: 4, Blockers: []string{"cat/old-1"}}
	if !improvesMigration(original, worldSimulation{After: 3, Blockers: original.Blockers}) {
		t.Fatal("lost a compatible improvement")
	}
	for _, trial := range []worldSimulation{
		{After: 4},
		{After: 3, Blockers: []string{"cat/other-1"}},
		{After: 2, OrderFailure: "missing build tool"},
	} {
		if improvesMigration(original, trial) {
			t.Fatalf("accepted trial %+v", trial)
		}
	}
}
