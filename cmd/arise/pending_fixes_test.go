package main

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
)

func blockedPair(t *testing.T) (*exploreSession, pendingSet) {
	t.Helper()
	s := blockedPlayer()
	s.cfg.CompleteGraph = true
	v := s.graph.AddVersionFromRepository("cat/stream", "1", "0", "0", false, map[string]bool{"sound": true}, "amd64", "test")
	v.DependencyMetadataKnown, v.EAPI, v.IUse, v.Rdepend = true, "8", "+sound", "sound? ( cat/audio[opus] )"
	v = s.graph.AddVersionFromRepository("cat/audio", "1", "0", "0", false, map[string]bool{"opus": false}, "amd64", "test")
	v.DependencyMetadataKnown, v.EAPI, v.IUse = true, "8", "opus"
	set, err := draftArgs([]string{"cat/player", "--use", "cat/player:0 debug", "cat/stream", "--remove", "=cat/old-1"})
	if err != nil {
		t.Fatal(err)
	}
	return s, set
}

func TestPendingCombinedFixes(t *testing.T) {
	s, set := blockedPair(t)
	before := set.document()
	var r pendingReview
	if err := r.collect(set); err != nil {
		t.Fatal(err)
	}
	report, err := r.searchFixes(t.Context(), s, set)
	if err != nil || len(report.Fixes) != 2 || len(report.Blocked) != 4 || !slices.Equal(report.Later, []string{"=cat/old-1"}) {
		t.Fatalf("report %+v: %v", report, err)
	}
	for _, trial := range report.Blocked {
		if len(trial.Cleared) != 1 || len(trial.Remaining) != 1 || len(trial.Introduced) != 0 {
			t.Fatal(trial)
		}
	}
	for i, f := range report.Fixes {
		replay, err := f.Draft.requests()
		if err != nil {
			t.Fatal(err)
		}
		var next pendingReview
		if err := next.collect(replay); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(next.targets, r.targets) || !slices.Equal(next.later, r.later) || !next.use[useEdit{"cat/player:0", "debug"}] || len(next.use) != 3 {
			t.Fatal(f)
		}
		fresh, _ := blockedPair(t)
		p := fresh.solveTargets(t.Context(), next.targets, next.use)
		if !p.Verified || p.Builds != f.Builds || f.Builds != 4-2*i {
			t.Fatal(f, p.Problem)
		}
		if i == 0 && (!replay["cat/stream"].use[useEdit{"cat/audio:0", "opus"}] || !replay["cat/player"].use[useEdit{"cat/codec:2", "fast"}]) {
			t.Fatal(replay)
		}
	}
	if !reflect.DeepEqual(before, set.document()) {
		t.Fatal("trial changed original requests")
	}
}

func TestPendingFixesDiscloseIntroducedBlocker(t *testing.T) {
	s := blockedPlayer()
	for _, v := range s.graph.Packages["cat/player"].Versions {
		v.Rdepend += " !video? ( cat/audio[opus] )"
	}
	a := s.graph.AddVersionFromRepository("cat/audio", "1", "0", "0", false, map[string]bool{"opus": false}, "amd64", "test")
	a.IUse, a.EAPI, a.DependencyMetadataKnown = "opus", "8", true
	set := pendingSet{"cat/player": {target: "cat/player"}}
	var r pendingReview
	if err := r.collect(set); err != nil {
		t.Fatal(err)
	}
	report, err := r.searchFixes(t.Context(), s, set)
	if err != nil || len(report.Blocked) != 1 || len(report.Blocked[0].Introduced) != 1 || len(report.Fixes) != 1 {
		t.Fatal(report, err)
	}
}

func TestPendingFixNeverEditsRemoval(t *testing.T) {
	set, err := draftArgs([]string{"cat/player", "--remove", "=cat/codec-1"})
	if err != nil {
		t.Fatal(err)
	}
	key := useEdit{"cat/codec:2", "fast"}
	fixed := set.withFix(useDraft{key: true}, explorePlan{})
	if len(fixed["cat/codec"].use) != 0 || !fixed["cat/player"].use[key] {
		t.Fatal(fixed)
	}
	if _, err := fixed.document().requests(); err != nil {
		t.Fatal(err)
	}
}

func TestPendingFixesCancelledWithEdits(t *testing.T) {
	s, set := blockedPair(t)
	var r pendingReview
	if err := r.collect(set); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if report, err := r.searchFixes(ctx, s, set); !errors.Is(err, context.Canceled) || report.Checked != 0 {
		t.Fatalf("cancelled preview reported %v after %d trials", err, report.Checked)
	}
}

func TestPendingOnlyMixedFixWorks(t *testing.T) {
	s, set := blockedPair(t)
	// The player must keep video. The audio provider cannot enable opus.
	for _, v := range s.graph.Packages["cat/player"].Versions {
		v.RequiredUse = "video"
	}
	for _, v := range s.graph.Packages["cat/audio"].Versions {
		v.Rdepend = "opus? ( cat/unavailable )"
	}
	var r pendingReview
	if err := r.collect(set); err != nil {
		t.Fatal(err)
	}
	base := s.solveTargets(t.Context(), r.targets, nil)
	choice, err := draftChoice(exploreChoices(base, ""), "cat/codec:2", "fast", "fast")
	if err != nil || choice.on {
		t.Fatal("partial plan exposed a hypothetical edit as configured", choice, err)
	}
	result, err := r.searchFixes(t.Context(), s, set)
	if err != nil || len(result.Fixes) != 1 || result.Checked > maxFixTrials {
		t.Fatalf("wanted one combined fix: %+v %v", result, err)
	}
	f := result.Fixes[0]
	next, err := f.Draft.requests()
	if err != nil {
		t.Fatal(err)
	}
	var replay pendingReview
	if err := replay.collect(next); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.Changes, []string{"cat/codec:2 fast", "cat/stream:0 -sound"}) || !replay.use[useEdit{"cat/player:0", "debug"}] || !slices.Equal(r.later, replay.later) {
		t.Fatal(f)
	}
	if p := s.solveTargets(t.Context(), replay.targets, replay.use); !p.Verified || p.Builds != 3 {
		t.Fatal(p.Problem, p.Builds)
	}
}
