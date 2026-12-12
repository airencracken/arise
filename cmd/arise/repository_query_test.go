package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/metadata"
)

func TestQueryHonorsAtomOnEveryOutput(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	db, err := ingest.OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	config := t.TempDir()
	oldConfig := *portageConfigRoot
	*portageConfigRoot = config
	t.Cleanup(func() { *portageConfigRoot = oldConfig })
	if err := os.WriteFile(filepath.Join(config, "make.conf"), []byte("ARCH=amd64\nACCEPT_KEYWORDS=amd64\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(repo, "cat/tool"), 0755); err != nil {
		t.Fatal(err)
	}
	ch := make(chan *metadata.PackageMetadata, 3)
	for _, v := range []string{"1.10", "1.9", "2"} {
		slot, keywords := "0", "amd64"
		if err := os.WriteFile(filepath.Join(repo, "cat/tool/tool-"+v+".ebuild"), []byte("EAPI=8"), 0644); err != nil {
			t.Fatal(err)
		}
		if v == "2" {
			slot, keywords = "1", "~amd64"
		}
		ch <- &metadata.PackageMetadata{Category: "cat", Package: "tool", Version: v, Repository: "gentoo", RepositoryPath: repo, SLOT: slot, KEYWORDS: keywords}
	}
	close(ch)
	if _, err := ingest.Ingest(db, ch); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	previous := *jsonOutput
	defer func() { *jsonOutput = previous }()
	*jsonOutput = true
	rows := machineRows(t, "query", "versions", 0, func() int { return runQuery([]string{"--versions", "<cat/tool-2"}, path) })
	if len(rows) != 2 || rows[1]["cpv"] != "cat/tool-1.10" || rows[1]["repository"] != "gentoo" {
		t.Fatal(rows)
	}
	rows = machineRows(t, "query", "best-visible", 0, func() int { return runQuery([]string{"--best-visible", "cat/tool"}, path) })
	if len(rows) != 1 || rows[0]["cpv"] != "cat/tool-1.10" {
		t.Fatal(rows)
	}
	rows = machineRows(t, "query", "package", 1, func() int { return runQuery([]string{"cat/tool:3"}, path) })
	if len(rows) != 0 {
		t.Fatal(rows)
	}
	*jsonOutput = false
	for _, tc := range []struct {
		query, want string
		code        int
	}{
		{"=cat/tool-1.9", "package: cat/tool-1.9\n", 0}, {"cat/tool-1.10", "package: cat/tool-1.10\n", 0},
		{"cat/tool:0", "package: cat/tool-1.10\n", 0}, {"cat/tool::overlay", "", 1},
		{"--versions <cat/tool-2", "cat/tool-1.9::gentoo\ncat/tool-1.10::gentoo\n", 0},
		{"--versions cat/tool:3", "", 1},
		{"--ebuild cat/tool", filepath.Join(repo, "cat/tool/tool-1.10.ebuild"), 0},
		{"--ebuild --include-masked cat/tool", filepath.Join(repo, "cat/tool/tool-2.ebuild"), 0},
		{"--ebuild cat/tool:1", "", 1},
		{"--ebuild --local cat/tool:1", "", 1},
	} {
		out, code := captureInfoOutput(t, func() int { return runQuery(strings.Fields(tc.query), path) })
		if code != tc.code || !strings.HasPrefix(out, tc.want) {
			t.Errorf("%s: exit %d output %q", tc.query, code, out)
		}
	}

	// A damaged configuration must not hide the metadata needed to diagnose it.
	*portageConfigRoot = filepath.Join(config, "make.conf")
	for _, tc := range []struct {
		query, want string
		code        int
	}{
		{"=cat/tool-2::gentoo", "~amd64\n", 0}, {"cat/tool", "", 1},
	} {
		out, code := captureInfoOutput(t, func() int { return runQuery([]string{"--metadata=KEYWORDS", tc.query}, path) })
		if code != tc.code || out != tc.want {
			t.Errorf("broken configuration %s: exit %d output %q", tc.query, code, out)
		}
	}
}
