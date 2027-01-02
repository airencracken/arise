package main

import (
	"context"
	"testing"

	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
)

func bootstrapFixture() repairScenario {
	cfg := resolve.DefaultResolveConfig()
	cfg.PortageConfig = &portage.Config{MakeConf: map[string]string{"ARCH": "amd64"}, ACCEPT_KEYWORDS: []string{"amd64"}, ACCEPT_LICENSE: []string{"*"}}
	cfg.WorldSet = &resolve.WorldSet{Entries: []string{"cat/app"}}
	cfg.SystemSet = &resolve.WorldSet{}
	cfg.CompleteGraph, cfg.Oneshot, cfg.Pretend, cfg.Update, cfg.Deep, cfg.NewUse = true, true, true, true, true, true
	app := &metadata.PackageMetadata{Category: "cat", Package: "app", Repository: "gentoo", Version: "1", EAPI: "8", SLOT: "0", KEYWORDS: "amd64", LICENSE: "MIT", IUSE: "+docs", DEPEND: "docs? ( cat/generator )"}
	gen := *app
	gen.Package, gen.IUSE, gen.DEPEND = "generator", "", "cat/app"
	nodes := graph.ResolverNodes{"cat/app": {AvailableVersions: []*metadata.PackageMetadata{app}}, "cat/generator": {AvailableVersions: []*metadata.PackageMetadata{&gen}}}
	return repairScenario{nodes: nodes, targets: []string{"@world"}, cfg: cfg}
}

func TestBootstrapWorld(t *testing.T) {
	s := bootstrapFixture()
	p, err := bootstrapWorld(t.Context(), s)
	if err != nil || !p.Verified || p.Temporary != "=cat/app-1::gentoo -docs" || len(p.Stages) != 2 {
		t.Fatal(err, p.text())
	}
	if len(p.Stages[0].Actions) != 1 || len(p.Stages[1].Actions) != 2 || p.Stages[1].Actions[1].CPV != "cat/app-1" || !p.Stages[1].sources[1].UseFlags["docs"] {
		t.Fatal(p)
	}
	if len(s.cfg.PortageConfig.PackageUseRules) != 0 || len(s.nodes["cat/app"].InstalledVersions) != 0 {
		t.Fatal("projection changed original state")
	}
}

func TestBootstrapRefusesUnverifiedStages(t *testing.T) {
	for _, scenario := range []string{"ordinary", "unconditional", "no-restoration", "cancel"} {
		t.Run(scenario, func(t *testing.T) {
			s := bootstrapFixture()
			app := s.nodes["cat/app"].AvailableVersions[0]
			switch scenario {
			case "ordinary":
				app.DEPEND = ""
			case "unconditional":
				app.DEPEND = "cat/generator"
			case "no-restoration":
				s.nodes["cat/generator"].AvailableVersions[0].DEPEND = "cat/app[docs]"
			case "cancel":
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				if p, err := bootstrapWorld(ctx, s); err == nil || p.Verified {
					t.Fatal(p, err)
				}
				return
			}
			p, err := bootstrapWorld(t.Context(), s)
			if err != nil || p.Temporary != "" {
				t.Fatal(p, err)
			}
			if scenario == "ordinary" {
				if !p.Verified || len(p.Stages) != 1 {
					t.Fatal(p)
				}
				return
			}
			if p.Verified || len(p.Stages) != 0 || p.Problem == "" {
				t.Fatal(p)
			}
		})
	}
}
