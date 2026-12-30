package main

import (
	"slices"
	"testing"

	"github.com/airencracken/arise/internal/portage"
)

func keywordPlayer() *exploreSession {
	s := blockedPlayer()
	for _, v := range s.graph.Packages["cat/player"].Versions {
		v.Rdepend = ""
		v.Keywords = "amd64 ~arm64"
	}
	v := s.graph.AddVersionFromRepository("cat/player", "2", "0", "0", false, nil, "~amd64 arm64", "test")
	v.EAPI, v.DependencyMetadataKnown, v.Rdepend = "8", true, "cat/codec"
	return s
}

func TestExploreKeywordTrial(t *testing.T) {
	s := keywordPlayer()
	rows := s.keywordChoices()
	if len(rows) != 2 || rows[0].Recipe != "=cat/player-2::test" || rows[0].Trial != "~amd64" || rows[1].Status != "stable" || !slices.Equal(rows[0].Added, []string{"~amd64", "arm64"}) || !slices.Equal(rows[0].Removed, []string{"amd64", "~arm64"}) {
		t.Fatal(rows)
	}
	before := s.solve(t.Context(), nil)
	after := s.tryKeyword(t.Context(), nil, rows[0])
	recheck := s.solve(t.Context(), nil)
	if !before.Verified || before.Builds != 1 || before.Actions[0].CPV != "cat/player-1" || !after.Verified || after.Builds != 2 || after.Actions[1].CPV != "cat/player-2" || after.Keyword != "=cat/player-2::test ~amd64" || !recheck.Verified || recheck.Actions[0].CPV != "cat/player-1" || len(s.cfg.PortageConfig.PackageAcceptKeywordRules) > 0 {
		t.Fatalf("before %v %s after %v %s recheck %v", before.Actions, before.Problem, after.Actions, after.Problem, recheck.Actions)
	}
}

func TestExploreKeywordScope(t *testing.T) {
	s := keywordPlayer()
	s.target = "=cat/player-2::test"
	for _, repo := range []string{"elsewhere", "other"} {
		s.graph.AddVersionFromRepository("cat/player", "2", "0", "0", false, nil, "~amd64", repo)
	}
	rows := s.keywordChoices()
	if len(rows) != 1 || rows[0].Previous != "=cat/player-1::test" {
		t.Fatal(rows)
	}
	for _, v := range s.graph.Packages["cat/codec"].Versions {
		v.Keywords = "~amd64"
	}
	if p := s.tryKeyword(t.Context(), nil, rows[0]); p.Verified {
		t.Fatal("testing leaked to a dependency")
	}
	s.cfg.PortageConfig.PackageAcceptKeywords = map[string]string{"cat/codec": "~amd64"}
	if p := s.tryKeyword(t.Context(), nil, rows[0]); !p.Verified {
		t.Fatal("lost existing keyword policy", p.Problem)
	}
	s.cfg.PortageConfig.PackageAcceptKeywordRules = []portage.PackageUseRule{{Atom: "cat/player", Flags: []string{"~amd64"}}}
	if row := s.keywordChoices()[0]; row.Trial != "" || row.Status != "accepted" {
		t.Fatal(row)
	}
	s.cfg.PortageConfig.PackageAcceptKeywordRules = nil
	s.cfg.PortageConfig.PackageMask = []string{"cat/player"}
	if row := s.keywordChoices()[0]; row.Trial != "" || row.Status != "package masked" {
		t.Fatal(row)
	}
}

func TestExploreKeywordHistorySeparatesSlotsAndOrigins(t *testing.T) {
	s := keywordPlayer()
	s.graph.AddVersionFromRepository("cat/player", "1.5", "1", "1", false, nil, "~amd64", "test")
	s.graph.AddVersionFromRepository("cat/player", "1.6", "0", "0", false, nil, "~amd64", "other")
	s.graph.AddVersionFromRepository("cat/player", "3", "0", "1", false, nil, "arm64 amd64", "test")
	rows := s.keywordChoices()
	if len(rows) != 5 || rows[0].Previous != "=cat/player-2::test" || rows[1].Previous != "=cat/player-1::test" || rows[2].Previous != "" || rows[3].Previous != "" {
		t.Fatal(rows)
	}
	for _, arch := range []string{"", "*", "~amd64", "amd64\narm64"} {
		s.cfg.PortageConfig.MakeConf["ARCH"] = arch
		for _, row := range s.keywordChoices() {
			if row.Trial != "" || row.Status != "unknown ARCH" {
				t.Fatal(arch, row)
			}
		}
	}
}
