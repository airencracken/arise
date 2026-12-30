package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
)

func blockedPlayer() *exploreSession {
	cfg := resolve.DefaultResolveConfig()
	cfg.PortageConfig = &portage.Config{MakeConf: map[string]string{"ARCH": "amd64"}, ACCEPT_KEYWORDS: []string{"amd64"}}
	cfg.Pretend, cfg.NewUse = true, true
	g := resolve.NewDepGraph()
	app := g.AddVersionFromRepository("cat/player", "1", "0", "0", false, map[string]bool{"video": true}, "amd64", "test")
	app.IUse, app.Rdepend = "+video debug", "video? ( cat/codec[fast] )"
	lib := g.AddVersionFromRepository("cat/codec", "1", "2", "2", false, map[string]bool{"fast": false}, "amd64", "test")
	lib.IUse = "fast"
	for _, v := range []*resolve.VersionInfo{app, lib} {
		v.EAPI, v.DependencyMetadataKnown = "8", true
	}
	return &exploreSession{graph: g, target: "cat/player", cfg: cfg}
}

func TestExploreBlockedFlagIsNotAlreadyEnabled(t *testing.T) {
	s := blockedPlayer()
	base := s.solve(t.Context(), nil)
	groups := exploreChoices(base, s.target)
	if base.Verified || base.Problem == "" {
		t.Fatal("expected a blocked preview")
	}
	d := useDraft{}
	if err := setDraftFlag(groups, s.target, d, "cat/codec:2:fast"); err != nil {
		t.Fatalf("controls %v: %v (%s)", groups, err, base.Problem)
	}
	if !d[useEdit{"cat/codec:2", "fast"}] || !s.solve(t.Context(), d).Verified {
		t.Fatalf("the proposed fix must be an actual edit, controls %v, draft %v", groups, d)
	}
}

func TestExploreFixesReplayExactDraft(t *testing.T) {
	s := blockedPlayer()
	groups := exploreChoices(s.solve(t.Context(), nil), s.target)
	d := useDraft{{"cat/player:0", "debug"}: true}
	current := s.solve(t.Context(), d)
	r, err := s.checkFixes(t.Context(), groups, current, d)
	if err != nil || len(r.Fixes) != 2 || r.Checked != 2 || r.Limited {
		t.Fatalf("expected two distinct choices, got %+v %v", r, err)
	}
	want := map[string]int{"cat/codec:2 fast": 2, "cat/player:0 -video": 1}
	for _, fix := range r.Fixes {
		if len(fix.Changes) != 1 || want[fix.Changes[0]] != fix.Builds {
			t.Fatal(fix)
		}
		delete(want, fix.Changes[0])
		fresh := blockedPlayer()
		edit := useDraft{}
		for _, arg := range fix.UseArgs {
			if err := setDraftFlag(groups, s.target, edit, strings.TrimPrefix(arg, "--use=")); err != nil {
				t.Fatal(err)
			}
		}
		if !maps.Equal(edit, fix.draft) || !edit[useEdit{"cat/player:0", "debug"}] || !fresh.solve(t.Context(), edit).Verified {
			t.Fatal(fix)
		}
	}
	if len(d) != 1 || len(s.cfg.PortageConfig.PackageUseRules) != 0 || s.solve(t.Context(), nil).Verified {
		t.Fatal("mutated original policy or draft")
	}
	var b bytes.Buffer
	if err := r.write(&b, true); err != nil {
		t.Fatal(err)
	}
	var decoded fixReport
	if json.Unmarshal(b.Bytes(), &decoded) != nil || len(decoded.Fixes) != 2 || decoded.Problem == "" {
		t.Fatal(b.String())
	}
	b.Reset()
	if err := r.write(&b, false); err != nil || !strings.Contains(b.String(), "arise explore cat/player --plain --use=cat/codec:2:fast --use=cat/player:0:debug") {
		t.Fatal(b.String(), err)
	}
}

