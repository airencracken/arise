package main

import (
	"encoding/json"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/vdb"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func rescueFixture() rescueApproval {
	return rescueApproval{
		repairPlan: repairPlan{Schema: 1, Source: "repository", Verified: true,
			Cleanup: &cleanupPreview{Targets: []string{"=cat/old-1"}, Results: []cleanupItem{{CPV: "cat/old-1", Slot: "0", Repository: "gentoo"}}},
			Stages:  []rescueStage{{Targets: []string{"cat/pkg:0"}, Actions: []jsonAction{{Action: "upgrade", CPV: "cat/pkg-2", Domain: "ROOT", Slot: "0", Repository: "gentoo", MergeType: "source", UseEnabled: []string{"ssl"}}}}}},
		Operation: "rescue", Complete: true, Root: "/test", State: "abc", Recovery: []string{"cat/old-1", "cat/pkg-1"},
	}
}

func TestRescueSavedApprovalAndDrift(t *testing.T) {
	p := rescueFixture()
	digest, err := p.digest()
	if err != nil {
		t.Fatal(err)
	}
	p.Digest = digest
	dir := t.TempDir()
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	path, err := savePlanDocument("case", dir, data)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := reviewedRescueDigest("", "case", dir)
	if err != nil || hash != digest {
		t.Fatalf("saved approval: %s %v", hash, err)
	}
	for name, change := range map[string]func(*rescueApproval){
		"warning": func(p *rescueApproval) { p.Stages[0].Warnings = []string{"provider replaced first"} },
		"root":    func(p *rescueApproval) { p.Root = "/other" },
		"policy":  func(p *rescueApproval) { p.State = "xyz" },
		"stage":   func(p *rescueApproval) { p.Stages[0].Actions[0].UseEnabled = nil },
		"removal": func(p *rescueApproval) { p.Cleanup.Targets[0] = "=cat/other-1" },
		"backup":  func(p *rescueApproval) { p.Recovery = p.Recovery[:1] },
	} {
		changed := rescueFixture()
		change(&changed)
		fresh, err := changed.digest()
		if err != nil || validatePlanAuthorization(hash, fresh) == nil {
			t.Errorf("accepted drift in %s", name)
		}
	}
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(string(data), "cat/pkg-2", "cat/pkg-3")), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := reviewedRescueDigest("", "case", dir); err == nil {
		t.Fatal("accepted edited approval")
	}
}

func TestRescueCoverage(t *testing.T) {
	p := rescueFixture()
	pkg := vdb.Package{Category: "cat", Package: "pkg", Version: "1", Slot: "0"}
	old := vdb.Package{Category: "cat", Package: "old", Version: "1", Slot: "0"}
	for _, pkgs := range [][]vdb.Package{{old}, {old, pkg, pkg}} {
		if _, err := rescueCoverage(p.repairPlan, pkgs); err == nil {
			t.Fatal("accepted missing or ambiguous recovery slot")
		}
	}
	p.Stages = append(p.Stages, p.Stages[0])
	got, err := rescueCoverage(p.repairPlan, []vdb.Package{pkg, old})
	if err != nil || !slices.Equal(got, p.Recovery) {
		t.Fatalf("capture order or duplicates: %v %v", got, err)
	}
	p.Stages[0].Actions[0].CPV = "cat/old-2"
	if _, err := rescueCoverage(p.repairPlan, []vdb.Package{pkg, old}); err == nil {
		t.Fatal("reintroduced retired slot")
	}
}

func TestRescueStepRefusesUnexpectedActions(t *testing.T) {
	steps := rescueFixture().steps()
	for _, s := range steps {
		native := jsonPlan{Operation: s.operation, Complete: true, Targets: s.Targets, PlanSHA256: strings.Repeat("a", 64), Resolution: jsonResolution{Verified: true, Verification: resolve.VerificationVerified}}
		if s.operation == "install" {
			native.Actions = slices.Clone(s.Actions)
		} else {
			native.Uninstall = slices.Clone(s.Actions)
		}
		if err := s.matches(native); err != nil {
			t.Fatal(err)
		}
		bad := native
		bad.Warnings = []string{"The removal hooks of cat/pkg-1 may need packages that are replaced first: cat/lib-2"}
		if s.matches(bad) == nil {
			t.Fatal("accepted an unreviewed hook risk")
		}
		bad = native
		bad.Resolution.Verified = false
		if s.matches(bad) == nil {
			t.Fatal("accepted unverified native plan")
		}
		bad = native
		bad.Actions = append(slices.Clone(bad.Actions), jsonAction{CPV: "cat/new-1"})
		if s.matches(bad) == nil {
			t.Fatal("accepted extra install")
		}
		bad = native
		bad.Uninstall = append(slices.Clone(bad.Uninstall), jsonAction{CPV: "cat/new-1"})
		if s.matches(bad) == nil {
			t.Fatal("accepted extra removal")
		}
		if s.operation == "install" {
			native.Actions[0].UseEnabled = nil
		} else {
			native.Uninstall[0].Subslot = "3"
		}
		if s.matches(native) == nil {
			t.Fatal("accepted changed action")
		}
	}
}

