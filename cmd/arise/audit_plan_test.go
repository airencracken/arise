package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/mergehistory"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/vdb"
	"github.com/airencracken/gentooling"
)

func TestAuditPlanUpdate(t *testing.T) {
	root := t.TempDir()
	path := func(name string) string { return filepath.Join(root, name) }
	write := func(name, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path(name)), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path(name), []byte(text), 0644); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(setMoveInstGlobals(t, root, path("var/db/pkg"), path("repo"), path("config")))
	db0, world0, cache0 := *dbPath, *worldFile, *binpkgDir
	t.Cleanup(func() { *dbPath, *worldFile, *binpkgDir = db0, world0, cache0 })
	*dbPath, *worldFile, *binpkgDir = path("db"), path("world"), path("cache")
	write("world", "cat/demo\n")
	write("config/make.conf", "ARCH=amd64\nACCEPT_KEYWORDS=amd64\nCFLAGS=-O2\n")
	for k, v := range map[string]string{"SLOT": "0", "EAPI": "8", "repository": "gentoo", "CONTENTS": "", "CFLAGS": "-O3", "USE": "amd64"} {
		write("var/db/pkg/cat/demo-1/"+k, v)
	}
	entries := make(chan *metadata.PackageMetadata, 2)
	for _, name := range []string{"demo", "lib"} {
		m := &metadata.PackageMetadata{Category: "cat", Package: name, Version: "2", SLOT: "0", EAPI: "8", KEYWORDS: "amd64", IUSE: "+foo", Repository: "gentoo", RepositoryPath: *repoPath}
		if name == "demo" {
			m.RDEPEND = "cat/lib"
		}
		entries <- m
	}
	close(entries)
	db, err := ingest.OpenDB(*dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ingest.Ingest(db, entries); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	archive := func(name, flags, deps string) {
		t.Helper()
		pf := name + "-2"
		meta := map[string][]byte{"CATEGORY": []byte("cat"), "PF": []byte(pf), "SLOT": []byte("0"), "EAPI": []byte("8"), "repository": []byte("gentoo"), "USE": []byte("foo"), "IUSE": []byte("+foo"), "CFLAGS": []byte(flags), "RDEPEND": []byte(deps)}
		if err := binpkg.CreateGPKG(t.Context(), binpkg.GPKGCreateRequest{Path: path("cache/" + pf + ".gpkg.tar"), Basename: pf, ImageRoot: t.TempDir(), Metadata: meta}); err != nil {
			t.Fatal(err)
		}
	}
	archive("demo", "-O2", "cat/lib")
	archive("lib", "-O3", "")
	archive("other", "-O2", "")
	var tx strings.Builder
	when := time.Now().UTC().Add(-time.Hour)
	for i, cpv := range []string{"cat/demo-1", "cat/lib-2", "cat/other-2"} {
		for j, kind := range []string{"source", "binary"} {
			start := when.Format(time.RFC3339)
			when = when.Add([]time.Duration{time.Minute, 5 * time.Second}[j])
			end := when.Format(time.RFC3339)
			id := fmt.Sprintf("p%d%d", i, j)
			fmt.Fprintf(&tx, "v=1 time=%s tx=%s event=begin operation=install total=1\n", start, id)
			fmt.Fprintf(&tx, "v=1 time=%s tx=%s event=start index=1 action=install package=%s\n", start, id, cpv)
			fmt.Fprintf(&tx, "v=1 time=%s tx=%s event=complete index=1 action=install package=%s repository=gentoo merge_type=%s\n", end, id, cpv, kind)
			fmt.Fprintf(&tx, "v=1 time=%s tx=%s event=end status=completed\n", end, id)
		}
	}
	write("transactions", tx.String())
	write("merges", "")
	run := func(extra ...string) string {
		t.Helper()
		var out, stderr bytes.Buffer
		args := append([]string{"--log", path("merges"), "--transaction-log", path("transactions")}, extra...)
		if code := runPlanAudit(t.Context(), args, &out, &stderr); code != 0 {
			t.Fatalf("%d: %s", code, stderr.String())
		}
		return out.String()
	}
	get := func() planComparison {
		t.Helper()
		var r planComparison
		data := run("--json", "@world")
		if err := json.Unmarshal([]byte(data), &r); err != nil {
			t.Fatal(err, data)
		}
		return r
	}
	r := get()
	if r.Schema != "arise.audit-plan.v1" || len(r.Rows) != 2 || r.Switches != 1 || r.Saved != 55 || r.Elapsed == nil || r.Elapsed.Source != 120 || r.Elapsed.Mixed != 65 || r.DownloadBytes != 0 {
		t.Fatal(run("--json"))
	}
	human := run()
	for _, want := range []string{"Binary  cat/demo-2", "Source  cat/lib-2", "CFLAGS", "based on cat/demo-1", "55s"} {
		if !strings.Contains(human, want) {
			t.Fatalf("missing %q: %s", want, human)
		}
	}
	// Two structurally valid archives with incompatible runtime metadata
	// must be dropped by the second solve even if timing and settings agree.
	archive("demo", "-O2", "cat/missing")
	archive("lib", "-O2", "cat/missing")
	if r := get(); r.Switches != 0 || r.Saved != 0 || !strings.Contains(r.Rows[0].Reason, "resolver") {
		t.Fatal(run("--json"))
	}
	write("transactions", "")
	if r := get(); r.SourceTimed != 0 || r.Switches != 0 || r.Elapsed != nil {
		t.Fatal(run("--json"))
	}
	if data, err := os.ReadFile(*worldFile); err != nil || string(data) != "cat/demo\n" {
		t.Fatal(string(data), err)
	}
}