func TestExploreFixesFilterAndCancel(t *testing.T) {
	s := blockedPlayer()
	base := s.solve(t.Context(), nil)
	groups := exploreChoices(base, s.target)
	groups[1][0].lock = "masked"
	groups = append(groups, groups[0])
	r, err := s.checkFixes(t.Context(), groups, base, nil)
	if err != nil || len(r.Fixes) != 0 || r.Checked != 0 {
		t.Fatal("offered a locked, ambiguous or removal change", r, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.checkFixes(ctx, groups, base, nil); err != context.Canceled {
		t.Fatal(err)
	}
}

func TestExploreFixesCombinedChanges(t *testing.T) {
	s := blockedPlayer()
	for _, app := range s.graph.Packages["cat/player"].Versions {
		app.Rdepend = "cat/codec[fast] cat/audio[sound]"
	}
	v := s.graph.AddVersionFromRepository("cat/audio", "2", "0", "0", false, map[string]bool{"sound": false}, "amd64", "test")
	v.EAPI, v.DependencyMetadataKnown, v.IUse = "8", true, "sound"
	p := s.solve(t.Context(), nil)
	r, err := s.checkFixes(t.Context(), exploreChoices(p, s.target), p, nil)
	if err != nil || len(r.Fixes) != 1 || len(r.Fixes[0].Changes) != 2 || r.Fixes[0].Builds != 3 {
		t.Fatal(r, err)
	}
}

func TestExploreFixesRequiredUse(t *testing.T) {
	s := blockedPlayer()
	for _, app := range s.graph.Packages["cat/player"].Versions {
		app.RequiredUse = "^^ ( video debug )"
		app.Rdepend = ""
	}
	d := useDraft{{"cat/player:0", "debug"}: true}
	groups := exploreChoices(s.solve(t.Context(), nil), s.target)
	current := s.solve(t.Context(), d)
	r, err := s.checkFixes(t.Context(), groups, current, d)
	if err != nil || len(r.Fixes) != 2 {
		t.Fatalf("expected undo or alternate feature, got %+v %v", r, err)
	}
	for _, fix := range r.Fixes {
		if len(fix.Changes) != 1 || !s.solve(t.Context(), fix.draft).Verified {
			t.Fatal(fix)
		}
	}
}

func TestExploreFixesBounded(t *testing.T) {
	s := blockedPlayer()
	p := s.solve(t.Context(), nil)
	for i := 0; i < maxFixTrials+1; i++ {
		name := fmt.Sprintf("extra%d", i)
		for j := range p.choices {
			if p.choices[j].Atom.CP() == "cat/player" {
				p.choices[j].IUse += " " + name
			}
		}
		p.conflicts[0].Alternatives = append(p.conflicts[0].Alternatives, resolve.ConflictAlternative{
			Kind: "requester-use", Package: "cat/player", UseChanges: []string{name},
		})
	}
	r, err := s.checkFixes(t.Context(), exploreChoices(p, s.target), p, nil)
	if err != nil || r.Checked != maxFixTrials || !r.Limited || len(r.Fixes) != 2 {
		t.Fatal(r, err)
	}
}

func TestExploreFixesExcludeDowngrade(t *testing.T) {
	s := blockedPlayer()
	for _, app := range s.graph.Packages["cat/player"].Versions {
		app.Rdepend = "video? ( <cat/codec-2[fast] )"
	}
	v := s.graph.AddVersionFromRepository("cat/codec", "2", "2", "2", true, nil, "amd64", "test")
	v.EAPI, v.DependencyMetadataKnown = "8", true
	base := s.solve(t.Context(), nil)
	downgrade := s.solve(t.Context(), useDraft{{"cat/codec:2", "fast"}: true})
	if !downgrade.Verified || len(previewDowngrades(downgrade.choices)) != 1 {
		t.Fatal("fixture should verify with a downgrade", downgrade.Problem, downgrade.Actions)
	}
	r, err := s.checkFixes(t.Context(), exploreChoices(base, s.target), base, nil)
	if err != nil || r.Checked != 2 || len(r.Fixes) != 1 || r.Fixes[0].Changes[0] != "cat/player:0 -video" {
		t.Fatalf("expected only the choice without a downgrade: %+v %v", r, err)
	}
}

func TestExploreWorldFixes(t *testing.T) {
	s := blockedPlayer()
	s.cfg.WorldSet = &resolve.WorldSet{Entries: []string{s.target}}
	s.cfg.SystemSet = &resolve.WorldSet{}
	s.cfg.Deep, s.cfg.Update, s.cfg.CompleteGraph, s.cfg.AllowWorldHolds = true, true, true, true
	s.target = "@world"
	p := s.solve(t.Context(), nil)
	r, err := s.checkFixes(t.Context(), exploreChoices(p, s.target), p, nil)
	if err != nil || len(r.Fixes) != 2 {
		t.Fatalf("world request: %+v %v", r, err)
	}
}