func TestRescuePostStageRejectsDrift(t *testing.T) {
	s := rescueFixture().steps()[1]
	pkg := vdb.Package{Category: "cat", Package: "pkg", Version: "1", Slot: "0", Repository: "gentoo", IUse: []string{"+ssl"}}
	keep := pkg
	keep.Package = "other"
	old := []vdb.Package{pkg, keep}
	pkg.Version = "2"
	pkg.Use = []string{"ssl"}
	check := func(state rescueState, pkgs ...vdb.Package) error {
		return s.verifyInventory(rescueState{}, state, old, pkgs)
	}
	if err := check(rescueState{}, pkg, keep); err != nil {
		t.Fatal(err)
	}
	if check(rescueState{}, keep) == nil || check(rescueState{}, pkg) == nil || check(rescueState{}, pkg, keep, old[0]) == nil {
		t.Fatal("accepted unexpected inventory")
	}
	changed := rescueState{}
	changed.vdbEntries = map[string]string{"cat/other-1/RDEPEND": "different"}
	if check(changed, pkg, keep) == nil {
		t.Fatal("accepted unrelated metadata change")
	}
	pkg.Use = nil
	if check(rescueState{}, pkg, keep) == nil {
		t.Fatal("accepted missing USE flag")
	}
}

func TestRescueLockedAuthorization(t *testing.T) {
	cleanupFixture(t)
	p := rescueFixture()
	p.Root = commandRootPath("/")
	snapshot, err := p.snapshot()
	if err != nil {
		t.Fatal(err)
	}
	p.State = snapshot.digest()
	if err := os.WriteFile(filepath.Join(p.Root, "world_sets"), []byte("@private\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := p.backup(t.Context()); err == nil || !strings.Contains(err.Error(), "changed after review") {
		t.Fatalf("failed to reject stale world sets: %v", err)
	}
	if !jsonPreviewOnly("rescue", nil) || !jsonPreviewOnly("rescue", []string{"apply"}) || jsonPreviewOnly("rescue", []string{"plan"}) {
		t.Fatal("JSON mutation guard")
	}
}

func TestGuidedRescueReview(t *testing.T) {
	p := rescueFixture()
	p.Cleanup.Results[0].Reason = "retired slot"
	p.Stages[0].Actions[0].Reason = "test\nforged confirmation\x1b[2J"
	out := p.reviewSummary()
	for _, want := range []string{`"/test"`, "uninstall  cat/old-1:0::gentoo", "retired slot", "upgrade  cat/pkg-2:0::gentoo", "2 installed packages", "Rollback is manual"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %s", want, out)
		}
	}
	if strings.Index(out, "cat/old-1") > strings.Index(out, "cat/pkg-2") || strings.Contains(out, "\nforged") || strings.Contains(out, "\x1b") {
		t.Fatalf("misleading review: %q", out)
	}
}

func TestRescueDoesNotDeferDamageOnReinstalledPackage(t *testing.T) {
	p := rescueFixture()
	p.Targets = []string{"llvm-core/clang:19"}
	action := &p.Stages[0].Actions[0]
	action.CPV = "llvm-core/clang-19.1.7-r1"
	action.Action = "reinstall"
	f := rescueFinding{Area: "llvm", Subject: action.CPV, Problem: "driver shows no LLVM targets", Next: "arise doctor llvm"}
	p.Problems = []string{f.Subject + " " + f.Problem}
	report := rescueReport{DependenciesChecked: true, Findings: []rescueFinding{f}}
	if err := p.checkReport(report); err == nil {
		t.Fatal("same broken driver treated as unrelated after reinstall")
	}
	action.CPV = "cat/other-1"
	p.Targets = []string{"cat/other"}
	if err := p.checkReport(report); err != nil {
		t.Fatalf("unrelated existing problem: %v", err)
	}
}

func TestRescueReviewMatchesNativePreview(t *testing.T) {
	for _, abi := range []string{"", "4"} {
		actions := []resolve.PkgAction{{
			Atom: planTestAtom(t, "cat/pkg-2"), Action: "reinstall", Slot: "0", Repository: "gentoo",
			InstalledPhaseEnvABI: abi, Reason: "world target", UseFlags: map[string]bool{"ssl": true},
			Prerequisites: []string{"ROOT|cat/lib-1|0||gentoo"},
		}}
		step := rescueFixture().steps()[1]
		step.Actions = jsonActions(actions)
		out, err := json.Marshal(jsonPlan{
			Operation: "install", Targets: step.Targets, Complete: true, PlanSHA256: strings.Repeat("a", 64),
			Resolution: jsonResolution{Verified: true, Verification: resolve.VerificationVerified},
			Actions:    previewActions(actions),
		})
		if err != nil {
			t.Fatal(err)
		}
		var plan jsonPlan
		if err := json.Unmarshal(out, &plan); err != nil {
			t.Fatal(err)
		}
		if err := step.matches(plan); err != nil {
			t.Errorf("unchanged native preview (ABI %q): %v", abi, err)
		}
		if plan.Actions[0].ID == "" || plan.Actions[0].PhaseEnvRepair != (abi != "") {
			t.Fatal("lost native preview annotations")
		}
		plan.Actions[0].Prerequisites = nil
		if step.matches(plan) == nil {
			t.Error("accepted a changed prerequisite with the same action ID")
		}
	}
}
