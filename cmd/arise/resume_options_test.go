package main

import (
	"flag"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/buildusage"
	"github.com/airencracken/arise/internal/rebuild"
	"github.com/airencracken/arise/internal/resolve"
)

func TestResumeShortOptionsCountAsExplicit(t *testing.T) {
	flags := flag.NewFlagSet("arise", flag.ContinueOnError)
	flags.Bool("B", false, "")
	flags.Int("j", 0, "")
	if err := flags.Parse([]string{"-B=false", "-j", "2"}); err != nil {
		t.Fatal(err)
	}
	explicit := explicitResumeFlags(flags)
	if !explicit["buildpkgonly"] || !explicit["jobs"] {
		t.Fatal("short resume flags were ignored", explicit)
	}
}

func TestResumeOptionsPreserveBuildBinaryAndJobsAndRejectRootDrift(t *testing.T) {
	current := &resolve.ResumeOptions{Root: "/alt", VDB: "/alt/var/db/pkg", ConfigRoot: "/alt/etc/portage",
		WorldFile: "/alt/var/lib/portage/world", BinpkgDir: "/default"}
	saved := *current
	saved.BuildPkgOnly, saved.UsePkgOnly, saved.RequireSignature = true, true, true
	saved.Jobs, saved.LoadAverage = 4, 2.5
	saved.BinpkgDir, saved.TrustedKeyring = "/saved", "/keyring"
	var cfg resolve.ResolveConfig
	if err := restoreResumeOptions(&cfg, current, &saved, nil); err != nil || !cfg.BuildPkgOnly || !cfg.UsePkgOnly ||
		cfg.Jobs != 4 || cfg.LoadAverage != 2.5 || cfg.BinpkgDir != "/saved" {
		t.Fatal(cfg, err)
	}
	var build rebuild.RebuildConfig
	applyResumeBuildOptions(&build, &saved)
	if !build.BuildOnly || !build.BuildPackage || !build.BinaryPackageRequireSignature ||
		build.BinaryPackageTrustedKeyring != "/keyring" || build.PackageDir != "/saved" {
		t.Fatal("build settings were not restored")
	}
	if err := restoreResumeOptions(&cfg, current, &saved, map[string]bool{"buildpkgonly": true}); err == nil ||
		!strings.Contains(err.Error(), "--buildpkgonly") {
		t.Fatal("explicit build option conflict was accepted", err)
	}
	for _, modify := range []func(*resolve.ResumeOptions){
		func(o *resolve.ResumeOptions) { o.Root = "/" },
		func(o *resolve.ResumeOptions) { o.VDB = "/another/vdb" },
		func(o *resolve.ResumeOptions) { o.ConfigRoot = "/another/config" },
		func(o *resolve.ResumeOptions) { o.WorldFile = "/another/world" },
	} {
		next := *current
		modify(&next)
		if err := restoreResumeOptions(&cfg, &next, &saved, nil); err == nil {
			t.Fatal("resume was accepted against different root context")
		}
	}
}
func TestResumeBindsCleanerAndRestoresConfirmation(t *testing.T) {
	var cfg resolve.ResolveConfig
	saved := &resolve.ResumeOptions{Ask: true, PythonRepair: "cohort-a"}
	for _, other := range []string{"", "cohort-b"} {
		if err := restoreResumeOptions(&cfg, &resolve.ResumeOptions{PythonRepair: other}, saved, nil); err == nil {
			t.Fatal("accepted foreign checkpoint")
		}
	}
	if err := restoreResumeOptions(&cfg, saved, saved, nil); err != nil || !cfg.Ask {
		t.Fatalf("lost confirmation: %+v %v", cfg, err)
	}
}

