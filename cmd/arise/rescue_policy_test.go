package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/vdb"
)

func TestRecoveryPolicyScope(t *testing.T) {
	for _, cmd := range []string{"install", "update", "solve", "doctor"} {
		if _, _, err := recoveryOptions(t.Context(), cmd, []string{"--recovery-policy=targeted", "cat/p"}); err == nil {
			t.Errorf("accepted policy for %s", cmd)
		}
	}
	for _, args := range []string{"plan --binary cat/p", "plan @world", "plan", "apply", "bootstrap", "cache cat/p", "apply --recovery-policy strict cat/p"} {
		if _, _, err := recoveryOptions(t.Context(), "rescue", append(strings.Fields(args), "--recovery-policy=targeted")); err == nil {
			t.Errorf("accepted %s", args)
		}
	}
	for _, args := range []string{"plan --recovery-policy cat/p", "plan --recovery-policy=unsafe cat/p", "plan cat/p --recovery-policy"} {
		if _, _, err := recoveryOptions(t.Context(), "rescue", strings.Fields(args)); err == nil {
			t.Errorf("accepted %s", args)
		}
	}
	for _, mode := range []string{"plan", "apply"} {
		ctx, rest, err := recoveryOptions(t.Context(), "rescue", []string{mode, "--recovery-policy", "targeted", "cat/pkg:0"})
		if err != nil || !slices.Equal(rest, []string{mode, "cat/pkg:0"}) || ctx.Value(recoveryPolicyKey{}) != targetedRepair {
			t.Fatalf("%s %v %v", mode, rest, err)
		}
	}
}

func TestTargetedRecovery(t *testing.T) {
	cfg := resolve.DefaultResolveConfig()
	cfg.CompleteGraph, cfg.ExplicitReinstall, cfg.Oneshot = true, true, true
	cfg.PortageConfig = &portage.Config{MakeConf: map[string]string{"ARCH": "amd64"}, ACCEPT_KEYWORDS: []string{"amd64"}, ACCEPT_LICENSE: []string{"*"}}
	pkg := &metadata.PackageMetadata{Category: "cat", Package: "tool", Version: "2", Repository: "gentoo", EAPI: "8", SLOT: "0", KEYWORDS: "amd64", LICENSE: "MIT"}
	nodes := graph.ResolverNodes{"cat/tool": {AvailableVersions: []*metadata.PackageMetadata{pkg}}, "cat/old": {InstalledVersions: []vdb.Package{{Category: "cat", Package: "old", Version: "1", Repository: "gentoo", Slot: "0", EAPI: "8", RDepend: "cat/missing"}}}}
	for _, mode := range []string{"strict", "targeted", "strict"} {
		ctx, args, err := recoveryOptions(t.Context(), "rescue", []string{"plan", "--recovery-policy=" + mode, "cat/tool"})
		if err != nil {
			t.Fatal(err)
		}
		p, err := solveRepairs(ctx, nodes, args[1:], cfg, repairPlan{RecoveryPolicy: mode})
		if err != nil || p.Verified != (mode == "targeted") {
			t.Fatalf("%s %+v %v", mode, p, err)
		}
		if !p.Verified {
			continue
		}
		if len(p.Stages) != 1 || len(p.Stages[0].Deferred) != 1 {
			t.Fatalf("lost finding: %+v", p)
		}
		v := p.Stages[0].Deferred[0]
		if v.Package != "cat/old-1" || v.Requirement != "cat/missing" || v.DependencyClass != "RDEPEND" {
			t.Fatal(v)
		}
	}
}

func TestRecoveryPolicyApproval(t *testing.T) {
	p := rescueFixture()
	p.Cleanup = nil
	p.RecoveryPolicy = targetedRepair
	v := planvalidate.Violation{Kind: "unsatisfied-dependency", Package: "cat/old-1", Requirement: "cat/need", DependencyClass: "RDEPEND", Message: "missing"}
	p.Stages[0].Deferred = []planvalidate.Violation{v}
	hash, err := p.digest()
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(p)
	if err != nil || !strings.Contains(string(data), `"deferred_findings"`) || !strings.Contains(string(data), `"recovery_policy":"targeted"`) {
		t.Fatalf("%s %v", data, err)
	}
	step := p.steps()[0]
	if step.findings != 1 || strings.Contains(strings.Join(p.command(t.Context(), step).Args, " "), "recovery-policy") {
		t.Fatal("policy leaked to child or lost count")
	}
	report := rescueReport{DependenciesChecked: true, dependencies: []planvalidate.Violation{v}, Findings: []rescueFinding{{Area: "deps", Subject: v.Package, Problem: v.Message}}}
	if err := p.checkReport(report); err != nil {
		t.Fatal(err)
	}
	p.RecoveryPolicy = "strict"
	if h, _ := p.digest(); h == hash || p.checkReport(report) == nil {
		t.Error("ignored policy change")
	}
	p.RecoveryPolicy = targetedRepair
	p.Stages[0].Deferred[0].Requirement = "cat/other"
	if h, _ := p.digest(); h == hash || p.checkReport(report) == nil {
		t.Error("ignored same-count substitution")
	}
}
