package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
)

func TestExploreIndependentFlagCosts(t *testing.T) {
	s := blockedPlayer()
	groups := exploreChoices(s.solve(t.Context(), nil), s.target)
	d := useDraft{{"cat/codec:2", "fast"}: true, {"cat/player:0", "debug"}: true}
	before := s.solve(t.Context(), d)
	snapshot := maps.Clone(d)
	r, err := s.compareFlags(t.Context(), groups, before, d, []string{"video", "cat/codec:2:fast", "debug"})
	if err != nil || !r.Baseline.Verified || len(r.Trials) != 3 || !maps.Equal(d, snapshot) {
		t.Fatal(r, err)
	}
	video, codec, debug := r.Trials[0], r.Trials[1], r.Trials[2]
	if video.Enabled || video.Delta == nil || video.Delta.Builds != -1 || video.Delta.Removals != 0 || !slices.Contains(video.UseArgs, "--use=cat/player:0:-video") {
		t.Fatal(video)
	}
	if codec.Enabled || codec.Preview.Verified || codec.Delta != nil || codec.Preview.Problem == "" {
		t.Fatal(codec)
	}
	if debug.Enabled || debug.Delta == nil || debug.Delta.Builds != 0 || !slices.Equal(debug.UseArgs, []string{"--use=cat/codec:2:fast"}) {
		t.Fatal(debug)
	}
	var buf bytes.Buffer
	if err := r.write(&buf, true); err != nil {
		t.Fatal(err)
	}
	var report flagCostReport
	if json.Unmarshal(buf.Bytes(), &report) != nil || len(report.Trials) != 3 || report.Trials[1].Delta != nil || !strings.Contains(buf.String(), `"estimated_serial_merge_seconds":null`) {
		t.Fatal(buf.String())
	}
	buf.Reset()
	r.Baseline.Warnings = []string{"existing issue"}
	r.Trials[0].Preview.Warnings = []string{"existing issue", "new issue"}
	if err := r.write(&buf, false); err != nil || !strings.Contains(buf.String(), "-1 build") || !strings.Contains(buf.String(), "Serial unknown") || !strings.Contains(buf.String(), "Blocked") || strings.Count(buf.String(), "existing issue") != 1 || !strings.Contains(buf.String(), "new issue") {
		t.Fatal(buf.String(), err)
	}
}

func TestExploreCostCoverage(t *testing.T) {
	a := explorePlan{Verified: true, Builds: 1, Timed: 1, Sized: 1, MergeSeconds: 100, DownloadBytes: 10}
	b := explorePlan{Verified: true, Builds: 2, Timed: 2, Sized: 2, MergeSeconds: 150, DownloadBytes: 5, Removals: 1}
	d := planCostDelta(a, b)
	if d == nil || d.Removals != 1 || d.Serial == nil || *d.Serial != 50 || d.Download == nil || *d.Download != -5 {
		t.Fatal(d)
	}
	b.Sized = 1
	if diff := planCostDelta(a, b); diff.Download != nil || diff.Serial == nil {
		t.Fatal(diff)
	}
	a.Timed = 0
	if diff := planCostDelta(a, b); diff.Serial != nil || diff.Download != nil {
		t.Fatal(diff)
	}
	if delta := planCostDelta(explorePlan{Verified: true}, explorePlan{Verified: true}); delta.Download == nil || delta.Serial == nil || *delta.Serial != 0 {
		t.Fatal(delta)
	}
	a.deferred = true
	if planCostDelta(a, b) != nil || planCostDelta(b, a) != nil || planCostDelta(explorePlan{}, b) != nil {
		t.Fatal("compared incomplete plans")
	}
}

func TestExploreCostInputs(t *testing.T) {
	s := blockedPlayer()
	p := s.solve(t.Context(), nil)
	g := exploreChoices(p, s.target)
	for _, args := range [][]string{{"--cost", "debug", "--fixes"}, {"--cost", "debug", "--graph", "dot"}, {"--cost", "debug", "--keywords"}, {"--cost"}} {
		if err := new(exploreOptions).parse(args); err == nil {
			t.Fatal(args)
		}
	}
	for _, names := range [][]string{{"missing"}, {"video", "cat/player:0:video"}, {"cat/codec:1:fast"}, {"-video"}} {
		if _, err := s.compareFlags(t.Context(), g, p, nil, names); err == nil {
			t.Fatal(names)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if r, err := s.compareFlags(ctx, g, p, nil, []string{"debug"}); !errors.Is(err, context.Canceled) || len(r.Trials) > 0 {
		t.Fatal(r, err)
	}
	g[1][0].lock = "masked"
	if _, err := s.compareFlags(t.Context(), g, p, nil, []string{"cat/codec:2:fast"}); err == nil {
		t.Fatal("accepted profile lock")
	}
}
