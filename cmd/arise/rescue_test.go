package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/vdb"
)

func TestRepairCorpus(t *testing.T) {
	for _, scenario := range []string{"new-slot", "keyword", "masked", "both", "use", "cycle", "unavailable", "retained-broken"} {
		t.Run(scenario, func(t *testing.T) {
			cfg := resolve.DefaultResolveConfig()
			cfg.CompleteGraph = true
			cfg.ExplicitReinstall = true
			cfg.Oneshot = true
			pc := &portage.Config{MakeConf: map[string]string{"ARCH": "amd64"}, ACCEPT_KEYWORDS: []string{"amd64"}, ACCEPT_LICENSE: []string{"*"}}
			cfg.PortageConfig = pc
			leaf := &metadata.PackageMetadata{Repository: "gentoo", Category: "cat", Package: "leaf", Version: "2", SLOT: "0", EAPI: "8", KEYWORDS: "amd64", LICENSE: "MIT"}
			app := *leaf
			app.Package = "app"
			app.RDEPEND = ">=cat/leaf-2"
			nodes := graph.ResolverNodes{"cat/app": {AvailableVersions: []*metadata.PackageMetadata{&app}}, "cat/leaf": {AvailableVersions: []*metadata.PackageMetadata{leaf}}}
			expected := 0
			ok := true
			switch scenario {
			case "keyword", "both", "masked":
				if scenario != "masked" {
					leaf.KEYWORDS = "~amd64"
					expected++
				}
				if scenario != "keyword" {
					pc.PackageMask = []string{"cat/leaf"}
					expected++
				}
			case "use":
				app.RDEPEND = "cat/leaf[ssl]"
				leaf.IUSE = "ssl"
				expected++
			case "unavailable":
				delete(nodes, "cat/leaf")
				ok = false
			case "cycle":
				leaf.DEPEND = "cat/app"
				app.DEPEND = "cat/leaf"
				ok = false
			case "new-slot":
				leaf.SLOT = "1"
				app.RDEPEND = "cat/leaf:1"
			case "retained-broken":
				nodes["cat/old"] = &graph.PkgNode{InstalledVersions: []vdb.Package{{Category: "cat", Package: "old", Version: "1", Repository: "gentoo", Slot: "0", EAPI: "8", RDepend: "cat/vanished"}}}
				ok = false
			}
			p, err := solveRepairs(t.Context(), nodes, []string{"cat/app"}, cfg, repairPlan{})
			if err != nil || p.Verified != ok || len(p.Changes) != expected || ok && (len(p.Stages) != 1 || len(p.Stages[0].Actions) != 2) || !ok && len(p.Stages) != 0 {
				t.Fatalf("%+v %v", p, err)
			}
			if len(pc.PackageUseRules)+len(pc.PackageUnmask)+len(pc.PackageAcceptKeywordRules) != 0 {
				t.Fatal("policy escaped planning")
			}
		})
	}
}

func TestBinaryOnlyRepairClosure(t *testing.T) {
	demo := &binpkg.BinPkgInfo{Category: "cat", Package: "demo", Version: "2", Repository: "gentoo", Slot: "0", EAPI: "8", Path: "demo.gpkg.tar", RuntimeDeps: binpkg.RuntimeDependencies{RDepend: "cat/lib:1"}}
	lib := &binpkg.BinPkgInfo{Category: "cat", Package: "lib", Version: "1", Repository: "gentoo", Slot: "1", EAPI: "8", Path: "lib.gpkg.tar"}
	cfg := resolve.DefaultResolveConfig()
	cfg.ExplicitReinstall = true
	for _, items := range [][]*binpkg.BinPkgInfo{{demo}, {demo, lib}} {
		p, err := planBinarySnapshot(t.Context(), nil, items, []string{"cat/demo"}, cfg, repairPlan{})
		if err != nil || p.Verified != (len(items) == 2) || p.Verified && (len(p.Stages[0].Actions) != 2 || p.Stages[0].Actions[0].CPV != "cat/lib-1") {
			t.Fatalf("%+v %v", p, err)
		}
	}
}

