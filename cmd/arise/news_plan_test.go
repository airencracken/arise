package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/news"
	"github.com/airencracken/arise/internal/portage"
)

func TestNewsDepcleanUsesInstalledPreviewWithoutIndex(t *testing.T) {
	db := cleanupFixture(t)
	original := *dbPath
	t.Cleanup(func() { *dbPath = original })
	*dbPath = filepath.Join(t.TempDir(), "missing")
	pkgs, err := checkedRescueInventory(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	p := newsPlan{Items: []news.Guidance{{Steps: []news.Step{{Kind: "depclean"}}}}}
	actions, err := p.preview(t.Context(), &portage.Config{SystemSet: []string{"cat/base"}}, pkgs)
	if err != nil || p.Blocked != 0 || len(actions) != 2 || actions[0].Atom.CPV() != "cat/client-1" || actions[1].Atom.CPV() != "cat/old-1" {
		t.Fatalf("news actions %v, plan %+v: %v", actions, p, err)
	}
}

func TestNewsPlanExportAndStaleState(t *testing.T) {
	f := gitTestFixture(t)
	prevWorld, prevDB := *worldFile, *dbPath
	*worldFile, *dbPath = filepath.Join(f.root, "world"), filepath.Join(f.root, "missing")
	t.Cleanup(func() { *worldFile, *dbPath = prevWorld, prevDB })
	healthWrite(t, *worldFile, "cat/tool\n")
	id := "2026-03-12-tool"
	article := filepath.Join(f.repo, "metadata/news", id, id+".en.txt")
	text := "Title: Upgrade\nRevision: 1\nNews-Item-Format: 2.0\nDisplay-If-Installed: cat/tool\n\nInspect your settings\nemerge cat/tool\n$(touch /unsafe) > /unsafe\n"
	healthWrite(t, article, text)
	dir := filepath.Join(f.root, "var/lib/gentoo/news")
	healthWrite(t, filepath.Join(dir, id), "read")
	run := func(want int, args ...string) string {
		t.Helper()
		var out, diag bytes.Buffer
		code := runNewsPlan(t.Context(), args, &out, &diag, time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC))
		if code != want {
			t.Fatalf("%v got %d: %s %s", args, code, out.String(), diag.String())
		}
		return out.String() + diag.String()
	}
	if s := run(0); !strings.Contains(s, "No matching news") {
		t.Fatal(s)
	}
	dest := filepath.Join(f.root, "plan.sh")
	s := run(0, "--json", "--since", "1y", "--export", dest)
	var report newsPlan
	if err := json.Unmarshal([]byte(s), &report); err != nil || report.Schema != "arise.news-plan.v1" || report.Since != "2025-12-18" || len(report.Items) != 1 || report.Checks != 1 || report.Blocked != 1 {
		t.Fatal(s, err)
	}
	if info, err := os.Stat(dest); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	check := []string{"--since", report.Since, "--check-sha256", report.Digest}
	if s := run(0, append(check, "--step", "1")...); !strings.Contains(s, "Inspect your settings") {
		t.Fatal(s)
	}
	run(1, append(check, "--step", "2")...)
	run(1, "--item", id, "--export", dest)
	run(1, "--item", id, "--export", filepath.Join(dir, "news-gentoo.unread"))
	run(2, "--since", "0y")
	run(2, "--step", "1")
	run(2, "--since", "1y", "--item", id)
	if script, err := os.ReadFile(dest); err != nil || strings.Contains(string(script), "unsafe") || !strings.Contains(string(script), report.Digest) || !strings.Contains(string(script), "--vdb-dir='"+*vdbDir+"'") {
		t.Fatal(string(script), err)
	}
	healthWrite(t, article, strings.Replace(text, "Revision: 1", "Revision: 2", 1))
	if s := run(1, check...); !strings.Contains(s, "Regenerate") {
		t.Fatal(s)
	}
	healthWrite(t, article, text)
	healthWrite(t, filepath.Join(*vdbDir, "cat/tool-1", "BUILD_TIME"), "77\n")
	if s := run(1, check...); !strings.Contains(s, "Regenerate") {
		t.Fatal(s)
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 || files[0].Name() != id {
		t.Fatal(files, err)
	}
}