func TestAuditPlanSamples(t *testing.T) {
	p := vdb.Package{Category: "cat", Package: "lib", Version: "2", Slot: "0", Repository: "test"}
	old := p
	old.Version = "1"
	d := map[string]mergeDurations{p.CPV(): {source: []float64{10}}, old.CPV(): {binary: []float64{4}}}
	if got, _ := planSamples(p, old, d); len(got.binary) != 0 {
		t.Fatal("mixed version samples")
	}
	d[old.CPV()] = mergeDurations{source: []float64{20}, binary: []float64{4}}
	if _, id := planSamples(p, old, d); id != old.CPV() {
		t.Fatal(id)
	}
	old.Slot = "1"
	if _, id := planSamples(p, old, d); id != p.CPV() {
		t.Fatal("cross-slot proxy")
	}
	old.Slot, old.Repository = "0", "overlay"
	if _, id := planSamples(p, old, d); id != p.CPV() {
		t.Fatal("cross-repository proxy")
	}
}

func TestAuditPlanCandidate(t *testing.T) {
	p := vdb.Package{Category: "cat", Package: "lib", Version: "1", Slot: "0", Repository: "test", EAPI: "8", Use: []string{"foo"}}
	item := &binpkg.BinPkgInfo{Category: "cat", Package: "lib", Version: "1", Slot: "0", Repository: "test", EAPI: "8", Use: "foo", CFLAGS: "-O2", Size: 12500000}
	remote := auditSource{name: "https://host", lookup: func(string) ([]*binpkg.BinPkgInfo, error) { return []*binpkg.BinPkgInfo{item}, nil }}
	signed := remote
	signed.inspect = func(i *binpkg.BinPkgInfo) (*binpkg.BinPkgInfo, int64, error) { return i, 100, nil }
	local := auditSource{name: "local", lookup: remote.lookup}
	for _, tc := range []struct {
		name    string
		sources []auditSource
		rate    float64
		want    string
	}{
		{"index", []auditSource{remote}, 100, ""},
		{"unknown speed", []auditSource{signed}, 0, ""},
		{"slow transfer", []auditSource{signed}, 1, ""},
		{"fast transfer", []auditSource{signed}, 20, signed.name},
		{"prefer local", []auditSource{signed, local}, 20, "local"},
		{"USE", []auditSource{local}, 0, ""},
		{"unknown setting", []auditSource{local}, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			copy := *item
			defer func() { *item = copy }()
			if tc.name == "USE" {
				item.Use = "bar"
			}
			if tc.name == "unknown setting" {
				item.CFLAGS = ""
			}
			row := planChoice{}
			err := row.choose(p, vdb.Package{}, []auditSetting{{Name: "CFLAGS", Local: "-O2", Status: gentooling.BuildUnknown}}, tc.sources, "", mergehistory.Prediction{}, mergeDurations{source: []float64{20}, binary: []float64{10}}, tc.rate)
			if err != nil || row.Switch != (tc.want != "") || row.Switch && row.Candidate.Source != tc.want {
				t.Fatalf("%+v %v", row, err)
			}
		})
	}
}

