package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/resolve"
)

func planTestAtom(t *testing.T, raw string) *atom.Atom {
	t.Helper()
	a, err := atom.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestWritePlanJSONIsVersionedDeterministicAndComplete(t *testing.T) {
	result := &resolve.ResolveResult{
		Install: []resolve.PkgAction{{
			Atom: planTestAtom(t, "dev-libs/example-2"), Action: "update", Reason: "world target",
			Slot: "0", Subslot: "2", Repository: "gentoo",
			UseFlags: map[string]bool{"zeta": true, "alpha": true, "debug": false}, Prerequisites: []string{"ROOT|dev-libs/dependency-1|0||gentoo"},
		}},
		BacktrackLevel:  1,
		DecisionHistory: []resolve.BacktrackDecision{{Kind: "version", Key: "dev-libs/example:0", From: "1", To: "2"}},
		Warnings:        []string{"example warning"},
		Verified:        true,
		Verification:    resolve.VerificationVerified,
	}
	result.DecisionLedger = resolve.DecisionLedger{
		Records: []resolve.CandidateDecision{{
			ID: "dev-libs/example-2|0|gentoo|available", Outcome: resolve.DecisionSelected,
			State: "available", CPV: "dev-libs/example-2", Slot: "0", Repository: "gentoo",
			ActionID: resolve.ActionIdentity(result.Install[0]), Reasons: []string{"world target"},
		}},
		EncodedBytes: 200,
	}
	cfg := resolve.DefaultResolveConfig()
	cfg.Update = true
	cfg.Backtrack = 20
	var first, second bytes.Buffer
	timings := planTimings{Total: 2 * time.Second, Solver: time.Second}
	if err := writePlanJSON(&first, []string{"@world"}, cfg, result, nil, timings); err != nil {
		t.Fatal(err)
	}
	if err := writePlanJSON(&second, []string{"@world"}, cfg, result, nil, timings); err != nil {
		t.Fatal(err)
	}
	if first.String() != second.String() {
		t.Fatal("JSON plan output is nondeterministic")
	}
	var document jsonPlan
	if err := json.Unmarshal(first.Bytes(), &document); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, first.String())
	}
	if document.Schema != 1 || !document.Complete || !document.Resolution.Verified || document.Resolution.Verification != resolve.VerificationVerified || document.Operation != "update" || document.Resolution.DurationNS != int64(2*time.Second) {
		t.Fatalf("document header = %#v", document)
	}
	if document.PlanSHA256 != "" || document.StateSHA256 != "" {
		t.Fatalf("unbound test plan unexpectedly authorized: %#v", document)
	}
	if len(document.Actions) != 1 || document.Actions[0].Domain != string(resolve.DomainROOT) || !reflect.DeepEqual(document.Actions[0].UseEnabled, []string{"alpha", "zeta"}) || !reflect.DeepEqual(document.Actions[0].UseDisabled, []string{"debug"}) {
		t.Fatalf("action = %#v", document.Actions)
	}
	if !reflect.DeepEqual(document.Actions[0].Prerequisites, result.Install[0].Prerequisites) {
		t.Fatalf("action prerequisites = %#v", document.Actions[0].Prerequisites)
	}
	if !reflect.DeepEqual(document.Resolution.Decisions, result.DecisionHistory) {
		t.Fatalf("decisions = %#v", document.Resolution.Decisions)
	}
	if !reflect.DeepEqual(document.Resolution.CandidateDecisions, result.DecisionLedger) {
		t.Fatalf("candidate decisions = %#v", document.Resolution.CandidateDecisions)
	}
}

