package main

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/transactionlog"
	"github.com/airencracken/arise/internal/vdb"
)

func TestBuildGoalsRequireEvidence(t *testing.T) {
	for _, args := range [][]string{{"--avoid", "rust", "@world"}, {"--keep-use", "cat/pkg", "@world"}, {"--avoid", "=cat/pkg-2", "@world"}, {"--minimize-build-time"}, {"--keep-use", "cat/app:gui", "--prefer-binary", "cat/app"}} {
		if _, _, err := parseSolve(args); err == nil {
			t.Fatal(args)
		}
	}
	o, _, err := parseSolve([]string{"@world", "--avoid", "cat/pkg:2", "--keep-use", "cat/pkg:1:-gui"})
	if err != nil || !o.avoids("cat/pkg", "2") || o.avoids("cat/pkg", "1") {
		t.Fatal(o, err)
	}
	want, _, err := goalFeatures(nil, o.KeepUse)
	if err != nil {
		t.Fatal(err)
	}
	state := []planvalidate.Package{{CPV: "cat/pkg-1", Slot: "1"}}
	if checkFeatures(state, want) == nil || checkFeatures(nil, want) == nil {
		t.Fatal("assumed missing flag disabled")
	}
	state[0].IUse = map[string]bool{"gui": true}
	if err := checkFeatures(state, want); err != nil {
		t.Fatal(err)
	}
	state[0].Use = map[string]bool{"gui": true}
	if checkFeatures(state, want) == nil {
		t.Fatal("enabled flag accepted")
	}
}

func TestDraftForecastAndRanking(t *testing.T) {
	actions := []jsonAction{{ID: "a", CPV: "cat/a-1"}, {ID: "b", CPV: "cat/b-1"}, {ID: "c", CPV: "cat/c-1", Prerequisites: []string{"a"}}}
	costs := []buildCost{{elapsed: time.Minute, timed: true}, {elapsed: time.Minute, timed: true}, {elapsed: time.Minute, timed: true}}
	a, b, c := forecastBuilds(actions, costs, 2), forecastBuilds(actions, costs, 1), forecastBuilds(actions, costs[:1], 2)
	if a.Elapsed == nil || *a.Elapsed != 120 || *a.Chain != 120 || *a.Work != 180 || *b.Elapsed != 180 || c.Elapsed != nil {
		t.Fatal(a, b, c)
	}
	r := []solution{{Forecast: &c}, {Forecast: &b}, {Forecast: &a, Plan: repairPlan{Changes: []string{"cat/a:0 -flag"}}}}
	slices.SortStableFunc(r, solveOptions{Fast: true}.rank)
	if r[0].Forecast != &a || r[2].Forecast != &c {
		t.Fatal(r)
	}
	actions[2].Prerequisites = []string{"missing"}
	if forecastBuilds(actions, costs, 1).Elapsed != nil {
		t.Fatal("invalid dependency order")
	}
}

func TestHistoryInsightsCLI(t *testing.T) {
	cleanupFixture(t)
	now := time.Unix(1700000500, 0)
	var out, diag bytes.Buffer
	if code := runHistoryWithWriters(t.Context(), []string{"insights", "--json", "--log", historyTestLog(t), "client"}, &out, &diag, now); code != 0 {
		t.Fatal(diag.String())
	}
	var r insightReport
	if err := json.Unmarshal(out.Bytes(), &r); err != nil || len(r.Rows) != 1 || r.Rows[0].CPV != "cat/client-1" || r.Rows[0].Merge != nil {
		t.Fatal(err, out.String())
	}
	out.Reset()
	if code := runHistoryWithWriters(t.Context(), []string{"insights", "--log", t.TempDir() + "/missing"}, &out, &diag, now); code == 0 || out.Len() > 0 {
		t.Fatal(code, out.String())
	}
}

func TestInsightVariantTimings(t *testing.T) {
	now := time.Now()
	tx := &transactionlog.Transaction{}
	for i, id := range []string{"a", "b", "b", "", "a"} {
		ms := int64(i+1) * 1000
		p := transactionlog.Package{MergeType: "source", CPV: "cat/app-1", Repository: "gentoo", CompileMillis: &ms, Completed: &now, UseID: id, CompilerID: strings.Repeat("a", 32)}
		if i == 4 {
			p.Completed = nil
		}
		tx.Packages = append(tx.Packages, p)
	}
	o := worldAuditOptions{now: now}
	v := o.buildVariants(transactionlog.Report{Transactions: []*transactionlog.Transaction{tx}}, map[string]vdb.Package{"cat/app-1": {Repository: "gentoo"}})["cat/app-1"]
	if len(v) != 2 || v[0].Seconds != 1 || v[1].Seconds != 2.5 || v[1].Samples != 2 {
		t.Fatal(v)
	}
}

func TestInsightSettingsMatch(t *testing.T) {
	logRoot := t.TempDir()
	log, err := transactionlog.Begin(logRoot, "", "install", 1)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &portage.Config{MakeConf: map[string]string{"CFLAGS": "-O2"}}
	a := resolve.PkgAction{Atom: planTestAtom(t, "cat/demo-1"), Repository: "gentoo", Slot: "0", UseFlags: map[string]bool{"ssl": true, "doc": false, "gui": true}}
	log.Package(1, "install", "cat/demo-1", false)
	log.RecordCompile(1, "gentoo", time.Minute)
	recordBuildSettings(log, 1, a, cfg)
	log.CompleteMerge(1, "install", "cat/demo-1", "source", "gentoo")
	if err := log.Finish("completed"); err != nil {
		t.Fatal(err)
	}
	tx, err := transactionlog.Read(t.Context(), logRoot, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	installed := map[string]vdb.Package{"cat/demo-1": {Category: "cat", Package: "demo", Version: "1", Repository: "gentoo", Slot: "0", Use: []string{"ssl", "gui"}}}
	variants := worldAuditOptions{now: time.Now()}.buildVariants(tx, installed)
	r := insightReport{Rows: []buildInsight{{CPV: "cat/demo-1", Variants: variants["cat/demo-1"]}}}
	r.matchSettings(cfg, installed)
	if text := r.text(); !strings.Contains(text, "(installed)") || !strings.Contains(text, "(configured)") {
		t.Fatal(text)
	}
	cfg.MakeConf["CFLAGS"] = "-O3"
	r.matchSettings(cfg, installed)
	if strings.Contains(r.text(), "(configured)") {
		t.Fatal(r.text())
	}
}

func TestAvoidTransitiveBuild(t *testing.T) {
	var state []planvalidate.Package
	var p explorePlan
	for _, item := range [][2]string{{"cat/lib-1", ""}, {"cat/mid-1", "cat/lib"}, {"cat/app-1", "!minimal? ( cat/mid )"}} {
		state = append(state, planvalidate.Package{CPV: item[0], Slot: "0", EAPI: "8", Dependencies: map[string]string{"RDEPEND": item[1]}})
		p.choices = append(p.choices, resolve.PkgAction{Atom: planTestAtom(t, item[0]), Slot: "0"})
	}
	p.choices[2].IUse = "minimal"
	o := solveOptions{Avoid: []string{"cat/lib"}}
	trials, err := o.trials(p, state, exploreChoices(p, ""), useDraft{})
	if err != nil || len(trials) != 1 || !trials[0][useEdit{"cat/app:0", "minimal"}] {
		t.Fatalf("trials=%v err=%v", trials, err)
	}
}
