package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/vdb"
)

func cleanupFixture(t *testing.T) string {
	t.Helper()
	root, db, repo, config := writeMoveInstCommandFixture(t)
	t.Cleanup(setMoveInstGlobals(t, root, db, repo, config))
	old := *worldFile
	t.Cleanup(func() { *worldFile = old })
	*worldFile = filepath.Join(root, "world")
	write := func(path, value string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(value), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write(*worldFile, "cat/new\n")
	profile := filepath.Join(repo, "profiles/test")
	write(filepath.Join(profile, "packages"), "*cat/base\n")
	write(filepath.Join(profile, "make.defaults"), "ARCH=\"amd64\"\n")
	write(filepath.Join(profile, "eapi"), "8\n")
	write(filepath.Join(config, "repos.conf"), "[DEFAULT]\nmain-repo = gentoo\n[gentoo]\nlocation = "+repo+"\n")
	if err := os.Symlink(profile, filepath.Join(config, "make.profile")); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"cat/new-2", "cat/base-1", "cat/client-1"} {
		for k, v := range map[string]string{"CONTENTS": "", "EAPI": "8\n", "SLOT": "0\n", "repository": "gentoo\n", "BUILD_TIME": "100\n"} {
			write(filepath.Join(db, id, k), v)
		}
	}
	write(filepath.Join(db, "cat/client-1/RDEPEND"), "cat/old:0\n")
	return db
}

