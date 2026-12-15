package search

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/airencracken/arise/internal/metadata"
)

func setFixture(t *testing.T, level string) SearchConfig {
	t.Helper()
	root := t.TempDir()
	cfg := SearchConfig{System: true, ConfigRoot: filepath.Join(root, "etc/portage"), WorldFile: filepath.Join(root, "world"), VDBPath: filepath.Join(root, "var/db/pkg"), RepoPath: filepath.Join(root, "repo")}
	for file, data := range map[string]string{
		"etc/portage/repos.conf":              "[gentoo]\nlocation = " + cfg.RepoPath + "\n",
		"repo/profiles/repo_name":             "gentoo\n",
		"repo/profiles/base/eapi":             level + "\n",
		"repo/profiles/base/packages":         "# profile packages\n*>=cat/tool-2:1\n*cat/drop\ncat/legacy\n",
		"repo/profiles/active/eapi":           level + "\n",
		"repo/profiles/active/parent":         "../base\n",
		"repo/profiles/active/packages":       "-*cat/drop\n*cat/shell\n*cat/local\n",
		"repo/profiles/active/packages.build": "*cat/drop\n",
		"repo/cat/tool/tool-4.ebuild":         "EAPI=" + level + "\n",
		"world":                               "=cat/user-1::gentoo\ncat/shell\n",
		"var/db/pkg/cat/local-1/CONTENTS":     "",
		"var/db/pkg/cat/local-1/SLOT":         "0",
		"var/db/pkg/cat/tool-4/CONTENTS":      "",
		"var/db/pkg/cat/tool-4/SLOT":          "2",
	} {
		p := filepath.Join(root, file)
		if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("../../repo/profiles/active", filepath.Join(cfg.ConfigRoot, "make.profile")); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestPMSProfileSetSearch(t *testing.T) {
	for _, level := range []string{"7", "8", "9"} {
		t.Run(level, func(t *testing.T) {
			cfg := setFixture(t, level)
			db := openTestDB(t)
			var entries []*metadata.PackageMetadata
			for _, p := range []string{"tool", "toolbox", "drop", "legacy", "shell", "user", "unrelated"} {
				for _, v := range []string{"1", "2", "3", "4"} {
					slot := "1"
					if v == "4" {
						slot = "2"
					}
					entries = append(entries, &metadata.PackageMetadata{EAPI: level, Category: "cat", Package: p, Version: v, SLOT: slot, Repository: "gentoo", DESCRIPTION: "version " + v, KEYWORDS: "amd64"})
				}
			}
			ingestTestData(t, db, entries)
			check := func(conf SearchConfig, want ...string) []SearchResult {
				t.Helper()
				rows, err := Search(db, conf)
				if err != nil {
					t.Fatal(err)
				}
				var got []string
				for _, r := range rows {
					got = append(got, r.Package+"-"+r.Version)
				}
				if !slices.Equal(got, want) {
					t.Fatalf("got %v, want %v", got, want)
				}
				return rows
			}
			cfg.Versions = true
			rows := check(cfg, "shell-4", "tool-3")
			if !slices.Equal(rows[1].AllVersions, []string{"2", "3"}) || rows[1].Description != "version 3" || rows[1].Installed {
				t.Fatalf("outside set bounds: %+v", rows[1])
			}
			cfg.Slot = "1"
			check(cfg, "shell-3", "tool-3")
			cfg.Slot = ""
			cfg.IncludeInstalledOnly = true
			check(cfg, "local-1", "shell-4", "tool-3")
			cfg.World = true
			check(cfg, "local-1", "shell-4", "tool-3")
			cfg.System = false
			check(cfg, "local-1", "shell-4", "tool-3", "user-1")
			cfg.Query = "tool"
			check(cfg, "tool-3")
			cfg.Duplicates = true
			check(cfg, "tool-3", "tool-2")
			cfg.Duplicates = false
			cfg.Installed = true
			check(cfg)
		})
	}
}

func TestSetSearchFailures(t *testing.T) {
	db := seedTestDB(t)
	cfg := setFixture(t, "9")
	cfg.System = false
	cfg.World = true
	cfg.WorldFile = t.TempDir()
	if out, err := Search(db, cfg); err == nil || len(out) != 0 {
		t.Fatalf("unreadable world: %d results, %v", len(out), err)
	}
	cfg.WorldFile = filepath.Join(cfg.WorldFile, "broken")
	if err := os.WriteFile(cfg.WorldFile, []byte("invalid\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if out, err := Search(db, cfg); err == nil || len(out) != 0 {
		t.Fatalf("malformed world: %d results, %v", len(out), err)
	}
	cfg.World = false
	cfg.System = true
	cfg.ConfigRoot = t.TempDir()
	if out, err := Search(db, cfg); err != nil || len(out) != 0 {
		t.Fatalf("empty profile: %d results, %v", len(out), err)
	}
}

func TestSetInstalledMetadata(t *testing.T) {
	cfg := setFixture(t, "9")
	cfg.System = false
	cfg.World = true
	cfg.IncludeInstalledOnly = true
	cfg.Installed = true
	cfg.Query = "extra"
	if err := os.WriteFile(cfg.WorldFile, []byte("cat/extra:1/2::gentoo[ssl]\n"), 0644); err != nil {
		t.Fatal(err)
	}
	db := openTestDB(t)
	ingestTestData(t, db, []*metadata.PackageMetadata{{Category: "cat", Package: "extra", Version: "4", SLOT: "2", Repository: "gentoo", EAPI: "8"}})
	for _, v := range []string{"1", "2", "3"} {
		dir := filepath.Join(cfg.VDBPath, "cat", "extra", "extra-"+v)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		level, use := "8", "ssl"
		if v == "2" {
			use = ""
		}
		if v == "3" {
			level = "09"
		}
		for key, value := range map[string]string{"SLOT": "1/2", "repository": "gentoo", "EAPI": level, "IUSE_EFFECTIVE": "ssl", "USE": use} {
			if err := os.WriteFile(filepath.Join(dir, key), []byte(value+"\n"), 0644); err != nil {
				t.Fatal(err)
			}
		}
	}
	rows, err := Search(db, cfg)
	if err != nil || len(rows) != 1 || !rows[0].InstalledOnly || rows[0].Version != "1" || len(rows[0].InstalledVersions) != 1 {
		t.Fatalf("legacy VDB selection: %+v, %v", rows, err)
	}
}