func TestWritePlanJSONPreservesConflictedPartialPlan(t *testing.T) {
	result := &resolve.ResolveResult{
		Conflicts:       []string{"slot conflict"},
		ConflictDetails: []resolve.ConflictDetail{{Kind: "slot-conflict", Package: "dev-libs/example", Slot: "0", Message: "slot conflict"}},
	}
	var output bytes.Buffer
	if err := writePlanJSON(&output, []string{"dev-libs/example"}, resolve.DefaultResolveConfig(), result, errors.New("resolve failed"), planTimings{}); err != nil {
		t.Fatal(err)
	}
	var document jsonPlan
	if err := json.Unmarshal(output.Bytes(), &document); err != nil {
		t.Fatal(err)
	}
	if document.Complete || document.Error != "resolve failed" || len(document.Conflicts) != 1 || len(document.Details) != 1 || document.Actions == nil {
		t.Fatalf("partial plan = %#v", document)
	}
}

func TestWritePlanJSONPreservesStructuredIncompleteTelemetry(t *testing.T) {
	cause := &resolve.IncompleteCause{Kind: "timeout", Phase: "verification", Elapsed: time.Second, DecisionsUsed: 2, BacktracksUsed: 1, Message: "context deadline exceeded"}
	result := &resolve.ResolveResult{Verification: resolve.VerificationIncomplete, Incomplete: cause,
		Metrics: resolve.ResolveMetrics{CandidateEvaluations: 42, VerifierPasses: 3, CancellationChecks: 9, Allocations: 12, AllocatedBytes: 3456, CandidateCacheHits: 8, CandidateCacheMisses: 2}}
	var output bytes.Buffer
	if err := writePlanJSON(&output, []string{"@world"}, resolve.DefaultResolveConfig(), result, nil, planTimings{}); err != nil {
		t.Fatal(err)
	}
	var document jsonPlan
	if err := json.Unmarshal(output.Bytes(), &document); err != nil {
		t.Fatal(err)
	}
	if document.Complete || document.Resolution.Incomplete == nil || document.Resolution.Incomplete.Kind != "timeout" ||
		document.Resolution.CandidateEvaluations != 42 || document.Resolution.VerifierPasses != 3 || document.Resolution.CancellationChecks != 9 {
		t.Fatalf("incomplete telemetry = %#v", document.Resolution)
	}
	if document.Resolution.Allocations != 12 || document.Resolution.AllocatedBytes != 3456 {
		t.Fatalf("allocation telemetry = %#v", document.Resolution)
	}
	if document.Resolution.CandidateCacheHits != 8 || document.Resolution.CandidateCacheMisses != 2 {
		t.Fatalf("cache telemetry = %#v", document.Resolution)
	}
}

func TestSortedUseFlags(t *testing.T) {
	enabled, disabled := sortedUseFlags(map[string]bool{"z": true, "a": true, "m": false})
	if !reflect.DeepEqual(enabled, []string{"+a", "+z"}) || !reflect.DeepEqual(disabled, []string{"-m"}) {
		t.Fatalf("enabled=%v disabled=%v", enabled, disabled)
	}
}

func TestWritePlanJSONIncludesIndependentValidationWhenProvided(t *testing.T) {
	audit := &independentPlanAudit{
		fixture: planvalidate.Fixture{
			Schema:    planvalidate.SchemaVersion,
			Request:   planvalidate.Request{Operation: "install", Targets: []string{}},
			Installed: []planvalidate.Package{}, Available: []planvalidate.Package{},
		},
		plan: planvalidate.Plan{
			Schema: planvalidate.SchemaVersion, Actions: []planvalidate.Action{},
			Decisions: planvalidate.DecisionLedger{Records: []planvalidate.DecisionRecord{}},
		},
	}
	var output bytes.Buffer
	if err := writePlanJSON(&output, nil, resolve.DefaultResolveConfig(), &resolve.ResolveResult{}, nil, planTimings{Validation: audit}); err != nil {
		t.Fatal(err)
	}
	var document jsonPlan
	if err := json.Unmarshal(output.Bytes(), &document); err != nil {
		t.Fatal(err)
	}
	if document.IndependentValidation == nil ||
		document.IndependentValidation.Schema != planvalidate.SchemaVersion ||
		!reflect.DeepEqual(document.IndependentValidation.Fixture, audit.fixture) ||
		!reflect.DeepEqual(document.IndependentValidation.Plan, audit.plan) {
		t.Fatalf("independent validation JSON = %#v", document.IndependentValidation)
	}
}