func TestTargetedDepcleanCLI(t *testing.T) {
	db := cleanupFixture(t)
	*jsonOutput = true
	args, err := commandPretendArgs("depclean", []string{"cat/old:0", "--pretend", "=cat/old-1::gentoo", "cat/new", "cat/base", "client"}, pretend)
	if err != nil || !*pretend || len(args) != 5 {
		t.Fatalf("arguments %v: %v", args, err)
	}
	preview := func(args ...string) cleanupPreview {
		t.Helper()
		out, _ := captureInfoOutput(t, func() int {
			if err := runDepclean(t.Context(), args); err != nil {
				t.Errorf("preview: %v", err)
			}
			return 0
		})
		var result cleanupPreview
		if err := json.Unmarshal([]byte(out), &result); err != nil {
			t.Fatalf("%q: %v", out, err)
		}
		return result
	}
	p := preview(args...)
	if len(p.Results) != 2 || p.Results[0].CPV != "cat/client-1" || p.Results[1].CPV != "cat/old-1" || len(p.Protected) != 2 {
		t.Fatalf("scope or dependency order: %+v", p)
	}
	if p := preview("cat/old"); len(p.Results) != 0 || len(p.Protected) != 1 || !strings.Contains(p.Protected[0].Reason, "cat/client-1") {
		t.Fatalf("outside consumer: %+v", p)
	}
	for _, bad := range []string{"cat/absent", "@world", "!cat/old", "cat/old:1", "--unknown"} {
		if err := runDepclean(t.Context(), []string{"cat/old", bad}); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(*worldFile), "world_sets"), []byte("@custom\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runDepclean(t.Context(), args); err == nil || !strings.Contains(err.Error(), "@custom") {
		t.Fatalf("unexpanded selection %v", err)
	}
	if err := os.WriteFile(filepath.Join(db, "cat/new-2/RDEPEND"), []byte("${DEPEND}"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runDepclean(t.Context(), args); err == nil || !strings.Contains(err.Error(), "doctor vdb") {
		t.Fatalf("invalid inventory: %v", err)
	}
	*pretend = false
	if err := runDepclean(t.Context(), args); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("live depclean: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(db, "cat/client-1/RDEPEND")); err != nil || string(got) != "cat/old:0\n" {
		t.Fatalf("installed state changed: %q, %v", got, err)
	}
}

func TestAutomaticRepairCombinesSupersededSlotVirtualAndRebuild(t *testing.T) {
	cleanupFixture(t)
	pkg := func(name, version, slot, dep string) vdb.Package {
		return vdb.Package{Category: "cat", Package: name, Version: version, Slot: slot, RDepend: dep, Repository: "gentoo", EAPI: "8"}
	}
	empty := pkg("stale", "1", "0", "cat/vanished")
	empty.Category = "virtual"
	pkgs := []vdb.Package{
		pkg("tool", "1", "1", "cat/missing"), pkg("tool", "2", "2", ""),
		pkg("wrapper", "1", "1", "cat/tool:1"), pkg("wrapper", "2", "2", ""),
		pkg("unrelated", "1", "1", ""), pkg("unrelated", "2", "2", ""),
		pkg("new", "1", "0", "cat/gone"), empty,
	}
	nodes := graph.ResolverNodes{}
	for _, p := range pkgs {
		if nodes[p.CP()] == nil {
			nodes[p.CP()] = &graph.PkgNode{}
		}
		n := nodes[p.CP()]
		n.InstalledVersions = append(n.InstalledVersions, p)
		if p.Version == "2" || p.Package == "new" {
			n.AvailableVersions = []*metadata.PackageMetadata{{Category: p.Category, Package: p.Package, Version: "2", SLOT: p.Slot, Repository: "gentoo", KEYWORDS: "amd64", LICENSE: "MIT", EAPI: "8"}}
		}
	}
	cfg := resolve.DefaultResolveConfig()
	cfg.ExplicitReinstall = true
	cfg.CompleteGraph = true
	cfg.Oneshot = true
	cfg.PortageConfig = &portage.Config{SystemSet: []string{"cat/base"}, MakeConf: map[string]string{"ARCH": "amd64"}, ACCEPT_KEYWORDS: []string{"amd64"}, ACCEPT_LICENSE: []string{"*"}}
	plan := func() repairPlan {
		t.Helper()
		p, err := (repairScenario{nodes: nodes, pkgs: pkgs, needs: map[string]bool{"cat/tool-1": true, "virtual/stale-1": true, "cat/new-1": true}, cfg: cfg}).planAutomatic(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := plan()
	if !p.Verified || p.Cleanup == nil || p.Cleanup.Before != 3 || p.Cleanup.After != 1 || len(p.Stages) != 1 || len(p.Stages[0].Actions) != 1 || p.Stages[0].Actions[0].CPV != "cat/new-2" {
		t.Fatalf("%+v", p)
	}
	var ids []string
	for _, item := range p.Cleanup.Results {
		ids = append(ids, item.CPV)
	}
	if !slices.Equal(ids, []string{"cat/wrapper-1", "cat/tool-1", "virtual/stale-1"}) || len(nodes["cat/tool"].InstalledVersions) != 2 {
		t.Fatalf("wrong removals or mutated input %v", ids)
	}
	scenario := repairScenario{nodes: nodes, pkgs: pkgs, cfg: cfg, automatic: true, needs: map[string]bool{"cat/tool-1": true, "virtual/stale-1": true, "cat/new-1": true}, targets: []string{"cat/tool:1", "cat/new:0", "virtual/stale:0"}}
	for i, opt := range []solveOptions{{Minimize: true}, {NoRemovals: true}, {Keep: []string{"cat/tool-1"}}} {
		r := solutionReport{Options: opt}
		if err := r.search(t.Context(), scenario); err != nil {
			t.Fatal(err)
		}
		if i == 0 && (len(r.Solutions) != 1 || r.Solutions[0].Builds != 1 || r.Solutions[0].Removals != 3) || i != 0 && len(r.Solutions) != 0 {
			t.Fatalf("%+v", r)
		}
	}
	if len(cfg.PortageConfig.SystemSet) != 1 || len(nodes["cat/tool"].InstalledVersions) != 2 {
		t.Fatal("solver changed input")
	}
	if err := os.WriteFile(*worldFile, []byte("cat/tool:1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if p := plan(); p.Verified || p.Cleanup != nil || len(p.Stages) != 0 {
		t.Fatalf("leaked partial plan despite world selection: %+v", p)
	}
}
func TestTargetedDepcleanChecksRecordedLinkage(t *testing.T) {
	db := cleanupFixture(t)
	*pretend = true
	*jsonOutput = true
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(db, name), []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("cat/client-1/RDEPEND", "")
	write("cat/old-1/NEEDED.ELF.2", "X86_64;/lib64/libdemo.so;libdemo.so;;;x86_64\n")
	write("cat/client-1/NEEDED.ELF.2", "X86_64;/usr/bin/app;;;libdemo.so\n")
	out, _ := captureInfoOutput(t, func() int {
		if err := runDepclean(t.Context(), []string{"cat/old"}); err != nil {
			t.Error(err)
		}
		return 0
	})
	var p cleanupPreview
	if err := json.Unmarshal([]byte(out), &p); err != nil || len(p.Results) != 0 || len(p.Protected) != 1 || !strings.Contains(p.Protected[0].Reason, "shared library needed by cat/client-1") {
		t.Fatalf("lost consumer: %s %v", out, err)
	}
	write("cat/client-1/NEEDED.ELF.2", "corrupt\n")
	if err := runDepclean(t.Context(), []string{"cat/old"}); err == nil || !strings.Contains(err.Error(), "NEEDED.ELF.2") {
		t.Fatalf("bad linkage accepted: %v", err)
	}
}

func TestCleanupOnlyAndIrreplaceableInstallations(t *testing.T) {
	cleanupFixture(t)
	cfg := resolve.DefaultResolveConfig()
	cfg.PortageConfig = &portage.Config{SystemSet: []string{"cat/base"}}
	stale := vdb.Package{Category: "virtual", Package: "retired", Version: "1", Slot: "0", RDepend: "cat/gone"}
	dirty := map[string]bool{stale.CPV(): true}
	p, err := (repairScenario{nodes: graph.ResolverNodes{}, pkgs: []vdb.Package{stale}, needs: dirty, cfg: cfg}).planAutomatic(t.Context())
	if err != nil || !p.Verified || len(p.Stages) != 0 || p.Cleanup == nil || !slices.Equal(p.Cleanup.Targets, []string{"=virtual/retired-1"}) {
		t.Fatalf("cleanup-only: %+v %v", p, err)
	}
	stale.Contents = "dir /usr/lib/retired\n"
	only := vdb.Package{Category: "cat", Package: "only", Version: "1", Slot: "1", RDepend: "cat/gone"}
	dirty[only.CPV()] = true
	nodes := graph.ResolverNodes{"cat/only": {AvailableVersions: []*metadata.PackageMetadata{{SLOT: "2"}}, InstalledVersions: []vdb.Package{only}}}
	if ids, _ := retiredCandidates([]vdb.Package{stale, only}, nodes, dirty); len(ids) != 0 {
		t.Fatalf("lost payload or sole installation %v", ids)
	}
	if err := os.Remove(*worldFile); err != nil {
		t.Fatal(err)
	}
	if _, err := cleanupRoots(*worldFile, cfg.PortageConfig); err == nil {
		t.Fatal("missing world treated as empty")
	}
}

func TestDepcleanAfterDeselectExcludesExistingOrphans(t *testing.T) {
	db := cleanupFixture(t)
	*pretend, *jsonOutput = true, true
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write(*worldFile, "cat/client\n")
	preview := func(args ...string) cleanupPreview {
		t.Helper()
		out, _ := captureInfoOutput(t, func() int {
			if err := runDepclean(t.Context(), args); err != nil {
				t.Errorf("preview: %v", err)
			}
			return 0
		})
		var p cleanupPreview
		if err := json.Unmarshal([]byte(out), &p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if p := preview("--after-deselect", "cat/client"); !slices.Equal(p.Targets, []string{"=cat/client-1", "=cat/old-1"}) {
		t.Fatalf("unrelated orphan included or dependency lost: %+v", p)
	}
	if p := preview(); !slices.Equal(p.Targets, []string{"=cat/new-2"}) {
		t.Fatalf("global preview lost system/world protection: %+v", p)
	}
	write(filepath.Join(db, "cat/new-2/RDEPEND"), "cat/old\n")
	if p := preview("--after-deselect", "cat/client"); !slices.Equal(p.Targets, []string{"=cat/client-1"}) || len(p.Protected) != 1 || !strings.Contains(p.Protected[0].Reason, "cat/new-2") {
		t.Fatalf("existing orphan lost its dependency: %+v", p)
	}
	write(filepath.Join(db, "cat/base-1/NEEDED.ELF.2"), "X86_64;/usr/bin/base;;;libclient.so\n")
	write(filepath.Join(db, "cat/client-1/NEEDED.ELF.2"), "X86_64;/lib64/libclient.so;libclient.so;;;x86_64\n")
	if p := preview("--after-deselect", "cat/client"); len(p.Results) != 0 {
		t.Fatalf("broke system linkage: %+v", p)
	}
	for _, args := range [][]string{{"--after-deselect"}, {"--after-deselect", "cat/new"}, {"--after-deselect", "cat/client", "cat/base"}} {
		if err := runDepclean(t.Context(), args); err == nil {
			t.Errorf("unexpected success %q", args)
		}
	}
	if got, err := os.ReadFile(*worldFile); err != nil || string(got) != "cat/client\n" {
		t.Fatalf("changed world: %q %v", got, err)
	}
}

func TestDepcleanInstalledStateWithBrokenWorldAndRecipeGuard(t *testing.T) {
	db := cleanupFixture(t)
	orig := *dbPath
	t.Cleanup(func() { *dbPath = orig })
	*dbPath = filepath.Join(t.TempDir(), "no-index")
	healthWrite(t, *worldFile, "cat/client\ncat/missing\n")
	healthWrite(t, filepath.Join(db, "cat/client-1/RDEPEND"), "cat/broken\n")
	const source = "EAPI=8\nSLOT=0\n"
	healthWrite(t, filepath.Join(db, "cat/client-1/client-1.ebuild"), source)
	check := func(want bool) {
		t.Helper()
		for _, args := range [][]string{nil, {"cat/old"}} {
			p, err := planDepclean(t.Context(), args)
			if err != nil || p.Before != 1 || p.After != 1 || slices.Contains(p.Targets, "=cat/old-1") == want {
				t.Fatalf("want recipe protection %t for %v: %+v %v", want, args, p, err)
			}
			if want && !slices.ContainsFunc(p.Protected, func(item cleanupItem) bool {
				return item.CPV == "cat/old-1" && strings.Contains(item.Reason, "matching ebuild for cat/client-1")
			}) {
				t.Fatalf("missing reason: %+v", p)
			}
		}
	}
	check(false)
	cache := filepath.Join(*repoPath, "metadata/md5-cache/cat/client-1")
	for _, test := range []struct {
		source, slot string
		match        bool
	}{{source, "0", true}, {source + "# changed", "0", false}, {source, "1", false}} {
		healthWrite(t, cache, "EAPI=8\nSLOT="+test.slot+"\nRDEPEND=cat/old\n_md5_="+metadata.SourceDigest([]byte(test.source))+"\n")
		check(test.match)
	}
	if _, err := os.Stat(*dbPath); !os.IsNotExist(err) {
		t.Fatal("created an index during depclean")
	}
}
