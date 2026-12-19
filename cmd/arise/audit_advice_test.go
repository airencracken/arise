package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/mergehistory"
	"github.com/airencracken/arise/internal/transactionlog"
	"github.com/airencracken/arise/internal/vdb"
	"github.com/airencracken/gentooling"
)

func TestAuditBinaryBreakEven(t *testing.T) {
	const id = "cat/demo-1"
	for _, test := range []struct {
		name          string
		host          string
		seconds, rate float64
		blocked       bool
		wantSpeed     bool
		wantText      string
	}{
		{"no rate", "https://example.org", 10, 0, false, true, "10 Mbps"},
		{"tie", "https://example.org", 10, 10, false, true, "same time"},
		{"slow connection", "https://example.org", 10, 5, false, true, "Estimated extra time"},
		{"fast connection", "https://example.org", 10, 20, false, true, "Estimated time saved"},
		{"local", "local", 10, 0, false, false, "Estimated time saved"},
		{"slower binary", "https://example.org", 21, 0, false, false, "Keep the source"},
		{"no binary timing", "https://example.org", 0, 0, false, false, "Median source merge"},
		{"blocked", "https://example.org", 10, 0, true, false, "Resolve the blockers"},
	} {
		t.Run(test.name, func(t *testing.T) {
			c := auditBinary{CPV: id, Installed: id, Source: test.host, Size: 12500000}
			if test.blocked {
				c.Blockers = []string{"ABI"}
			}
			d := mergeDurations{source: []float64{20}}
			if test.seconds > 0 {
				d.binary = []float64{test.seconds}
			}
			c.recommend(mergehistory.Prediction{}, 0, map[string]mergeDurations{id: d}, test.rate)
			raw, err := json.Marshal(c.Timing)
			var fields map[string]float64
			if err != nil || json.Unmarshal(raw, &fields) != nil {
				t.Fatal(err, string(raw))
			}
			if n, ok := fields["break_even_mbps"]; ok != test.wantSpeed || ok && n != 10 {
				t.Fatal(string(raw))
			}
			if test.host != "local" && test.rate == 0 && c.Timing.Saved != nil {
				t.Fatal("assumed a download rate")
			}
			var out strings.Builder
			c.write(&out)
			if !strings.Contains(out.String(), test.wantText) || !test.wantSpeed && strings.Contains(out.String(), "Break-even") {
				t.Fatal(out.String())
			}
		})
	}
}

func TestAuditBinaryEstimates(t *testing.T) {
	now := time.Unix(200000, 0)
	o := worldAuditOptions{from: now.Add(-time.Hour), now: now}
	const id = "cat/demo-1"
	p := vdb.Package{Category: "cat", Package: "demo", Version: "1", Repository: "gentoo"}
	item := func(kind string, sec int) transactionlog.Package {
		return transactionlog.Package{CPV: id, Repository: "gentoo", MergeType: kind, Started: now.Add(-time.Duration(sec) * time.Second), Completed: &now}
	}
	other, incomplete, previous := item("source", 9999), item("binary", 777), item("binary", 888)
	other.Repository = "overlay"
	incomplete.Completed = nil
	previous.CPV = "cat/demo-2"
	tx := transactionlog.Transaction{Packages: []transactionlog.Package{item("source", 60), item("source", 120), item("binary", 5), item("", 999), other, incomplete, previous}}
	samples := o.mergeDurations(transactionlog.Report{Transactions: []*transactionlog.Transaction{&tx}}, map[string]vdb.Package{id: p})
	h := mergehistory.Prediction{Seconds: 500, Samples: 8}
	base := auditBinary{Source: "https://example.org", Verification: "signed_metadata", CPV: id, Installed: id, Size: 12500000}
	c := base
	c.recommend(h, 20, samples, 10)
	if c.Timing.Saved == nil || *c.Timing.Saved != 75 || c.Timing.SourceSamples != 2 || c.Timing.BinarySamples != 1 || *c.Timing.Transfer != 10 {
		t.Fatalf("%+v", c.Timing)
	}
	var b strings.Builder
	c.write(&b)
	for _, want := range []string{"Median compile phase", "Median source merge", "Estimated transfer", "Estimated time saved", "(2 samples)", "(1 sample)"} {
		if !strings.Contains(b.String(), want) {
			t.Fatal(b.String())
		}
	}
	c = base
	c.Cached, c.Verification = true, "signed_archive"
	c.recommend(h, 0, samples, 0)
	if c.Timing.Transfer != nil || c.Timing.BreakEvenMbps != 0 || c.Timing.Saved == nil || *c.Timing.Saved != 85 {
		t.Fatalf("cached hosted archive: %+v", c.Timing)
	}
	c = base
	c.Source = "local"
	c.recommend(h, 0, samples, 10)
	if c.Timing.Transfer != nil || *c.Timing.Saved != 85 {
		t.Fatal(c.Timing)
	}
	c = base
	c.recommend(h, 0, samples, 1)
	if *c.Timing.Saved != -15 || !strings.Contains(c.Advice, "Keep the source") {
		t.Fatal(c)
	}
	for _, reason := range []string{"different version", "USE change", "blocker", "no rate", "legacy log"} {
		c = base
		d, rate := samples, 10.0
		switch reason {
		case "different version":
			c.CPV = "cat/demo-2"
		case "USE change":
			c.USE = []string{"+foo"}
		case "blocker":
			c.Blockers = []string{"ABI"}
		case "no rate":
			rate = 0
		case "legacy log":
			d = nil
		}
		c.recommend(h, 0, d, rate)
		if c.Timing.Saved != nil {
			t.Fatal(reason, c.Timing)
		}
	}
}

func TestAuditBinaryDisplaySettings(t *testing.T) {
	c := auditBinary{CPV: "cat/p-1", Settings: []auditSetting{
		{Name: "CFLAGS", Status: gentooling.BuildChanged, Basis: "installed", Local: "-O2", Binary: "-O1"},
		{Name: "CXXFLAGS", Status: gentooling.BuildChanged, Basis: "installed", Local: "-O2", Binary: "-O1"},
		{Name: "LDFLAGS", Status: gentooling.BuildChanged, Basis: "configured", Local: "-O2", Binary: "-O1"},
	}}
	var b strings.Builder
	c.write(&b)
	if !strings.Contains(b.String(), "CFLAGS, CXXFLAGS (installed)") || !strings.Contains(b.String(), "LDFLAGS (configured)") || strings.Count(b.String(), "-O1") != 2 {
		t.Fatal(b.String())
	}
}

func TestAuditBinaryReviewPriority(t *testing.T) {
	c := auditBinary{Source: "local", Installed: "cat/p-1", CPV: "cat/p-1", Settings: []auditSetting{{Name: "CFLAGS", Status: gentooling.BuildChanged}}}
	c.recommend(mergehistory.Prediction{}, 3600, nil, 0)
	if !strings.Contains(c.Advice, "CFLAGS") {
		t.Fatal(c.Advice)
	}
	c.USE = []string{"-foo"}
	if !strings.Contains(c.advice(), "USE") {
		t.Fatal(c.advice())
	}
	c.Blockers = []string{"conflict"}
	if !strings.Contains(c.advice(), "blocker") {
		t.Fatal(c.advice())
	}
}
