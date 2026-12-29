package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/upgradehistory"
	"github.com/airencracken/arise/internal/vdb"
)

func TestCleanupDigestAndWorldDrift(t *testing.T) {
	db := cleanupFixture(t)
	healthWrite(t, *worldFile, "cat/client\n")
	review := func(args ...string) string {
		t.Helper()
		p, _, _, err := reviewCleanup(t.Context(), args)
		if err != nil || !p.Complete || len(p.PlanSHA256) != 64 {
			t.Fatalf("%+v %v", p, err)
		}
		return p.PlanSHA256
	}
	a := review("--after-deselect", "cat/client")
	if a != review("--after-deselect", "cat/client") {
		t.Fatal("unstable approval")
	}
	healthWrite(t, filepath.Join(db, "cat/client-1/BUILD_TIME"), "200\n")
	if a == review("--after-deselect", "cat/client") {
		t.Fatal("approval survived VDB change")
	}
	c := cleanupCommit{entries: []string{"cat/client"}}
	if err := c.prepare(); err != nil {
		t.Fatal(err)
	}
	healthWrite(t, *worldFile, "cat/client\ncat/new\n")
	if err := c.finish(); err == nil {
		t.Fatal("overwrote changed world")
	}
	contents, err := os.ReadFile(*worldFile)
	if err != nil || string(contents) != "cat/client\ncat/new\n" {
		t.Fatalf("%s %v", contents, err)
	}
}