func TestSmartJobsApprovalAndResume(t *testing.T) {
	current := &resolve.ResumeOptions{Jobs: 2}
	saved := *current
	saved.SmartJobs = true
	cfg := resolve.ResolveConfig{}
	if err := restoreResumeOptions(&cfg, current, &saved, map[string]bool{"smart-jobs": true}); err == nil {
		t.Fatal("ignored conflicting scheduling mode")
	}
	if err := restoreResumeOptions(&cfg, current, &saved, nil); err != nil || !cfg.SmartJobs {
		t.Fatal(cfg, err)
	}
	result := &resolve.ResolveResult{Verified: true, Install: []resolve.PkgAction{{Atom: planTestAtom(t, "cat/a-1")}, {Atom: planTestAtom(t, "cat/b-1")}, {Atom: planTestAtom(t, "cat/c-1")}}}
	original := canonicalPlanSHA256(nil, cfg, result, "state")
	cfg.ReadyRank = []int{1, 0, 2}
	if original == canonicalPlanSHA256(nil, cfg, result, "state") {
		t.Fatal("approval did not bind queue ranks")
	}
	result.Uninstall = []resolve.PkgAction{{Atom: planTestAtom(t, "cat/old-1")}}
	if s := planSchedule(result, cfg, mergeEstimates{}); s == nil || s.Rank != nil || !strings.Contains(s.Reason, "blocker") {
		t.Fatalf("unexpected removal schedule: %+v", s)
	}
}

func TestBuildBudgetResumeAndApproval(t *testing.T) {
	current := &resolve.ResumeOptions{SmartJobs: true, Jobs: 3}
	saved := *current
	saved.JobsCPUs, saved.JobsMemoryMiB = 4, 2048
	var cfg resolve.ResolveConfig
	for _, name := range []string{"jobs-cpus", "jobs-memory-mib"} {
		if err := restoreResumeOptions(&cfg, current, &saved, map[string]bool{name: true}); err == nil {
			t.Fatal("overrode saved budget", name)
		}
	}
	if err := restoreResumeOptions(&cfg, current, &saved, nil); err != nil || cfg.JobsCPUs != 4 || cfg.JobsMemoryMiB != 2048 {
		t.Fatal(cfg, err)
	}
	root := t.TempDir()
	t.Setenv("ROOT", root)
	a := resolve.PkgAction{Atom: planTestAtom(t, "cat/a-1"), Repository: "test"}
	b := a
	b.MergeType = "binary"
	sample := buildusage.Sample{Package: "cat/a", Repository: "test", CPV: "cat/a-0", Peak: buildusage.Cost{MemoryMiB: 300, MilliCPU: 1500}}
	if err := buildusage.Save(root, sample); err != nil {
		t.Fatal(err)
	}
	result := &resolve.ResolveResult{Verified: true, Install: []resolve.PkgAction{a, b}}
	s := planSchedule(result, cfg, mergeEstimates{err: flag.ErrHelp})
	if s.Resources == nil || s.Resources.Costs[0] != sample.Peak || s.Resources.Costs[1] != (buildusage.Cost{}) || s.Resources.Budget.MemoryMiB != 2048 {
		t.Fatal(s)
	}
	cfg.Resources = s.Resources
	digest := canonicalPlanSHA256(nil, cfg, result, "state")
	cfg.Resources.Costs[0].MemoryMiB++
	if canonicalPlanSHA256(nil, cfg, result, "state") == digest {
		t.Fatal("costs missing from approval")
	}
}

func TestCompilerJobsBoundToReviewAndResume(t *testing.T) {
	saved := &resolve.ResumeOptions{CompilerJobs: 4}
	var cfg resolve.ResolveConfig
	if err := restoreResumeOptions(&cfg, &resolve.ResumeOptions{}, saved, map[string]bool{"compiler-jobs": true}); err == nil {
		t.Fatal("ignored pool size change")
	}
	if err := restoreResumeOptions(&cfg, &resolve.ResumeOptions{}, saved, nil); err != nil || cfg.CompilerJobs != 4 {
		t.Fatal(cfg, err)
	}
	result := &resolve.ResolveResult{Verified: true}
	before := canonicalPlanSHA256(nil, cfg, result, "state")
	cfg.CompilerJobs = 3
	if before == canonicalPlanSHA256(nil, cfg, result, "state") {
		t.Fatal("compiler budget not bound to approval")
	}
}