func TestPlanWarnsAboutPreExistingIssuesWithoutFixture(t *testing.T) {
	result := &resolve.ResolveResult{Verified: true, Verification: resolve.VerificationVerified}
	var out bytes.Buffer
	if err := writePlanJSON(&out, []string{"@world"}, resolve.DefaultResolveConfig(), result, nil, planTimings{ValidationResult: &planvalidate.ValidationResult{Valid: true, PreExisting: 88}}); err != nil {
		t.Fatal(err)
	}
	var doc jsonPlan
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil || !doc.Complete || len(doc.Warnings) != 1 || !bytes.Contains(out.Bytes(), []byte("88 pre-existing")) || doc.IndependentValidation != nil {
		t.Fatalf("incomplete warning: %s %v", out.String(), err)
	}
}

func TestPhaseRepairExplainsReinstallAndKeepsSelectionReason(t *testing.T) {
	action := resolve.PkgAction{Atom: planTestAtom(t, "app-misc/demo-1"), Reason: "world target", Action: "reinstall", InstalledPhaseEnvABI: "4"}
	if !previewActions([]resolve.PkgAction{action})[0].PhaseEnvRepair || jsonActions([]resolve.PkgAction{action})[0].PhaseEnvRepair {
		t.Fatal("expected a repair annotation only in preview output")
	}
	got := jsonActions([]resolve.PkgAction{action})
	if len(got) != 1 || !bytes.Contains([]byte(got[0].Reason), []byte("phase environment ABI")) || action.Reason != "world target" {
		t.Fatalf("lost reason: %+v", got)
	}
	action.InstalledPhaseEnvABI = ""
	if previewActions([]resolve.PkgAction{action})[0].PhaseEnvRepair {
		t.Fatal("unmarked package reported as a repair")
	}
	if displayedActionReason(action) != action.Reason {
		t.Fatal("unmarked artifact blamed for reinstall")
	}
}

func TestWorldDeferralIsVisibleAndBoundToApproval(t *testing.T) {
	cfg := resolve.DefaultResolveConfig()
	cfg.Update = true
	targets := []string{"@world"}
	result := &resolve.ResolveResult{Verified: true, Verification: resolve.VerificationVerified}
	full := canonicalPlanSHA256(targets, cfg, result, "state")
	d := &resolve.WorldDeferral{Packages: []string{"cat/a-2"}, Reasons: []string{"phase order: cat/a-1 still needs cat/lib-1"}}
	result.DeferredUpdates = d
	result.Warnings = []string{d.Summary()}
	var out bytes.Buffer
	if err := writePlanJSON(&out, targets, cfg, result, nil, planTimings{StateSHA256: "state"}); err != nil {
		t.Fatal(err)
	}
	var plan jsonPlan
	if err := json.Unmarshal(out.Bytes(), &plan); err != nil || !reflect.DeepEqual(plan.DeferredUpdates, d) || !reflect.DeepEqual(plan.NextCheckArgs, []string{"rescue", "cycles"}) || plan.PlanSHA256 == "" || plan.PlanSHA256 == full {
		t.Fatalf("missing deferral or authorization: %v %s", err, out.String())
	}
	out.Reset()
	printResolutionWarnings(&out, result, true)
	if !bytes.Contains(out.Bytes(), []byte(d.Reasons[0])) {
		t.Fatal(out.String())
	}
	d.Packages[0] = "cat/b-2"
	if canonicalPlanSHA256(targets, cfg, result, "state") == plan.PlanSHA256 {
		t.Fatal("changing a deferred update reused approval")
	}
}