func TestMountedLinkage(t *testing.T) {
	root := t.TempDir()
	tree, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Close()
	write := func(path string, data []byte) {
		t.Helper()
		path = filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0755); err != nil {
			t.Fatal(err)
		}
	}
	write("db/cat/app-1/NEEDED.ELF.2", []byte("X86_64;/usr/bin/demo;;;libexample.so;x86_64\n"))
	write("db/cat/lib-1/NEEDED.ELF.2", []byte("X86_64;/lib64/libexample.so;libexample.so;;;x86_64\n"))
	elf := make([]byte, 64)
	copy(elf, "\x7fELF\x02\x01")
	elf[18] = 62
	write("usr/bin/demo", elf)
	pkgs := []vdb.Package{{Category: "cat", Package: "app", Version: "1"}, {Category: "cat", Package: "lib", Version: "1"}}
	check := func(want int) {
		t.Helper()
		r := rescueReport{}
		if err := r.inspectLinkage(t.Context(), tree, filepath.Join(root, "db"), pkgs); err != nil || len(r.Findings) != want || want > 0 && !strings.Contains(r.Findings[0].Problem, "libexample.so") {
			t.Fatalf("%+v %v", r, err)
		}
	}
	check(2)
	write("lib64/libexample.so", []byte("bad"))
	check(2)
	elf[4] = 1
	write("lib64/libexample.so", elf)
	check(2)
	elf[4] = 2
	write("lib64/libexample.so", elf)
	check(0)
}

func TestIntermediateRepair(t *testing.T) {
	old := vdb.Package{Category: "cat", Package: "tool", Repository: "gentoo", Version: "1", Slot: "0", EAPI: "8"}
	mid := old.Metadata()
	mid.Version = "2"
	latest := old.Metadata()
	latest.Version = "3"
	latest.BDEPEND = ">=cat/tool-2"
	nodes := graph.ResolverNodes{"cat/tool": {AvailableVersions: []*metadata.PackageMetadata{mid, latest}, InstalledVersions: []vdb.Package{old}}}
	cfg := resolve.DefaultResolveConfig()
	cfg.ExplicitReinstall = true
	cfg.CompleteGraph = true
	p, err := solveRepairs(t.Context(), nodes, []string{"=cat/tool-3"}, cfg, repairPlan{})
	if err != nil || !p.Verified || len(p.Stages) != 2 || p.Stages[0].Actions[0].CPV != "cat/tool-2" || p.Stages[1].Actions[0].CPV != "cat/tool-3" {
		t.Fatalf("unexpected upgrade: %+v %v", p, err)
	}
	if nodes["cat/tool"].InstalledVersions[0].Version != "1" {
		t.Fatal("simulation mutated inventory")
	}
}