func TestAuditPlanPrefersMatchingVariantEvenWhenHooksBlockBoth(t *testing.T) {
	p := vdb.Package{Category: "media-video", Package: "mpv", Version: "1", Slot: "0", Repository: "test", EAPI: "8"}
	first := binpkg.BinPkgInfo{Category: p.Category, Package: p.Package, Version: p.Version, Slot: p.Slot,
		Repository: p.Repository, EAPI: p.EAPI, BuildID: "1", Use: "wayland", DefinedPhases: "postinst"}
	match := first
	match.BuildID, match.Use = "5", ""
	host := auditSource{name: "https://host", lookup: func(string) ([]*binpkg.BinPkgInfo, error) {
		return []*binpkg.BinPkgInfo{&first, &match}, nil
	}}
	var row planChoice
	err := row.choose(p, vdb.Package{}, nil, []auditSource{host}, "installed hook needs review", mergehistory.Prediction{}, mergeDurations{}, 0)
	if err != nil || row.Switch || row.Candidate == nil || row.Candidate.BuildID != "5" || row.Reason != "installed hook needs review" {
		t.Fatalf("choice %+v: %v", row, err)
	}
}

func TestAuditPlanParallelTransfer(t *testing.T) {
	a, _ := atom.Parse("cat/a-1")
	b, _ := atom.Parse("cat/b-1")
	src := &resolve.ResolveResult{Install: []resolve.PkgAction{{Atom: a}, {Atom: b}}}
	info := &binpkg.BinPkgInfo{Path: "a.gpkg.tar"}
	mixed := &resolve.ResolveResult{Install: []resolve.PkgAction{{Atom: a, MergeType: "binary", BinaryPath: info.Path, BinaryMetadataSHA256: info.SelectionSHA256()}, {Atom: b}}}
	saved, transfer := 80.0, 10.0
	c := &auditBinary{selected: info, Size: 12500000, Timing: &binaryTiming{Binary: 10, Transfer: &transfer, Saved: &saved}}
	r := planComparison{Jobs: 2, Rows: []planChoice{{SourceSeconds: 100, Switch: true, Candidate: c}, {SourceSeconds: 120}}}
	if err := r.finish(src, mixed); err != nil || r.Saved != 80 || r.DownloadBytes != 12500000 || r.Elapsed == nil || r.Elapsed.Saved != -10 || !strings.Contains(r.render(false), "Keep the source plan") {
		t.Fatalf("%+v %v", r, err)
	}
	mixed.Install[0].UseFlags = map[string]bool{"foo": true}
	if err := r.finish(src, mixed); err == nil {
		t.Fatal("accepted changed USE")
	}
}

func TestAuditPlanGroupsReasons(t *testing.T) {
	var rows []planChoice
	for i := range 8 {
		rows = append(rows, planChoice{CPV: fmt.Sprintf("cat/demo-%d", i), Reason: "No binary."})
	}
	r := planComparison{Rows: rows}
	if strings.Count(r.render(false), "No binary.") != 1 || !strings.Contains(r.render(false), "4 more") || strings.Count(r.render(true), "No binary.") != 8 {
		t.Fatal(r.render(false))
	}
	c := auditBinary{USE: []string{"+wayland", "-postscript"}, Blockers: []string{"untrusted hooks"}, Timing: &binaryTiming{}}
	_, why := planCandidateRank(c)
	r.Rows[0].Candidate, r.Rows[0].Reason = &c, why
	if !strings.Contains(r.render(false), "+wayland -postscript") || !strings.Contains(r.render(true), "untrusted hooks") {
		t.Fatal(r.render(true))
	}
}

func TestAuditPlanRejectsDrift(t *testing.T) {
	a, _ := atom.Parse("cat/demo-1")
	base := &resolve.ResolveResult{DeferredUpdates: &resolve.WorldDeferral{Packages: []string{"cat/other-1"}}}
	for _, mixed := range []*resolve.ResolveResult{
		{},
		{DeferredUpdates: base.DeferredUpdates, Uninstall: []resolve.PkgAction{{Atom: a}}},
		{DeferredUpdates: base.DeferredUpdates, Install: []resolve.PkgAction{{Atom: a}}},
	} {
		var report planComparison
		if err := report.finish(base, mixed); err == nil {
			t.Fatal("accepted a different set of actions or deferrals")
		}
	}
}

func TestAuditPlanInvalidOptions(t *testing.T) {
	for _, args := range [][]string{{"--inspect"}, {"--binhost", "configured", "--download-mbps", "NaN"}, {"--since", "nonsense"}, {"@missing"}, {"--fix"}} {
		var out, stderr bytes.Buffer
		if code := runPlanAudit(t.Context(), args, &out, &stderr); code != 2 || out.Len() > 0 || stderr.Len() == 0 {
			t.Fatalf("%s: exit %d, %s %s", args, code, out.String(), stderr.String())
		}
	}
}
