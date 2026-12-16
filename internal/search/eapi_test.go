package search

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/metadata"
)

func TestPMSSearchExpansion(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			db := openTestDB(t)
			root := t.TempDir()
			repo := filepath.Join(root, "repo")
			write := func(path, data string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(data), 0644); err != nil {
					t.Fatal(err)
				}
			}
			add := func(ver, level, cache, description string) {
				source := "# header\n\n EAPI=\"" + level + "\" # example\nSLOT=0\n"
				write(filepath.Join(repo, "cat/pkg/pkg-"+ver+".ebuild"), source)
				if cache != "" {
					write(filepath.Join(repo, "metadata/md5-cache/cat/pkg-"+ver), "EAPI="+cache+"\nDESCRIPTION="+description+"\nSLOT=0\nIUSE="+description+"\nKEYWORDS=amd64\n_md5_="+metadata.SourceDigest([]byte(source))+"\n")
				}
			}
			add("1", api, api, "one")
			add("2", api, api, "two")
			add("3", "0"+api, api, "hidden")
			add("4", "future", "future", "hidden")
			add("5", "other", "", "")
			add("junk", api, api, "invalid")
			ingestTestData(t, db, []*metadata.PackageMetadata{{Category: "cat", Package: "pkg", Version: "2", Repository: "test", EAPI: api, SLOT: "0", KEYWORDS: "amd64", DESCRIPTION: "indexed"}})
			search := func(duplicates bool) []SearchResult {
				t.Helper()
				got, err := Search(db, SearchConfig{Query: "cat/pkg", Versions: !duplicates, Duplicates: duplicates, RepoPath: repo, VDBPath: filepath.Join(root, "vdb")})
				if err != nil {
					t.Fatal(err)
				}
				return got
			}
			rows := search(false)
			if len(rows) != 1 {
				t.Fatalf("rows %+v", rows)
			}
			row := rows[0]
			if !reflect.DeepEqual(row.AllVersions, []string{"1", "2"}) || row.BestVersion != "2" || len(row.VersionInfo) != 2 || row.Description != "two" || row.IUSE != "one two" {
				t.Errorf("expanded versions %+v", row)
			}
			dups := search(true)
			if len(dups) != 2 || dups[1].Version != "1" || dups[1].Description != "one" || dups[0].Version != "2" || dups[0].Description != "two" {
				t.Errorf("duplicates %+v", dups)
			}
			write(filepath.Join(repo, "metadata/layout.conf"), "masters = master\n")
			rescue := SearchConfig{Query: "cat/pkg", RepoPath: repo, VDBPath: filepath.Join(root, "vdb"), Versions: true, SkipVisibility: true, ConfigRoot: filepath.Join(root, "etc/portage")}
			rows, err := Search(db, rescue)
			if err != nil || len(rows) != 1 || !reflect.DeepEqual(rows[0].AllVersions, []string{"1", "2"}) || len(rows[0].VersionInfo) != 0 || rows[0].Description != "" {
				t.Fatalf("unavailable master %+v: %v", rows, err)
			}
			master := filepath.Join(root, "master")
			write(filepath.Join(master, "profiles/repo_name"), "master\n")
			write(filepath.Join(rescue.ConfigRoot, "repos.conf"), "[master]\nlocation = "+master+"\n")
			rows, err = Search(db, rescue)
			if err != nil || len(rows) != 1 || rows[0].Description != "two" || rows[0].BestVisibleVersion != "" {
				t.Fatalf("overlay with broken profile %+v: %v", rows, err)
			}
			write(filepath.Join(master, "profiles/eapi"), "future\n")
			if rows, err := Search(db, rescue); err == nil || len(rows) != 0 {
				t.Errorf("used master with unsupported EAPI: %d results, %v", len(rows), err)
			}
			write(filepath.Join(master, "profiles/eapi"), api+"\n")
			write(filepath.Join(repo, "metadata/layout.conf"), "")
			add("2", api, "future", "hidden")
			rows = search(false)
			if len(rows) != 1 || strings.Contains(rows[0].IUSE, "hidden") || rows[0].Description == "hidden" || len(rows[0].VersionInfo) != 1 {
				t.Errorf("unknown cache affected search %+v", rows)
			}
			add("1", "future", api, "hidden")
			add("2", "future", api, "hidden")
			for _, duplicates := range []bool{false, true} {
				if rows := search(duplicates); len(rows) != 0 {
					t.Errorf("no valid sources, got %d rows", len(rows))
				}
			}
		})
	}
}

func TestPMSInstalledSearchEAPI(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			db := openTestDB(t)
			root := t.TempDir()
			add := func(path, level, description string) {
				dir := filepath.Join(root, "cat", path)
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
				for k, v := range map[string]string{"EAPI": level, "SLOT": "0", "DESCRIPTION": description, "IUSE": description} {
					if err := os.WriteFile(filepath.Join(dir, k), []byte(v+"\n"), 0644); err != nil {
						t.Fatal(err)
					}
				}
			}
			add("tool-1", api, "known")
			add("tool-2", "0"+api, "bad")
			add("other/other-3", "future", "legacy")
			add("indexed-4", "future", "indexed")
			ingestTestData(t, db, []*metadata.PackageMetadata{{Category: "cat", Package: "indexed", Version: "1", EAPI: api, SLOT: "0", DESCRIPTION: "repo"}})
			rows, err := Search(db, SearchConfig{Query: "cat", VDBPath: root, IncludeInstalledOnly: true})
			if err != nil || len(rows) != 2 {
				t.Fatalf("rows %+v: %v", rows, err)
			}
			for _, row := range rows {
				switch row.Package {
				case "tool":
					if row.Description != "known" || row.InstalledVer != "1" || len(row.InstalledVersions) != 1 {
						t.Errorf("installed only %+v", row)
					}
				case "indexed":
					if row.Installed || row.Description != "repo" {
						t.Errorf("repository match %+v", row)
					}
				default:
					t.Errorf("unexpected %+v", row)
				}
			}
		})
	}
}