func TestCleanupCostsAndRank(t *testing.T) {
	db := cleanupFixture(t)
	root := filepath.Dir(*worldFile)
	healthWrite(t, filepath.Join(root, "object"), "1234567")
	if err := os.Link(filepath.Join(root, "object"), filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	for id, path := range map[string]string{"cat/client-1": "object", "cat/old-1": "alias"} {
		healthWrite(t, filepath.Join(db, id, "CONTENTS"), "obj /"+path+" d41d8cd98f00b204e9800998ecf8427e 1\n")
	}
	savedDB, savedCache := *dbPath, *binpkgDir
	*dbPath, *binpkgDir = filepath.Join(root, "absent"), t.TempDir()
	t.Cleanup(func() { *dbPath, *binpkgDir = savedDB, savedCache })
	*jsonOutput = true
	out, _ := captureInfoOutput(t, func() int {
		if err := auditCleanup(t.Context(), "cleanup", nil); err != nil {
			t.Fatal(err)
		}
		return 0
	})
	var impact cleanupImpact
	if err := json.Unmarshal([]byte(out), &impact); err != nil || impact.Bytes != 7 || len(impact.Rows) < 2 || impact.Rows[0].Bytes != 7 || len(impact.Warnings) == 0 {
		t.Fatalf("unexpected audit: %v %s", err, out)
	}
}

func TestDependencyAuditMissingInherited(t *testing.T) {
	p := vdb.Package{Category: "sys-process", Package: "cronie", Version: "1", Use: []string{"pam"}, RDepend: "pam? ( sys-libs/pam:0/6= )"}
	m := metadata.PackageMetadata{RDEPEND: "pam? ( sys-libs/pam:= ) !pam? ( cat/disabled ) >=sys-process/cronbase-0.3.2 !cat/blocked || ( cat/one cat/two )", INHERITED: "cron"}
	got := missingDeclarations(p, m)
	if len(got) != 1 || got[0].Atom != ">=sys-process/cronbase-0.3.2" || got[0].Class != "RDEPEND" || got[0].Inherited != "cron" {
		t.Fatalf("%+v", got)
	}
}

func TestWhyKeepRecordedLinkage(t *testing.T) {
	db := cleanupFixture(t)
	old := *dbPath
	*dbPath = filepath.Join(t.TempDir(), "no-index")
	t.Cleanup(func() { *dbPath = old })
	healthWrite(t, filepath.Join(db, "cat/new-2/NEEDED.ELF.2"), "X86_64;/bin/new;;;libold.so\n")
	healthWrite(t, filepath.Join(db, "cat/old-1/NEEDED.ELF.2"), "X86_64;/lib/libold.so;libold.so;;\n")
	report, err := explainInstalled(t.Context(), []string{"--keep", "cat/old:0"})
	if err != nil || len(report.Keep) != 1 || report.Keep[0].NewRuntime != 1 || len(report.Results[0].ELF) != 1 || len(report.Results[0].WorldPath) != 2 || report.Results[0].WorldPath[1].Class != "ELF" {
		t.Fatalf("%+v %v", report, err)
	}
	got := report.Keep[0].Consumers
	if !slices.ContainsFunc(got, func(c keepConsumer) bool { return c.CPV == "cat/client-1" && c.Runtime }) || !slices.ContainsFunc(got, func(c keepConsumer) bool { return c.CPV == "cat/new-2" && c.ELF }) {
		t.Fatalf("%+v", got)
	}
}

func TestWhyKeepRecipeRequiresAvailableProviders(t *testing.T) {
	p := vdb.Package{Category: "cat", Package: "client", Version: "1", Slot: "0", Repository: "gentoo"}
	cfg := &portage.Config{MakeConf: map[string]string{"ARCH": "amd64"}, ACCEPT_KEYWORDS: []string{"amd64"}}
	m := &metadata.PackageMetadata{Category: "cat", Package: "client", Version: "2", Repository: "gentoo", KEYWORDS: "amd64", EAPI: "8", SLOT: "0", RDEPEND: "cat/lib:2"}
	node := &graph.PkgNode{AvailableVersions: []*metadata.PackageMetadata{m}}
	check := planvalidate.DependencyProbe([]planvalidate.Package{{CPV: "cat/lib-2", EAPI: "8", Slot: "2"}})
	if id := alternativeRecipe(p, node, cfg, check); id != "cat/client-2" {
		t.Fatalf("missing upgrade: %s", id)
	}
	m.RDEPEND = "cat/lib:1"
	if id := alternativeRecipe(p, node, cfg, check); id != "" {
		t.Fatalf("still requires old slot: %s", id)
	}
	m.RDEPEND = "cat/lib:2"
	m.KEYWORDS = "~amd64"
	if id := alternativeRecipe(p, node, cfg, check); id != "" {
		t.Fatalf("masked: %s", id)
	}
}

func TestWorldHealthNewOrphansOnly(t *testing.T) {
	db := cleanupFixture(t)
	healthWrite(t, *worldFile, "cat/client\n")
	h := beginWorldHealth(t.Context(), []string{"@world"}, resolve.ResolveConfig{Update: true}, t.TempDir())
	healthWrite(t, filepath.Join(db, "cat/client-1/RDEPEND"), "cat/missing\n")
	var out bytes.Buffer
	h.report(t.Context(), &out)
	if !strings.Contains(out.String(), "arise doctor deps") || !strings.Contains(out.String(), "arise --pretend depclean =cat/old-1") || strings.Contains(out.String(), "cat/new-2") {
		t.Fatal(out.String())
	}
	h = beginWorldHealth(t.Context(), []string{"cat/client"}, resolve.ResolveConfig{Update: true}, t.TempDir())
	out.Reset()
	h.report(t.Context(), &out)
	if out.Len() > 0 {
		t.Fatal(out.String())
	}
	before := cleanupPreview{Results: []cleanupItem{{CPV: "cat/a-1", Slot: "0"}}}
	after := cleanupPreview{Results: []cleanupItem{{CPV: "cat/a-2", Slot: "0"}, {CPV: "cat/a-3", Slot: "1"}}}
	if got := newlyOrphaned(before, after); !slices.Equal(got, []string{"cat/a-3"}) {
		t.Fatal(got)
	}
}

func TestWhyKeepAlreadyBrokenChoice(t *testing.T) {
	db := cleanupFixture(t)
	old := *dbPath
	*dbPath = filepath.Join(t.TempDir(), "no-index")
	t.Cleanup(func() { *dbPath = old })
	healthWrite(t, filepath.Join(db, "cat/client-1/BDEPEND"), "|| ( ( cat/old cat/missing ) cat/gone )\n")
	healthWrite(t, filepath.Join(db, "cat/client-1/RDEPEND"), "\n")
	r, err := explainInstalled(t.Context(), []string{"--keep", "cat/old"})
	if err != nil || len(r.Keep) != 1 || r.Keep[0].NewBuild != 0 || !strings.Contains(r.Keep[0].Protection, "conservative") {
		t.Fatalf("confused old damage with new requirements: %+v %v", r, err)
	}
}

func TestCommandsNeverIgnoreInstallOnlyModes(t *testing.T) {
	for _, value := range []*bool{preflightOnly, fetchOnly, buildPkgOnly, onlydeps} {
		before := *value
		*value = true
		for cmd := range commandHelp {
			if cmd == "install" {
				continue
			}
			if err := checkInstallModes(cmd); err == nil || !strings.Contains(err.Error(), "--pretend") {
				t.Errorf("%s: %v", cmd, err)
			}
		}
		if err := checkInstallModes("install"); err != nil {
			t.Error(err)
		}
		*value = before
	}
}

func TestSinceLastUpdateNeverWidens(t *testing.T) {
	db := cleanupFixture(t)
	root := commandEnv("ROOT", "/")
	args := []string{"--since-last-update"}
	preview := func() (cleanupPreview, error) { return planDepclean(t.Context(), args) }
	if _, err := preview(); err == nil {
		t.Fatal("missing history accepted")
	}
	s := upgradehistory.Snapshot{Version: 1, At: time.Now(), Policy: upgradehistory.Rows{}, World: upgradehistory.Rows{}, News: upgradehistory.Rows{}, Config: upgradehistory.Rows{}, Recipes: upgradehistory.Rows{}, Installed: upgradehistory.Rows{"cat/new-2": {"slot": "0", "repository": "gentoo"}}}
	save := func() {
		t.Helper()
		if err := upgradehistory.Save(root, targetPrefix(), s); err != nil {
			t.Fatal(err)
		}
	}
	save()
	if _, err := preview(); err == nil {
		t.Fatal("legacy history accepted")
	}
	s.Cleanup = &upgradehistory.Cleanup{VDB: db, World: *worldFile, Orphans: []string{}}
	save()
	check := func(want ...string) {
		t.Helper()
		got, err := preview()
		if err != nil || got.Scope != "since-last-update" || !slices.Equal(got.Targets, want) {
			t.Fatalf("wanted %v, got %+v, %v", want, got, err)
		}
	}
	check()
	s.Cleanup.Orphans = []string{"cat/new-2"}
	save()
	check() // selected in world after the update
	healthWrite(t, *worldFile, "")
	check("=cat/new-2")
	healthWrite(t, filepath.Join(db, "cat/client-1/RDEPEND"), "cat/new\n")
	check() // even an unrelated orphan still depends on it
	healthWrite(t, filepath.Join(db, "cat/client-1/RDEPEND"), "")
	healthWrite(t, filepath.Join(db, "cat/new-2/repository"), "different\n")
	check()
	s.Cleanup.World += "-other"
	save()
	if _, err := preview(); err == nil {
		t.Fatal("other world accepted")
	}
}
