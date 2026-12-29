package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/upgradehistory"
)

func TestHistoryChangesMissing(t *testing.T) {
	t.Setenv("ROOT", t.TempDir())
	var out, diag bytes.Buffer
	if code := runHistoryWithWriters(t.Context(), []string{"changes", "--json"}, &out, &diag, time.Now()); code != 0 || out.String() != "{\"schema\":\"arise.changes.v1\",\"changes\":[]}\n" {
		t.Fatal(code, out.String(), diag.String())
	}
	if code := runHistoryWithWriters(t.Context(), []string{"changes", "--log", "file"}, &out, &diag, time.Now()); code != 2 {
		t.Fatal(code)
	}
}

func TestHistoryChangesCapture(t *testing.T) {
	root, db, repo, config := writeMoveInstCommandFixture(t)
	defer setMoveInstGlobals(t, root, db, repo, config)()
	t.Setenv("EPREFIX", "")
	oldWorld := *worldFile
	defer func() { *worldFile = oldWorld }()
	*worldFile = filepath.Join(root, "world")
	healthWrite(t, *worldFile, "cat/old\n")
	for id, profile := range map[string]string{"2026-12-01-hit": "desktop", "2026-12-02-miss": "server"} {
		healthWrite(t, filepath.Join(repo, "metadata/news", id, id+".en.txt"), "Title: Review changes\nRevision: 2\nNews-Item-Format: 2.0\nDisplay-If-Profile: "+profile+"\nDisplay-If-Keyword: amd64\nDisplay-If-Installed: cat/old\n\n$(touch /not-a-command)\n")
	}
	policy := &portage.Config{ProfilePath: repo + "/profiles/desktop", MakeConf: map[string]string{"ARCH": "amd64", "PORTAGE_BINHOST": "https://secret-token"}, PackageUse: map[string][]string{"cat/old": {"foo"}}}
	guard := &packageMutationGuard{installed: []planvalidate.Package{{CPV: "cat/old-1", Repository: "gentoo", Slot: "0", Use: map[string]bool{"foo": true}}}, snapshot: mutationStateSnapshot{configEntries: map[string]string{"make.conf": "digest"}}}
	nodes := graph.ResolverNodes{"cat/old": {AvailableVersions: []*metadata.PackageMetadata{{Category: "cat", Package: "old", Version: "1", Repository: "gentoo", SLOT: "0", SRC_URI: "sensitive-url"}}}}
	cfg := resolve.ResolveConfig{Update: true, PortageConfig: policy}
	result := &resolve.ResolveResult{Verified: true, Install: []resolve.PkgAction{{}}}
	targets := []string{"@world"}
	recordWorldUpdate(nil, targets, cfg, result, guard, nodes, nil)
	original, err := upgradehistory.Load(root, "")
	if err != nil || original == nil || len(original.News) != 1 || original.News["2026-12-01-hit"]["revision"] != "2" {
		t.Fatalf("%+v %v", original, err)
	}
	data, err := json.Marshal(original)
	if err != nil || strings.Contains(string(data), "secret-token") || strings.Contains(string(data), "sensitive-url") || strings.Contains(string(data), "touch") {
		t.Fatal(string(data), err)
	}
	recordWorldUpdate(errors.New("interrupted"), targets, cfg, result, guard, nodes, nil)
	recordWorldUpdate(nil, []string{"cat/old"}, cfg, result, guard, nodes, nil)
	result.DeferredUpdates = &resolve.WorldDeferral{}
	recordWorldUpdate(nil, targets, cfg, result, guard, nodes, nil)
	result.DeferredUpdates = nil
	for _, partial := range []resolve.ResolveConfig{{Update: true, Exclude: []string{"cat/pkg"}}, {Update: true, Pretend: true}, {Update: true, Resume: true}, {Update: true, BuildPkgOnly: true}} {
		partial.PortageConfig = policy
		recordWorldUpdate(nil, targets, partial, result, guard, nodes, nil)
	}
	after, err := upgradehistory.Load(root, "")
	if err != nil || after == nil || !original.At.Equal(after.At) {
		t.Fatal(after, err)
	}
	removed := upgradehistory.Change{Area: "recipe", Kind: "removed", Subject: "cat/old-1::gentoo"}
	r := upgradehistory.Report{Changes: []upgradehistory.Change{removed}}
	delete(nodes, "cat/old")
	dest := &metadata.PackageMetadata{Category: "new", Package: "pkg", Version: "2", Repository: "overlay"}
	nodes["new/pkg"] = &graph.PkgNode{AvailableVersions: []*metadata.PackageMetadata{dest}}
	if err := addMoveChecks(&r, nodes, policy); err != nil || len(r.Changes) != 1 {
		t.Fatal(r, err)
	}
	dest.Repository = "gentoo"
	if err := addMoveChecks(&r, nodes, policy); err != nil || len(r.Changes) != 2 || r.Changes[1].Field != "package.use" {
		t.Fatal(r, err)
	}
}

func TestHistoryChangesDisplay(t *testing.T) {
	at := time.Now()
	r := upgradehistory.Report{Baseline: &at, Next: "arise -puDN @world"}
	for range 7 {
		r.Changes = append(r.Changes, upgradehistory.Change{Area: "config", Kind: "changed", Subject: "bad\npath\x1b"})
	}
	r.Changes = append(r.Changes, upgradehistory.Change{Area: "move", Kind: "review", Subject: "cat/old", After: "new/pkg", Field: "package.use"})
	text := historyChangesText(r, false)
	if strings.ContainsAny(text, "\x1b") || strings.Contains(text, "bad\npath") || !strings.Contains(text, "2 more") || !strings.Contains(text, "review the old name in package.use") || strings.Count(historyChangesText(r, true), "bad") != 7 {
		t.Fatal(text)
	}
}

func TestHistoryChangesBadBaseline(t *testing.T) {
	root := t.TempDir()
	t.Setenv("ROOT", root)
	t.Setenv("EPREFIX", "")
	file := filepath.Join(root, "var/lib/arise/history/last-world.json")
	healthWrite(t, file, "{")
	var out, diag bytes.Buffer
	if code := runHistoryChanges(t.Context(), []string{"--json"}, &out, &diag); code != 1 || out.Len() != 0 {
		t.Fatal(code, out.String(), diag.String())
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "{" {
		t.Fatal(string(data), err)
	}
}