// Reduced from the public Gentoo 23.0 x86-64 Packages index. The metadata
// fingerprint is from the independently downloaded which-2.23-6 archive.
func TestGentooBinhostRescue(t *testing.T) {
	idx, err := binpkg.ReadPackagesIndex("testdata/rescue/Packages")
	if err != nil {
		t.Fatal(err)
	}
	info, err := binpkg.PackageInfoFromIndex(idx.Packages[0], t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if info.SelectionSHA256() != "000ec3a6d297c3e65e643c10549d06904790202dfe655200775cf3400ecc7a31" {
		t.Fatalf("archive selection differs: %+v", info)
	}
	for _, ver := range []string{"2.42-r4", "2.42-r5"} {
		installed := []vdb.Package{{Category: "sys-libs", Package: "glibc", Version: ver, Repository: "gentoo", Slot: "0", EAPI: "8"}}
		p, err := planBinarySnapshot(t.Context(), installed, []*binpkg.BinPkgInfo{info}, []string{"sys-apps/which"}, resolve.DefaultResolveConfig(), repairPlan{})
		if err != nil || p.Verified != (ver == "2.42-r5") || p.Verified && len(p.Stages[0].Actions) != 1 {
			t.Fatalf("glibc %s: %+v %v", ver, p, err)
		}
	}
}

func TestDamagedToolchainEntryPoints(t *testing.T) {
	root := t.TempDir()
	tree, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Close()
	for _, tc := range []struct{ category, pkg, path string }{{"dev-lang", "perl", "/usr/bin/perl"}, {"sys-devel", "gcc", "/usr/x86_64-pc-linux-gnu/gcc-bin/15/gcc"}, {"sys-libs", "glibc", "/usr/lib64/ld-linux-x86-64.so.2"}} {
		pkg := vdb.Package{Category: tc.category, Package: tc.pkg, Version: "1", Contents: "obj " + tc.path + " abc 1\n"}
		var report rescueReport
		report.inspectRuntime(tree, root, pkg)
		if len(report.Findings) != 1 || report.Findings[0].Subject != pkg.CPV() {
			t.Fatalf("%s: %+v", tc.pkg, report)
		}
	}
}
func TestBinaryOnlyRepairNeedsTransitiveSubslot(t *testing.T) {
	item := func(name, dep string) *binpkg.BinPkgInfo {
		return &binpkg.BinPkgInfo{Category: "cat", Package: name, Version: "1", Repository: "gentoo", Slot: "0", EAPI: "8", Path: name + ".gpkg.tar", RuntimeDeps: binpkg.RuntimeDependencies{RDepend: dep}}
	}
	app, lib, leaf := item("app", "cat/lib"), item("lib", "cat/leaf:0/2="), item("leaf", "")
	cfg := resolve.DefaultResolveConfig()
	cfg.ExplicitReinstall = true
	for _, abi := range []string{"", "1", "2"} {
		leaf.Subslot = abi
		p, err := planBinarySnapshot(t.Context(), nil, []*binpkg.BinPkgInfo{lib, app, leaf}, []string{"cat/app"}, cfg, repairPlan{})
		if err != nil || p.Verified != (abi == "2") {
			t.Fatalf("subslot %q: %+v %v", abi, p, err)
		}
		if !p.Verified && len(p.Stages) != 0 {
			t.Fatal("partial closure exposed")
		}
		if p.Verified {
			actions := p.Stages[0].Actions
			if len(actions) != 3 || actions[0].CPV != "cat/leaf-1" || actions[2].CPV != "cat/app-1" {
				t.Fatalf("wrong order: %v", actions)
			}
		}
	}
}

func TestKernelSelftestNeedsManualReview(t *testing.T) {
	root := t.TempDir()
	tree, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer tree.Close()
	pkg := vdb.Package{Category: "sys-kernel", Package: "gentoo-sources", Version: "7.1.3", Slot: "7.1.3"}
	dir := filepath.Join(root, "db", pkg.CPV())
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	const path = "/usr/src/linux-7.1.3-gentoo/tools/testing/selftests/tc-testing/action-ebpf"
	records := "EM_BPF;" + path + ";;;;em_bpf\n" +
		"X86_64;" + path + ".so;libtest.so;;;x86_64\n" +
		"X86_64;/usr/bin/missing;;;;x86_64\n"
	if err := os.WriteFile(filepath.Join(dir, "NEEDED.ELF.2"), []byte(records), 0644); err != nil {
		t.Fatal(err)
	}
	var report rescueReport
	if err := report.inspectLinkage(t.Context(), tree, filepath.Join(root, "db"), []vdb.Package{pkg}); err != nil {
		t.Fatal(err)
	}
	if len(report.Findings) != 3 || report.Findings[0].Area != "kernel-source" || report.Findings[1].Area != "elf" || report.Findings[2].Area != "elf" {
		t.Fatalf("misclassified missing ELF files: %+v", report.Findings)
	}
	first := report.Findings[0]
	p := rescueApproval{repairPlan: repairPlan{Problems: []string{first.Subject + " " + first.Problem}}}
	if !p.separateFinding(first) {
		t.Fatal("existing kernel test finding blocked unrelated repairs")
	}
	first.Problem += " changed"
	if p.separateFinding(first) {
		t.Fatal("ignored new damage after repair")
	}
	newer := vdb.Package{Category: pkg.Category, Package: pkg.Package, Version: "7.2", Slot: "7.2"}
	pkgs := []vdb.Package{pkg, newer}
	nodes := graph.ResolverNodes{pkg.CP(): {AvailableVersions: []*metadata.PackageMetadata{{SLOT: "7.2"}}, InstalledVersions: pkgs}}
	if pool, _ := retiredCandidates(pkgs, nodes, map[string]bool{pkg.CPV(): true}); len(pool) != 0 {
		t.Fatalf("offered to remove kernel sources without manual review: %v", pool)
	}
}

func TestRescueManualChecksWithoutIndex(t *testing.T) {
	root := t.TempDir()
	t.Setenv("ROOT", root)
	oldDB, oldIndex := *vdbDir, *dbPath
	t.Cleanup(func() { *vdbDir, *dbPath = oldDB, oldIndex })
	*vdbDir, *dbPath = filepath.Join(root, "db"), filepath.Join(root, "absent")
	dir := filepath.Join(*vdbDir, "sys-kernel/gentoo-sources-7.1.3")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{
		"SLOT": "7.1.3", "EAPI": "8", "repository": "gentoo", "CONTENTS": "",
		"NEEDED.ELF.2": "EM_BPF;/usr/src/linux-7.1.3/tools/testing/selftests/demo;;;;em_bpf\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0644); err != nil {
			t.Fatal(err)
		}
	}
	p, err := planRepairs(t.Context(), nil)
	if err != nil || p.Verified || p.Unresolved != 1 || len(p.Problems) != 1 || p.Attempts != 0 || len(p.Stages) != 0 || !strings.Contains(strings.Join(p.Limits, " "), "manual checks") {
		t.Fatalf("manual checks should be reported without a plan: %+v, %v", p, err)
	}
}
