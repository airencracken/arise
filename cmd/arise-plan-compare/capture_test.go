package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/airencracken/arise/internal/plancompare"
	"github.com/airencracken/arise/internal/planvalidate"
)

func TestWriteComparisonCaptureIsDeterministicAndAtomic(t *testing.T) {
	fixture := planvalidate.Fixture{
		Schema:    planvalidate.SchemaVersion,
		Request:   planvalidate.Request{Operation: "install", Targets: []string{}},
		Installed: []planvalidate.Package{}, Available: []planvalidate.Package{},
	}
	plan := planvalidate.Plan{
		Schema: planvalidate.SchemaVersion, Actions: []planvalidate.Action{},
		Decisions: planvalidate.DecisionLedger{Records: []planvalidate.DecisionRecord{}},
	}
	document := plancompare.CaptureDocument(fixture, plan)
	comparison := plancompare.ClassifiedComparison{
		Class: plancompare.ClassEquivalentValid, Equivalent: true,
		Differences: []plancompare.StateDifference{}, ActionDiagnostics: []plancompare.Difference{},
	}
	parent := t.TempDir()
	first := filepath.Join(parent, "first")
	second := filepath.Join(parent, "second")
	for _, directory := range []string{first, second} {
		if err := writeComparisonCapture(directory, "cat/pkg", "update", comparison, document, document, plancompare.ClassificationPolicy{}, comparisonInputs{AriseVerified: true, PortageResolved: true}); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"arise-state.json", "portage-state.json", "classification-policy.json", "inputs.json", "capture.json"} {
		left, err := os.ReadFile(filepath.Join(first, name))
		if err != nil {
			t.Fatal(err)
		}
		right, err := os.ReadFile(filepath.Join(second, name))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(left, right) {
			t.Fatalf("%s differs across deterministic captures", name)
		}
	}
	before, err := os.ReadFile(filepath.Join(first, "capture.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := writeComparisonCapture(first, "other", "install", comparison, document, document, plancompare.ClassificationPolicy{}, comparisonInputs{AriseVerified: true, PortageResolved: true}); err == nil {
		t.Fatal("existing capture was overwritten")
	}
	after, err := os.ReadFile(filepath.Join(first, "capture.json"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("failed capture changed committed output")
	}
	var manifest captureManifest
	if err := json.Unmarshal(before, &manifest); err != nil {
		t.Fatal(err)
	}
	if len(manifest.SemanticFeatures) != 1 || manifest.SemanticFeatures[0] != "operation:install" {
		t.Fatalf("capture semantic coverage = %v", manifest.SemanticFeatures)
	}
}

func TestOfflineReplayRevalidatesAndRejectsMixedEvidence(t *testing.T) {
	doc := plancompare.CaptureDocument(planvalidate.Fixture{Schema: 1, Request: planvalidate.Request{Operation: "update"}, Installed: []planvalidate.Package{}, Available: []planvalidate.Package{}}, planvalidate.Plan{Schema: 1, Actions: []planvalidate.Action{}})
	for _, success := range []bool{true, false} {
		dir := filepath.Join(t.TempDir(), "saved")
		inputs := comparisonInputs{AriseVerified: true, PortageResolved: success}
		if !success {
			inputs.Portage = []plancompare.Action{{CP: "cat/lib", Version: "1", Slot: "0"}, {CP: "cat/lib", Version: "2", Slot: "0"}}
		}
		// A cached verdict is deliberately wrong. Replay must recompute it.
		if err := writeComparisonCapture(dir, "@world", "update", plancompare.ClassifiedComparison{Class: plancompare.ClassBothInvalid}, doc, doc, plancompare.ClassificationPolicy{}, inputs); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", t.TempDir())
		result, err := replayCapture(dir)
		if err != nil || result.Accepted != success || result.Equivalent != success || result.EmergeCount != len(inputs.Portage) || !success && result.ComparisonClass != plancompare.ClassInconclusive {
			t.Fatalf("replay = %+v, %v", result, err)
		}
		for _, name := range captureFiles() {
			path := filepath.Join(dir, name)
			old, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, append(old, ' '), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := replayCapture(dir); err == nil {
				t.Fatalf("accepted changed %s", name)
			}
			if err := os.WriteFile(path, old, 0600); err != nil {
				t.Fatal(err)
			}
		}
	}
}
