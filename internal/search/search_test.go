package search

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/nameindex"

	"github.com/dgraph-io/badger/v4"
)

func openTestDB(t *testing.T) *badger.DB {
	t.Helper()
	opts := badger.DefaultOptions("").WithInMemory(true).WithLogger(nil)
	db, err := badger.Open(opts)
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Close()
	})
	return db
}

func TestCollectedVersionIUSEUnionsAndSortsFlags(t *testing.T) {
	versions := []VersionInfo{
		{IUSE: "+seccomp test python_targets_python3_13"},
		{IUSE: "+filecaps test python_targets_python3_12"},
	}
	want := "+filecaps python_targets_python3_12 python_targets_python3_13 +seccomp test"
	if got := collectedVersionIUSE(versions); got != want {
		t.Fatalf("collectedVersionIUSE() = %q, want %q", got, want)
	}
}

func ingestTestData(t *testing.T, db *badger.DB, entries []*metadata.PackageMetadata) {
	t.Helper()
	ch := make(chan *metadata.PackageMetadata, len(entries))
	for _, e := range entries {
		ch <- e
	}
	close(ch)
	if _, err := ingest.Ingest(db, ch); err != nil {
		t.Fatalf("ingest test data: %v", err)
	}
}

func seedTestDB(t *testing.T) *badger.DB {
	db := openTestDB(t)
	entries := []*metadata.PackageMetadata{
		{Category: "sys-devel", Package: "gcc", Version: "13.2.0", DESCRIPTION: "The GNU Compiler Collection", HOMEPAGE: "https://gcc.gnu.org", SLOT: "13", Subslot: "13.2", IUSE: "fortran nls openmp", KEYWORDS: "amd64 ~arm64", LICENSE: "GPL-3", DEPEND: "virtual/libc", RDEPEND: ""},
		{Category: "dev-lang", Package: "python", Version: "3.12.0", DESCRIPTION: "An interpreted, interactive, object-oriented programming language", HOMEPAGE: "https://python.org", SLOT: "3.12", IUSE: "ssl sqlite", KEYWORDS: "~amd64", LICENSE: "PSF-2", DEPEND: "dev-lang/perl", RDEPEND: ""},
		{Category: "dev-lang", Package: "rust", Version: "1.75.0", DESCRIPTION: "Systems programming language from Mozilla", HOMEPAGE: "https://rust-lang.org", SLOT: "stable", IUSE: "clippy rustfmt", KEYWORDS: "amd64 arm64", LICENSE: "MIT Apache-2.0", DEPEND: "sys-devel/gcc", RDEPEND: ""},
		{Category: "app-editors", Package: "vim", Version: "9.0.2100", DESCRIPTION: "Improved vi-style text editor", HOMEPAGE: "https://vim.org", SLOT: "0", IUSE: "X gtk perl python", KEYWORDS: "amd64", LICENSE: "vim", DEPEND: "sys-devel/gcc dev-lang/python", RDEPEND: ""},
	}
	ingestTestData(t, db, entries)
	return db
}

func seedTestDBExtended(t *testing.T) *badger.DB {
	db := openTestDB(t)
	entries := []*metadata.PackageMetadata{
		{Category: "sys-devel", Package: "gcc", Version: "13.2.0", DESCRIPTION: "The GNU Compiler Collection", HOMEPAGE: "https://gcc.gnu.org", SLOT: "13", Subslot: "13.2", IUSE: "fortran nls openmp", KEYWORDS: "amd64 ~arm64", LICENSE: "GPL-3", DEPEND: "virtual/libc", RDEPEND: ""},
		{Category: "dev-lang", Package: "python", Version: "3.12.0", DESCRIPTION: "An interpreted, interactive, object-oriented programming language", HOMEPAGE: "https://python.org", SLOT: "3.12", IUSE: "ssl sqlite", KEYWORDS: "~amd64", LICENSE: "PSF-2", DEPEND: "dev-lang/perl", RDEPEND: ""},
		{Category: "dev-lang", Package: "rust", Version: "1.75.0", DESCRIPTION: "Systems programming language from Mozilla", HOMEPAGE: "https://rust-lang.org", SLOT: "stable", IUSE: "clippy rustfmt", KEYWORDS: "amd64 arm64", LICENSE: "MIT Apache-2.0", DEPEND: "sys-devel/gcc", RDEPEND: ""},
		{Category: "app-editors", Package: "vim", Version: "9.0.2100", DESCRIPTION: "Improved vi-style text editor", HOMEPAGE: "https://vim.org", SLOT: "0", IUSE: "X gtk perl python", KEYWORDS: "amd64", LICENSE: "vim", DEPEND: "sys-devel/gcc dev-lang/python", RDEPEND: ""},
		{Category: "app-misc", Package: "foo", Version: "1.0.0", DESCRIPTION: "A masked package", HOMEPAGE: "", SLOT: "0", IUSE: "", KEYWORDS: "", LICENSE: "GPL-2", DEPEND: "", RDEPEND: ""},
		{Category: "app-misc", Package: "bar", Version: "2.0.0", DESCRIPTION: "An overflow-only package", HOMEPAGE: "", SLOT: "0", IUSE: "test", KEYWORDS: "~amd64 ~x86", LICENSE: "MIT", DEPEND: "", RDEPEND: ""},
		{Category: "dev-util", Package: "cmake", Version: "3.28.0", DESCRIPTION: "Cross-platform build system", HOMEPAGE: "https://cmake.org", SLOT: "0", IUSE: "doc ncurses", KEYWORDS: "amd64 arm64 ~x86", LICENSE: "CMake", DEPEND: "", RDEPEND: "sys-devel/gcc"},
	}
	ingestTestData(t, db, entries)
	return db
}

func createTestRepo(t *testing.T, pkgs []struct {
	cat, pkg string
	versions []string
}) string {
	t.Helper()
	repoPath := t.TempDir()
	for _, p := range pkgs {
		pkgDir := filepath.Join(repoPath, p.cat, p.pkg)
		os.MkdirAll(pkgDir, 0755)
		for _, v := range p.versions {
			ebuildPath := filepath.Join(pkgDir, p.pkg+"-"+v+".ebuild")
			if err := os.WriteFile(ebuildPath, []byte("EAPI=8\n"), 0644); err != nil {
				t.Fatalf("write ebuild: %v", err)
			}
		}
	}
	return repoPath
}

func TestSearch_PackageName(t *testing.T) {
	db := seedTestDB(t)
	results, err := Search(db, SearchConfig{Query: "gcc"})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Errorf("expected 1 result, got %d", len(results))
	}
	if results[0].Package != "gcc" {
		t.Errorf("expected gcc, got %s", results[0].Package)
	}
}

func TestSearchMaintainerAndOrphanedFilters(t *testing.T) {
	db := openTestDB(t)
	ingestTestData(t, db, []*metadata.PackageMetadata{
		{Category: "cat", Package: "owned", Version: "1", Maintainers: []string{"dev@gentoo.org"}},
		{Category: "cat", Package: "orphan", Version: "1", Maintainers: []string{"maintainer-needed@gentoo.org"}, MaintainerNeeded: true},
	})
	results, err := Search(db, SearchConfig{Maintainer: "DEV@GENTOO.ORG"})
	if err != nil || len(results) != 1 || results[0].Package != "owned" {
		t.Fatalf("maintainer search = %#v, %v", results, err)
	}
	results, err = Search(db, SearchConfig{Orphaned: true})
	if err != nil || len(results) != 1 || results[0].Package != "orphan" {
		t.Fatalf("orphaned search = %#v, %v", results, err)
	}
	results, err = Search(db, SearchConfig{Maintainer: `^dev@`, Regex: true})
	if err != nil || len(results) != 1 || results[0].Package != "owned" {
		t.Fatalf("maintainer regex = %#v, %v", results, err)
	}
	if _, err := Search(db, SearchConfig{Maintainer: `[`, Regex: true}); err == nil {
		t.Fatal("malformed maintainer regex accepted")
	}
}

func TestSearchMaintainerMutationOrphanPredicateCannotInvert(t *testing.T) {
	db := openTestDB(t)
	ingestTestData(t, db, []*metadata.PackageMetadata{
		{Category: "cat", Package: "maintained", Version: "1", Maintainers: []string{"dev@gentoo.org"}},
		{Category: "cat", Package: "orphan", Version: "1", Maintainers: []string{"maintainer-needed@gentoo.org"}, MaintainerNeeded: true},
	})
	results, err := Search(db, SearchConfig{Orphaned: true})
	if err != nil || len(results) != 1 || !results[0].Orphaned {
		t.Fatalf("orphan predicate inverted: %#v, %v", results, err)
	}
}

func TestSearch_Category(t *testing.T) {
	db := seedTestDB(t)
	results, err := Search(db, SearchConfig{Query: "dev-lang"})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Errorf("expected 2 results (python + rust), got %d", len(results))
	}
}

func TestSearch_FullCategoryPackage(t *testing.T) {
	db := seedTestDB(t)
	for _, cfg := range []SearchConfig{
		{Query: "dev-lang/python"},
		{Query: "DEV-LANG/PYTHON"},
		{Query: "dev-lang/python", Exact: true},
		{Query: "lang/pyth"},
	} {
		results, err := Search(db, cfg)
		if err != nil {
			t.Fatal(err)
		}
		if len(results) != 1 || results[0].Category != "dev-lang" || results[0].Package != "python" {
			t.Fatalf("Search(%#v) = %#v, want dev-lang/python", cfg, results)
		}
	}
}

func TestSearch_PackageGlob(t *testing.T) {
	db := seedTestDB(t)
	tests := []struct {
		query string
		want  []string
	}{
		{query: "app-editors/*", want: []string{"app-editors/vim"}},
		{query: "dev-lang/*", want: []string{"dev-lang/python", "dev-lang/rust"}},
		{query: "*/vim", want: []string{"app-editors/vim"}},
		{query: "pyth?n", want: []string{"dev-lang/python"}},
		{query: "DEV-LANG/R*", want: []string{"dev-lang/rust"}},
	}
	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			results, err := Search(db, SearchConfig{Query: tt.query})
			if err != nil {
				t.Fatal(err)
			}
			got := make([]string, 0, len(results))
			for _, result := range results {
				got = append(got, result.Category+"/"+result.Package)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("Search(%q) = %v, want %v", tt.query, got, tt.want)
			}
		})
	}
}

func TestSearch_InvalidPackageGlob(t *testing.T) {
	db := seedTestDB(t)
	if _, err := Search(db, SearchConfig{Query: "app-editors/["}); err == nil {
		t.Fatal("invalid package glob was accepted")
	}
}

func TestSearch_CategoryFilter(t *testing.T) {
	db := seedTestDB(t)
	results, err := Search(db, SearchConfig{Category: "app-editors"})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) < 1 {
		t.Fatalf("expected at least 1 result, got %d", len(results))
	}
	if results[0].Package != "vim" {
		t.Errorf("expected vim, got %s", results[0].Package)
	}
}

func TestSearch_NameFilter(t *testing.T) {
	db := seedTestDB(t)
	results, err := Search(db, SearchConfig{Name: "python"})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Errorf("expected 1 result, got %d", len(results))
	}
	if results[0].Package != "python" {
		t.Errorf("expected python, got %s", results[0].Package)
	}
}

func TestSearch_Description(t *testing.T) {
	db := seedTestDB(t)
	results, err := Search(db, SearchConfig{Query: "interactive", Description: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Errorf("expected 1 result for 'interactive', got %d", len(results))
	}
}

func TestSearch_Installed(t *testing.T) {
	db := seedTestDB(t)

	vdbPath := t.TempDir()
	os.MkdirAll(filepath.Join(vdbPath, "sys-devel", "gcc"), 0755)
	os.MkdirAll(filepath.Join(vdbPath, "dev-lang", "python"), 0755)

	results, err := Search(db, SearchConfig{Installed: true, VDBPath: vdbPath})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Errorf("expected 2 installed results, got %d: %+v", len(results), results)
	}
}

func TestSearch_Exact(t *testing.T) {
	db := seedTestDB(t)
	results, err := Search(db, SearchConfig{Query: "vim", Exact: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Errorf("expected 1 result for exact 'vim', got %d", len(results))
	}
}

func TestSearch_CaseInsensitive(t *testing.T) {
	db := seedTestDB(t)
	results, err := Search(db, SearchConfig{Query: "GCC"})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Errorf("expected 1 result for 'GCC', got %d", len(results))
	}
}

func TestSearch_NoResults(t *testing.T) {
	db := seedTestDB(t)
	results, err := Search(db, SearchConfig{Query: "zzz_nonexistent"})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 0 {
		t.Errorf("expected 0 results, got %d", len(results))
	}
}

func TestSearch_EmptyQuery(t *testing.T) {
	db := seedTestDB(t)
	results, err := Search(db, SearchConfig{Query: ""})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 4 {
		t.Errorf("expected 4 results, got %d", len(results))
	}
}

func TestSearch_Limit(t *testing.T) {
	db := seedTestDB(t)
	results, err := Search(db, SearchConfig{Query: "", Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Errorf("expected 2 results, got %d", len(results))
	}
}

func TestSearch_SortOrder(t *testing.T) {
	db := seedTestDB(t)
	results, err := Search(db, SearchConfig{Query: ""})
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i < len(results); i++ {
		prev := results[i-1]
		curr := results[i]
		if prev.Category > curr.Category {
			t.Errorf("sort error at %d: %s > %s", i, prev.Category, curr.Category)
		} else if prev.Category == curr.Category && prev.Package > curr.Package {
			t.Errorf("sort error at %d package: %s > %s", i, prev.Package, curr.Package)
		}
	}
}

func TestSearch_SortByVersion(t *testing.T) {
	db := seedTestDB(t)
	results, err := Search(db, SearchConfig{Sort: SortByVersion})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) < 2 {
		t.Fatal("not enough results")
	}
	first := results[0].Version
	if first == "" {
		t.Error("first result has empty version")
	}
}

func TestSearch_SortBySlot(t *testing.T) {
	db := seedTestDB(t)
	results, err := Search(db, SearchConfig{Sort: SortBySlot})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) < 2 {
		t.Fatal("not enough results")
	}
}

func TestSearch_UseFilter(t *testing.T) {
	db := seedTestDB(t)
	results, err := Search(db, SearchConfig{Use: "fortran"})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Errorf("expected 1 result with fortran USE, got %d", len(results))
	}
	if results[0].Package != "gcc" {
		t.Errorf("expected gcc, got %s", results[0].Package)
	}
}

func TestSearch_UseFilterNegative(t *testing.T) {
	db := seedTestDB(t)
	results, err := Search(db, SearchConfig{Use: "-fortran"})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range results {
		if stringsHasIuseFlag(r.IUSE, "fortran") {
			t.Errorf("%s has fortran but filter was -fortran", r.Package)
		}
	}
}

func TestSearch_RegexFilter(t *testing.T) {
	db := seedTestDB(t)
	results, err := Search(db, SearchConfig{Name: "^py", Regex: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Errorf("expected 1 result for regex '^py', got %d", len(results))
	}
}

func TestSearch_KeywordsFilter(t *testing.T) {
	db := seedTestDB(t)
	results, err := Search(db, SearchConfig{Keywords: "~arm64"})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Errorf("expected 1 result with ~arm64, got %d", len(results))
	}
}

func TestSearch_StableFilter(t *testing.T) {
	db := seedTestDB(t)
	results, err := Search(db, SearchConfig{Stable: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range results {
		if !r.Stable {
			t.Errorf("%s should be stable", r.Package)
		}
	}
}

func TestSearch_TestingFilter(t *testing.T) {
	db := seedTestDB(t)
	results, err := Search(db, SearchConfig{Testing: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range results {
		if !r.Testing {
			t.Errorf("%s should have testing keywords", r.Package)
		}
	}
}

func TestSearch_Versions(t *testing.T) {
	db := seedTestDB(t)
	repoPath := createTestRepo(t, []struct {
		cat, pkg string
		versions []string
	}{
		{cat: "app-editors", pkg: "vim", versions: []string{"9.0.2100", "9.0.2000", "8.2.3456"}},
	})

	results, err := Search(db, SearchConfig{
		Query:    "vim",
		Versions: true,
		RepoPath: repoPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	r := results[0]
	if len(r.AllVersions) != 3 {
		t.Errorf("expected 3 versions, got %d: %v", len(r.AllVersions), r.AllVersions)
	}
}

func TestSearch_VersionsNoRepo(t *testing.T) {
	db := seedTestDB(t)
	results, err := Search(db, SearchConfig{
		Query:    "vim",
		Versions: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Errorf("expected 1 result, got %d", len(results))
	}
}

func TestSearch_Duplicates(t *testing.T) {
	db := seedTestDB(t)
	repoPath := createTestRepo(t, []struct {
		cat, pkg string
		versions []string
	}{
		{cat: "sys-devel", pkg: "gcc", versions: []string{"13.2.0", "13.1.0", "12.3.0"}},
	})

	results, err := Search(db, SearchConfig{
		Query:      "gcc",
		Duplicates: true,
		RepoPath:   repoPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 3 {
		t.Errorf("expected 3 duplicates, got %d", len(results))
	}
	seen := make(map[string]bool)
	for _, r := range results {
		key := r.Category + "/" + r.Package + "-" + r.Version
		if seen[key] {
			t.Errorf("duplicate result: %s", key)
		}
		seen[key] = true
	}
}

func TestSearch_Format(t *testing.T) {
	r := SearchResult{
		Category:    "dev-lang",
		Package:     "python",
		Version:     "3.12.0",
		Slot:        "3.12",
		Description: "An interpreted language",
		Homepage:    "https://python.org",
		License:     "PSF-2",
		Keywords:    "amd64",
		Installed:   true,
		IsMasked:    false,
	}

	result := FormatResult(r, "<category>/<name>-<version>:<slot> <description>")
	expected := "dev-lang/python-3.12.0:3.12 An interpreted language"
	if result != expected {
		t.Errorf("format mismatch:\ngot:  %q\nwant: %q", result, expected)
	}
}

func TestSearch_FormatInstalled(t *testing.T) {
	r := SearchResult{
		Category:  "app-editors",
		Package:   "vim",
		Version:   "9.0.2100",
		Installed: true,
	}

	result := FormatResult(r, "[<installed>] <category>/<name>")
	if result != "[I] app-editors/vim" {
		t.Errorf("format installed mismatch: got %q", result)
	}

	r2 := SearchResult{Category: "app-editors", Package: "vim", Version: "9.0.2100", Installed: false}
	result2 := FormatResult(r2, "[<installed>] <category>/<name>")
	if result2 != "[] app-editors/vim" {
		t.Errorf("format uninstalled mismatch: got %q", result2)
	}
}

func TestSearch_FormatMasked(t *testing.T) {
	r := SearchResult{
		Category: "app-misc",
		Package:  "foo",
		Version:  "1.0.0",
		IsMasked: true,
	}

	result := FormatResult(r, "<category>/<name>-<version> [<masked>]")
	if !strings.Contains(result, "[M]") {
		t.Errorf("expected masked marker, got %q", result)
	}
}

func TestSearch_FormatRevision(t *testing.T) {
	r := SearchResult{Version: "1.2.3-r5"}
	result := FormatResult(r, "rev=<revision>")
	if result != "rev=5" {
		t.Errorf("expected rev=5, got %q", result)
	}
}

func TestSearch_Print(t *testing.T) {
	r := SearchResult{
		Category: "dev-lang",
		Package:  "python",
		Version:  "3.12.0",
		Slot:     "3.12",
	}

	result := PrintResult(r, []string{"category", "name", "version"})
	expected := "dev-lang python 3.12.0"
	if result != expected {
		t.Errorf("print mismatch:\ngot:  %q\nwant: %q", result, expected)
	}
}

func TestSearch_JSONOutput(t *testing.T) {
	results := []SearchResult{
		{
			Category: "dev-lang", Package: "python", Version: "3.12.0",
			BestVersion: "3.13.0", BestVisibleVersion: "3.12.0",
		},
	}

	out, err := JSONOutput(results)
	if err != nil {
		t.Fatal(err)
	}

	var parsed []SearchResult
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Errorf("invalid JSON: %v\n%s", err, out)
	}
	if len(parsed) != 1 {
		t.Errorf("expected 1 result in JSON, got %d", len(parsed))
	}
	if parsed[0].Package != "python" {
		t.Errorf("expected python in JSON, got %s", parsed[0].Package)
	}
	if parsed[0].BestVersion != "3.13.0" || parsed[0].BestVisibleVersion != "3.12.0" {
		t.Errorf("version summary fields were not preserved: %#v", parsed[0])
	}
}

func TestSearch_JSONOutputNil(t *testing.T) {
	out, err := JSONOutput(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "[") {
		t.Errorf("expected JSON array, got %q", out)
	}
}

func TestSearch_Brief(t *testing.T) {
	r := SearchResult{
		Category:  "dev-lang",
		Package:   "python",
		Version:   "3.12.0",
		Slot:      "3.12",
		Installed: true,
	}

	result := BriefResult(r)
	expected := "[I] dev-lang/python-3.12.0:3.12"
	if result != expected {
		t.Errorf("brief mismatch:\ngot:  %q\nwant: %q", result, expected)
	}
}

func TestSearch_BriefNoSlot(t *testing.T) {
	r := SearchResult{
		Category: "dev-lang",
		Package:  "python",
		Version:  "3.12.0",
		Slot:     "",
	}

	result := BriefResult(r)
	expected := "[] dev-lang/python-3.12.0:0"
	if result != expected {
		t.Errorf("brief no-slot mismatch: got %q", result)
	}
}

func TestSearch_And(t *testing.T) {
	db := seedTestDB(t)
	results, err := Search(db, SearchConfig{
		Query: "systems programming",
		And:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	foundRust := false
	for _, r := range results {
		if r.Package == "rust" {
			foundRust = true
		}
	}
	if !foundRust {
		t.Error("expected rust to match 'systems programming' with --and")
	}
}

func TestSearch_Not(t *testing.T) {
	db := seedTestDB(t)
	results, err := Search(db, SearchConfig{
		Query: "",
		Not:   "rust",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range results {
		if r.Package == "rust" {
			t.Errorf("rust should have been excluded by --not")
		}
	}
}

func TestSearch_World(t *testing.T) {
	db := seedTestDB(t)

	worldPath := filepath.Join(t.TempDir(), "world")
	if err := os.WriteFile(worldPath, []byte("sys-devel/gcc\ndev-lang/python\n"), 0644); err != nil {
		t.Fatal(err)
	}

	// Both packages are installed. Only the selected roots belong in the result.
	vdbPath := t.TempDir()
	for _, cpv := range []string{"sys-devel/gcc-1", "dev-lang/python-1", "app-editors/vim-1"} {
		if err := os.MkdirAll(filepath.Join(vdbPath, cpv), 0755); err != nil {
			t.Fatal(err)
		}
	}
	results, err := Search(db, SearchConfig{Installed: true, World: true, ConfigRoot: t.TempDir(), WorldFile: worldPath, VDBPath: vdbPath})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 installed, got %d", len(results))
	}

	cpFound := make(map[string]bool)
	for _, r := range results {
		cpFound[r.Category+"/"+r.Package] = true
	}
	if !cpFound["sys-devel/gcc"] || !cpFound["dev-lang/python"] {
		t.Errorf("missing expected packages: %v", cpFound)
	}
}

func TestSearch_System(t *testing.T) {
	db := seedTestDB(t)

	vdbPath := t.TempDir()
	os.MkdirAll(filepath.Join(vdbPath, "sys-devel", "gcc"), 0755)
	os.MkdirAll(filepath.Join(vdbPath, "dev-lang", "python"), 0755)

	results, err := Search(db, SearchConfig{Installed: true, VDBPath: vdbPath})
	if err != nil || len(results) != 2 {
		t.Fatalf("expected two installed before filtering, got %d, %v", len(results), err)
	}
	cfg := setFixture(t, "9")
	cfg.VDBPath = vdbPath
	if err := os.WriteFile(filepath.Join(cfg.RepoPath, "profiles/active/packages"), []byte("*sys-devel/gcc\n"), 0644); err != nil {
		t.Fatal(err)
	}
	results, err = Search(db, cfg)
	if err != nil || len(results) != 1 || results[0].Package != "gcc" {
		t.Fatalf("system set: %v, %v", results, err)
	}
}

func TestSearch_DependsOn(t *testing.T) {
	db := seedTestDB(t)
	results, err := Search(db, SearchConfig{
		DependsOn: "virtual/libc",
	})
	if err != nil {
		t.Fatal(err)
	}
	foundGcc := false
	for _, r := range results {
		if r.Package == "gcc" {
			foundGcc = true
		}
	}
	if !foundGcc {
		t.Errorf("expected gcc to depend on virtual/libc, got %d results", len(results))
	}
}

func TestSearch_RequiredBy(t *testing.T) {
	db := openTestDB(t)
	entries := []*metadata.PackageMetadata{
		{Category: "sys-devel", Package: "gcc", Version: "13.2.0", DESCRIPTION: "GCC", SLOT: "13", IUSE: "", KEYWORDS: "amd64", LICENSE: "GPL-3", DEPEND: "virtual/libc", RDEPEND: ""},
		{Category: "virtual", Package: "libc", Version: "1", DESCRIPTION: "Virtual libc", SLOT: "0", IUSE: "", KEYWORDS: "amd64", LICENSE: "GPL-2", DEPEND: "", RDEPEND: ""},
	}
	ingestTestData(t, db, entries)

	results, err := Search(db, SearchConfig{
		RequiredBy: "sys-devel/gcc",
	})
	if err != nil {
		t.Fatal(err)
	}
	foundLibc := false
	for _, r := range results {
		if r.Package == "libc" && r.Category == "virtual" {
			foundLibc = true
		}
	}
	if !foundLibc {
		t.Errorf("expected gcc's deps to include virtual/libc, got %d results", len(results))
		for _, r := range results {
			t.Logf("  result: %s/%s", r.Category, r.Package)
		}
	}
}

func TestSearch_RequiredByNotFound(t *testing.T) {
	db := seedTestDB(t)
	results, err := Search(db, SearchConfig{
		RequiredBy: "nonexistent/package",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 0 {
		t.Errorf("expected 0 results for nonexistent package, got %d", len(results))
	}
}

func TestSearch_HasUse(t *testing.T) {
	db := seedTestDB(t)
	results, err := Search(db, SearchConfig{
		HasUse: "fortran",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Errorf("expected 1 result with fortran IUSE, got %d", len(results))
	}
	if results[0].Package != "gcc" {
		t.Errorf("expected gcc, got %s", results[0].Package)
	}
}

func TestSearch_HasUseNotFound(t *testing.T) {
	db := seedTestDB(t)
	results, err := Search(db, SearchConfig{
		HasUse: "nonexistent_flag",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 0 {
		t.Errorf("expected 0 results, got %d", len(results))
	}
}

func TestSearch_HasVersion(t *testing.T) {
	db := seedTestDB(t)
	results, err := Search(db, SearchConfig{
		HasVersion: "13.*",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Errorf("expected 1 result with version 13.*, got %d", len(results))
	}
	if results[0].Package != "gcc" {
		t.Errorf("expected gcc, got %s", results[0].Package)
	}
}

func TestSearch_HasVersionExact(t *testing.T) {
	db := seedTestDB(t)
	results, err := Search(db, SearchConfig{
		HasVersion: "1.75.0",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Errorf("expected 1 result with version 1.75.0, got %d", len(results))
	}
}

func TestSearch_Masked(t *testing.T) {
	db := seedTestDBExtended(t)
	results, err := Search(db, SearchConfig{Masked: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range results {
		if !r.IsMasked {
			t.Errorf("%s should be masked", r.Package)
		}
	}
	if len(results) == 0 {
		t.Error("expected at least 1 masked package")
	}
}

func TestSearch_Overflow(t *testing.T) {
	db := seedTestDBExtended(t)
	results, err := Search(db, SearchConfig{Overflow: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range results {
		if !r.IsOverflow {
			t.Errorf("%s should be overflow", r.Package)
		}
	}
	foundBar := false
	for _, r := range results {
		if r.Package == "bar" {
			foundBar = true
		}
	}
	if !foundBar {
		t.Errorf("expected bar in overflow results")
	}
}

func TestSearch_Care(t *testing.T) {
	db := seedTestDBExtended(t)
	results, err := Search(db, SearchConfig{Care: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range results {
		if !r.IsMasked && !r.IsOverflow {
			t.Errorf("%s should need care (masked or overflow)", r.Package)
		}
	}
	if len(results) == 0 {
		t.Error("expected at least 1 care-needed package")
	}
}

func TestSearch_OnlyNames(t *testing.T) {
	db := seedTestDB(t)
	results, err := Search(db, SearchConfig{Query: "dev-lang"})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 {
		t.Errorf("expected 2 results for only-names test, got %d", len(results))
	}
	names := make(map[string]bool)
	for _, r := range results {
		names[r.Package] = true
	}
	if !names["python"] || !names["rust"] {
		t.Errorf("missing packages: %v", names)
	}
}

func TestSearch_CountOnly(t *testing.T) {
	db := seedTestDB(t)
	results, err := Search(db, SearchConfig{Query: ""})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 4 {
		t.Errorf("expected count 4, got %d", len(results))
	}
}

func TestSearch_Dump(t *testing.T) {
	r := SearchResult{
		Category:    "dev-lang",
		Package:     "python",
		Version:     "3.12.0",
		Slot:        "3.12",
		Description: "An interpreted language",
		Homepage:    "https://python.org",
		Keywords:    "amd64",
		IUSE:        "ssl sqlite",
		License:     "PSF-2",
		Installed:   true,
		IsMasked:    false,
		AllVersions: []string{"3.12.0", "3.11.5"},
	}

	result := DumpResult(r)
	if !strings.Contains(result, "category=dev-lang") {
		t.Error("dump missing category")
	}
	if !strings.Contains(result, "name=python") {
		t.Error("dump missing name")
	}
	if !strings.Contains(result, "versions=3.12.0 3.11.5") {
		t.Error("dump missing versions")
	}
}

func TestSearch_ResultMasking(t *testing.T) {
	db := seedTestDBExtended(t)

	vdbPath := t.TempDir()

	results, err := Search(db, SearchConfig{Query: "foo", VDBPath: vdbPath})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	if !results[0].IsMasked {
		t.Error("foo (empty keywords) should be marked as masked")
	}
}

func TestSearch_ResultOverflow(t *testing.T) {
	db := seedTestDBExtended(t)

	vdbPath := t.TempDir()

	results, err := Search(db, SearchConfig{Query: "bar", VDBPath: vdbPath})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	if !results[0].IsOverflow {
		t.Error("bar (~amd64 ~x86 only) should be marked as overflow")
	}
}

func TestSearch_InstalledVersion(t *testing.T) {
	db := seedTestDB(t)

	vdbPath := t.TempDir()
	pkgDir := filepath.Join(vdbPath, "sys-devel", "gcc")
	os.MkdirAll(pkgDir, 0755)
	os.MkdirAll(filepath.Join(pkgDir, "gcc-13.2.0"), 0755)

	results, err := Search(db, SearchConfig{Query: "gcc", VDBPath: vdbPath})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	if results[0].InstalledVer != "13.2.0" {
		t.Errorf("expected installed version 13.2.0, got %q", results[0].InstalledVer)
	}
}

func TestSearchDependencyFieldsUsePreferredVersionAndReturnedRows(t *testing.T) {
	db := openTestDB(t)
	ingestTestData(t, db, []*metadata.PackageMetadata{
		{Category: "cat", Package: "a", Version: "1", KEYWORDS: "amd64", DEPEND: "cat/old"},
		{Category: "cat", Package: "a", Version: "2", KEYWORDS: "~arm", DEPEND: "cat/b cat/a", RDEPEND: "cat/b"},
		{Category: "cat", Package: "b", Version: "1", KEYWORDS: "amd64", RDEPEND: "cat/a"},
		{Category: "cat", Package: "c", Version: "1", KEYWORDS: "amd64", DEPEND: "cat/a"},
	})
	for _, cfg := range []SearchConfig{
		{Query: "cat", Exact: true, Limit: 2},
		{Keywords: "amd64", Limit: 2},
	} {
		cfg.VDBPath = t.TempDir()
		got, err := Search(db, cfg)
		if err != nil || len(got) != 2 {
			t.Fatalf("Search(%+v): %v, %d rows", cfg, err, len(got))
		}
		if got[0].Package != "a" || !reflect.DeepEqual(got[0].DependsOn, []string{"cat/b", "cat/a"}) ||
			!reflect.DeepEqual(got[0].RequiredBy, []string{"cat/b"}) || !reflect.DeepEqual(got[1].RequiredBy, []string{"cat/a"}) {
			t.Fatalf("unexpected dependency fields for %+v: %+v", cfg, got)
		}
	}
}

func TestReverseDependenciesWithDuplicateVersionRows(t *testing.T) {
	db := openTestDB(t)
	ingestTestData(t, db, []*metadata.PackageMetadata{
		{Category: "cat", Package: "a", Version: "1", DEPEND: "cat/a"},
		{Category: "cat", Package: "b", Version: "1", DEPEND: "cat/a"},
	})
	rows := []SearchResult{{Category: "cat", Package: "a", Version: "1"}, {Category: "cat", Package: "b", Version: "1"}, {Category: "cat", Package: "a", Version: "2"}}
	populateDepFields(db, rows, nil)
	for i, want := range [][]string{{"cat/b", "cat/a"}, nil, {"cat/a", "cat/b"}} {
		if !reflect.DeepEqual(rows[i].RequiredBy, want) {
			t.Errorf("row %d required by %v, want %v", i, rows[i].RequiredBy, want)
		}
	}
}

func TestSearch_DependsOnField(t *testing.T) {
	db := seedTestDB(t)
	results, err := Search(db, SearchConfig{Query: "vim"})
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	r := results[0]
	if len(r.DependsOn) == 0 {
		t.Error("vim should have DependsOn populated")
	}
	foundGcc := false
	foundPython := false
	for _, d := range r.DependsOn {
		if strings.Contains(d, "gcc") {
			foundGcc = true
		}
		if strings.Contains(d, "python") {
			foundPython = true
		}
	}
	if !foundGcc {
		t.Errorf("vim missing gcc dep, deps: %v", r.DependsOn)
	}
	if !foundPython {
		t.Errorf("vim missing python dep, deps: %v", r.DependsOn)
	}
}

func TestMatchVersionGlob(t *testing.T) {
	tests := []struct {
		version string
		pattern string
		want    bool
	}{
		{"1.2.3", "1.*", true},
		{"1.2.3", "2.*", false},
		{"3.12.0", "3.12.*", true},
		{"3.12.0", "3.11.*", false},
		{"13.2.0", "13.*", true},
		{"1.0", "*", true},
		{"9999", "9999", true},
	}

	for _, tt := range tests {
		got := matchVersionGlob(tt.version, tt.pattern)
		if got != tt.want {
			t.Errorf("matchVersionGlob(%q, %q) = %v, want %v", tt.version, tt.pattern, got, tt.want)
		}
	}
}

func TestHasUseFlag(t *testing.T) {
	tests := []struct {
		iuse string
		flag string
		want bool
	}{
		{"ssl sqlite", "ssl", true},
		{"ssl sqlite", "fortran", false},
		{"+ssl -sqlite", "ssl", true},
		{"+ssl -sqlite", "sqlite", true},
		{"", "anything", false},
	}

	for _, tt := range tests {
		got := hasUseFlag(tt.iuse, tt.flag)
		if got != tt.want {
			t.Errorf("hasUseFlag(%q, %q) = %v, want %v", tt.iuse, tt.flag, got, tt.want)
		}
	}
}

func TestExtractCP(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{">=dev-lang/python-3.12", "dev-lang/python"},
		{"sys-devel/gcc", "sys-devel/gcc"},
		{"~dev-lang/python-3.12:3.12", "dev-lang/python"},
		{"=sys-libs/glibc-2.38", "sys-libs/glibc"},
		{"", ""},
		{"no-slash", ""},
	}

	for _, tt := range tests {
		got := extractCP(tt.input)
		if got != tt.want {
			t.Errorf("extractCP(%q) = %q, want %q", tt.input, got, tt.want)
		}
	}
}

func TestBestVersionString(t *testing.T) {
	got := bestVersionString([]string{"1.0", "2.0", "1.5"})
	if got != "2.0" {
		t.Errorf("bestVersionString = %q, want 2.0", got)
	}

	got = bestVersionString([]string{})
	if got != "" {
		t.Errorf("bestVersionString empty = %q, want empty", got)
	}

	got = bestVersionString([]string{"13.2.0", "13.1.0", "12.3.0"})
	if got != "13.2.0" {
		t.Errorf("bestVersionString = %q, want 13.2.0", got)
	}
}

func TestPrintResult(t *testing.T) {
	r := SearchResult{
		Category:    "app-editors",
		Package:     "vim",
		Version:     "9.0.2100",
		Slot:        "0",
		Description: "Improved vi-style text editor",
		Homepage:    "https://vim.org",
		Keywords:    "amd64",
		License:     "vim",
		IUSE:        "X gtk",
	}

	tests := []struct {
		fields []string
		want   string
	}{
		{[]string{"category", "name"}, "app-editors vim"},
		{[]string{"package", "version"}, "vim 9.0.2100"},
		{[]string{"description"}, "Improved vi-style text editor"},
		{[]string{"homepage"}, "https://vim.org"},
		{[]string{"unknown_field"}, ""},
		{[]string{}, ""},
	}

	for _, tt := range tests {
		got := PrintResult(r, tt.fields)
		if got != tt.want {
			t.Errorf("PrintResult(fields=%v) = %q, want %q", tt.fields, got, tt.want)
		}
	}
}

func TestMatchField(t *testing.T) {
	if !matchField("dev-lang/python", "python", "python", false) {
		t.Error("substring match should return true")
	}
	if !matchField("dev-lang/python", "DEV-LANG/python", "dev-lang/python", false) {
		t.Error("case-insensitive substring match should return true")
	}
	if !matchField("dev-lang/python", "", "", false) {
		t.Error("empty query should return true")
	}
	if !matchField("dev-lang/python", "dev-lang/python", "dev-lang/python", true) {
		t.Error("exact match should return true")
	}
	if matchField("dev-lang/python", "python", "python", true) {
		t.Error("exact match with different string should return false")
	}
	if !matchField("dev-lang/python", "Dev-Lang/Python", "dev-lang/python", true) {
		t.Error("exact match should be case-insensitive (via EqualFold)")
	}
}

func TestFilterByWorldSet_WithWorldSet(t *testing.T) {
	db := openTestDB(t)
	ingestTestData(t, db, []*metadata.PackageMetadata{
		{Category: "sys-apps", Package: "portage", Version: "1.0"},
		{Category: "dev-lang", Package: "python", Version: "3.12"},
		{Category: "app-editors", Package: "vim", Version: "9.0"},
	})
	cfg := SearchConfig{World: true, ConfigRoot: t.TempDir(), WorldFile: filepath.Join(t.TempDir(), "world"), VDBPath: t.TempDir()}
	if err := os.WriteFile(cfg.WorldFile, []byte("sys-apps/portage\ndev-lang/python\n"), 0644); err != nil {
		t.Fatal(err)
	}
	got, err := Search(db, cfg)
	if err != nil || len(got) != 2 || got[0].Package != "python" || got[1].Package != "portage" {
		t.Fatalf("filtered=%v err=%v", got, err)
	}
}

func TestFilterByWorldSet_EmptyWorldSet(t *testing.T) {
	db := seedTestDB(t)
	cfg := SearchConfig{World: true, ConfigRoot: t.TempDir(), WorldFile: filepath.Join(t.TempDir(), "world"), VDBPath: t.TempDir()}
	if err := os.WriteFile(cfg.WorldFile, nil, 0644); err != nil {
		t.Fatal(err)
	}
	if got, err := Search(db, cfg); err != nil || len(got) != 0 {
		t.Fatalf("empty set returned %d packages, %v", len(got), err)
	}
	cfg.World = false
	if got, err := Search(db, cfg); err != nil || len(got) != 4 {
		t.Fatalf("no filter returned %d packages, %v", len(got), err)
	}
}

func TestReplaceInstalledVersions(t *testing.T) {
	r := SearchResult{
		Category:     "dev-lang",
		Package:      "python",
		Version:      "3.12.0",
		InstalledVer: "3.12.0",
	}
	result := FormatResult(r, "<category>/<name>-<version> <installedversions:INSTALLED>")
	expected := "dev-lang/python-3.12.0 [3.12.0]"
	if result != expected {
		t.Errorf("got %q, want %q", result, expected)
	}
}

func TestReplaceInstalledVersions_Empty(t *testing.T) {
	r := SearchResult{
		Category:     "dev-lang",
		Package:      "python",
		Version:      "3.12.0",
		InstalledVer: "",
	}
	result := FormatResult(r, "<category>/<name>-<version> <installedversions:INSTALLED>")
	expected := "dev-lang/python-3.12.0 "
	if result != expected {
		t.Errorf("got %q, want %q", result, expected)
	}
}

func stringsHasIuseFlag(iuse, flag string) bool {
	for _, f := range strings.Fields(iuse) {
		if f == flag {
			return true
		}
	}
	return false
}

func TestSearchHyphenatedDependenciesAndUseDefaults(t *testing.T) {
	db := openTestDB(t)
	ingestTestData(t, db, []*metadata.PackageMetadata{
		{Category: "dev-libs", Package: "foo-bar", Version: "1", IUSE: "+tls -test"},
		{Category: "app-misc", Package: "client", Version: "2", DEPEND: ">=dev-libs/foo-bar-1:0[tls] dev-libs/foo-bar"},
	})
	for _, tc := range []struct {
		cfg  SearchConfig
		want int
	}{
		{SearchConfig{RequiredBy: "app-misc/client"}, 1},
		{SearchConfig{Query: "foo-bar", Use: "+tls +test"}, 1},
		{SearchConfig{Query: "foo-bar", Use: "-tls"}, 0},
	} {
		rows, err := Search(db, tc.cfg)
		if err != nil || len(rows) != tc.want {
			t.Errorf("%+v: %v, %v", tc.cfg, rows, err)
		}
	}
	rows, err := Search(db, SearchConfig{})
	if err != nil || len(rows) != 2 || !reflect.DeepEqual(rows[0].DependsOn, []string{"dev-libs/foo-bar"}) || !reflect.DeepEqual(rows[1].RequiredBy, []string{"app-misc/client"}) {
		t.Fatalf("incorrect dependency identities: %+v, %v", rows, err)
	}
}

func TestReadOnlySearchIndexAndFallback(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	dir, vdb := t.TempDir(), t.TempDir()
	db, err := ingest.OpenDB(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	var entries []*metadata.PackageMetadata
	for i := range 70 {
		m := &metadata.PackageMetadata{Category: "dev-libs", Package: fmt.Sprintf("libfoo%02d", i), Version: "1", SLOT: "0"}
		names = append(names, m.Key())
		entries = append(entries, m)
	}
	ingestTestData(t, db, entries)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, subdir := range []string{"libfoo00-1", "libfoo01/libfoo01-1"} {
		if err := os.MkdirAll(filepath.Join(vdb, "dev-libs", subdir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	db, err = ingest.OpenReadOnlyDB(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cfg := SearchConfig{Query: "DEV-LIBS/libfoo", VDBPath: vdb}
	want, err := Search(db, cfg)
	if err != nil || len(want) != len(entries) || !want[0].Installed || !want[1].Installed || want[2].Installed {
		t.Fatalf("search without index returned %d rows, err=%v", len(want), err)
	}
	for i, result := range want {
		if result.Package != entries[i].Package {
			t.Fatalf("row %d: %s", i, result.Package)
		}
	}
	path := nameindex.Path(dir)
	if err := nameindex.Write(path, names); err != nil {
		t.Fatal(err)
	}
	for _, corrupt := range []bool{false, true} {
		if corrupt {
			if err := os.WriteFile(path, []byte("invalid"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		got, err := Search(db, cfg)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("different results with corrupt=%v, rows=%d, err=%v", corrupt, len(got), err)
		}
	}
	if _, err := Search(db, SearchConfig{Query: "missing", Regex: true, Maintainer: "["}); err == nil {
		t.Fatal("invalid maintainer regex ignored")
	}
}

func TestQueryPatternsAndVersionSelection(t *testing.T) {
	db := openTestDB(t)
	ingestTestData(t, db, []*metadata.PackageMetadata{
		{Category: "dev-libs", Package: "foo-tools", Version: "1.4", DESCRIPTION: "Old client", RDEPEND: "cat/old"},
		{Category: "dev-libs", Package: "foo-tools", Version: "2.0", DESCRIPTION: "Current client", RDEPEND: "cat/new"},
		{Category: "cat", Package: "old", Version: "1"},
		{Category: "cat", Package: "new", Version: "1"},
	})
	for _, tc := range []struct {
		cfg          SearchConfig
		pkg, version string
	}{
		{SearchConfig{Query: "^dev-libs/foo-(tools|data)$", Regex: true}, "foo-tools", "2.0"},
		{SearchConfig{Query: "^foo-.*$", Regex: true}, "foo-tools", "2.0"},
		{SearchConfig{Query: "^Current (client|server)$", Regex: true, Description: true}, "foo-tools", "2.0"},
		{SearchConfig{Query: "foo-tools", HasVersion: "1.?"}, "foo-tools", "1.4"},
		{SearchConfig{Query: "foo-tools", HasVersion: "1.*"}, "foo-tools", "1.4"},
		{SearchConfig{RequiredBy: "dev-libs/foo-tools"}, "new", "1"},
		{SearchConfig{Query: "foo-tools", DependsOn: "^cat/new$", Regex: true}, "foo-tools", "2.0"},
	} {
		tc.cfg.VDBPath = t.TempDir()
		rows, err := Search(db, tc.cfg)
		if err != nil || len(rows) != 1 || rows[0].Package != tc.pkg || rows[0].Version != tc.version {
			t.Errorf("query=%q version=%q required-by=%q depends-on=%q: rows=%v err=%v", tc.cfg.Query, tc.cfg.HasVersion, tc.cfg.RequiredBy, tc.cfg.DependsOn, rows, err)
		}
	}
	for _, cfg := range []SearchConfig{{Query: "(broken", Regex: true}, {Query: "missing", HasVersion: "["}} {
		if _, err := Search(db, cfg); err == nil {
			t.Errorf("accepted malformed query %+v", cfg)
		}
	}
}

func TestWorldFilterRespectsPackageBoundaries(t *testing.T) {
	db := openTestDB(t)
	ingestTestData(t, db, []*metadata.PackageMetadata{
		{Category: "dev-libs", Package: "foo", Version: "10"},
		{Category: "dev-libs", Package: "foo-tools", Version: "2", SLOT: "0", Repository: "gentoo"},
		{Category: "dev-libs", Package: "foo-tools", Version: "3", SLOT: "0", Repository: "overlay"},
	})
	cfg := SearchConfig{World: true, ConfigRoot: t.TempDir(), WorldFile: filepath.Join(t.TempDir(), "world"), VDBPath: t.TempDir()}
	if err := os.WriteFile(cfg.WorldFile, []byte(">=dev-libs/foo-tools-2:0::gentoo\n"), 0644); err != nil {
		t.Fatal(err)
	}
	got, err := Search(db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Package != "foo-tools" || got[0].Version != "2" {
		t.Fatalf("world membership leaked to prefix: %+v", got)
	}
}

func TestDependencySearchSkipsBlockers(t *testing.T) {
	db := openTestDB(t)
	ingestTestData(t, db, []*metadata.PackageMetadata{
		{Category: "cat", Package: "app", Version: "1", RDEPEND: "!cat/old !!<cat/rival-2 cat/needed"},
		{Category: "cat", Package: "old", Version: "1"},
		{Category: "cat", Package: "rival", Version: "2"},
		{Category: "cat", Package: "needed", Version: "1"},
	})
	vdb := t.TempDir()
	rows, err := Search(db, SearchConfig{RequiredBy: "cat/app", VDBPath: vdb})
	if err != nil || len(rows) != 1 || rows[0].Package != "needed" {
		t.Errorf("blockers listed as dependencies: %+v %v", rows, err)
	}
	rows, err = Search(db, SearchConfig{Query: "app", DependsOn: "cat/old", VDBPath: vdb})
	if err != nil || len(rows) != 0 {
		t.Errorf("reverse dependency through blocker: %+v %v", rows, err)
	}
	rows, err = Search(db, SearchConfig{Query: "app", VDBPath: vdb})
	if err != nil || len(rows) != 1 || !reflect.DeepEqual(rows[0].DependsOn, []string{"cat/needed"}) {
		t.Errorf("bad dependency list: %+v %v", rows, err)
	}
}

func TestNotFilterUsesSameNameAndRegexRulesAsQuery(t *testing.T) {
	db := seedTestDB(t)
	for _, tc := range []struct {
		pattern string
		regex   bool
		count   int
	}{
		{"APP-EDITORS/VIM", false, 0}, {"^app-editors/vim$", true, 0}, {"VIM", true, 1},
	} {
		got, err := Search(db, SearchConfig{Query: "vim", Not: tc.pattern, Regex: tc.regex, VDBPath: t.TempDir()})
		if err != nil || len(got) != tc.count {
			t.Errorf("pattern=%q regex=%v got %d, want %d: %v", tc.pattern, tc.regex, len(got), tc.count, err)
		}
	}
}

func TestSearchInstalledOnlyMetadata(t *testing.T) {
	db := seedTestDB(t)
	root := t.TempDir()
	for _, name := range []string{"virtual/python-9", "virtual/python-10", "dev-lang/python-3.10", "misc/legacy/legacy-1", "misc/empty"} {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		for k, v := range map[string]string{"SLOT": "3/4", "DESCRIPTION": "Retired interpreter", "repository": "old", "IUSE": "ssl", "RDEPEND": "dev-lang/python"} {
			if err := os.WriteFile(filepath.Join(dir, k), []byte(v+"\n"), 0644); err != nil {
				t.Fatal(err)
			}
		}
	}
	run := func(cfg SearchConfig) []SearchResult {
		t.Helper()
		cfg.VDBPath, cfg.IncludeInstalledOnly = root, true
		got, err := Search(db, cfg)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	for _, cfg := range []SearchConfig{
		{Query: "virtual/python", Exact: true, JSON: true},
		{Query: "^virtual/pyt", Regex: true, Installed: true},
		{Query: "virtual/py*", HasUse: "ssl", Versions: true, RepoPath: t.TempDir()},
		{Query: "Retired", Description: true, Category: "virtual"},
		{Query: "python", Exact: true, Category: "virtual", Slot: "3"},
	} {
		got := run(cfg)
		if len(got) != 1 {
			t.Fatalf("%+v: %+v", cfg, got)
		}
		r := got[0]
		if !r.InstalledOnly || !r.Installed || r.Version != "10" || r.BestVersion != "" || len(r.InstalledVersions) != 2 || r.Subslot != "4" || r.Repository != "old" || r.Description != "Retired interpreter" || r.IsMasked || r.Stable || r.Testing {
			t.Fatalf("unexpected installed-only result %+v", r)
		}
	}
	if got := run(SearchConfig{Query: "python", Exact: true, Installed: true}); len(got) != 2 || got[0].InstalledOnly || got[0].Version != "3.12.0" {
		t.Fatalf("index precedence: %+v", got)
	}
	if got := run(SearchConfig{Query: "misc"}); len(got) != 1 || got[0].Package != "legacy" {
		t.Fatalf("legacy layout: %+v", got)
	}
	for _, cfg := range []SearchConfig{{Query: "virtual/python", Stable: true}, {Query: "virtual/python", HasVersion: "1"}, {Query: "Retired", Description: true, Category: "dev-lang"}, {Query: "dev-lang/python", Slot: "3$", Regex: true}} {
		if got := run(cfg); len(got) != 0 {
			t.Fatalf("%+v admitted %+v", cfg, got)
		}
	}
}

func TestPMSBestVisibleSearch(t *testing.T) {
	t.Setenv("ACCEPT_KEYWORDS", "amd64")
	t.Setenv("ARCH", "amd64")
	t.Setenv("USE", "-ssl")
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			db := openTestDB(t)
			root := t.TempDir()
			write := func(name, text string) {
				path := filepath.Join(root, name)
				if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(text), 0644); err != nil {
					t.Fatal(err)
				}
			}
			write("etc/portage/make.conf", "ARCH=amd64\nACCEPT_KEYWORDS=amd64\n")
			write("etc/portage/package.accept_keywords", "=cat/tool-2:0/new::repo ~amd64\n")
			write("etc/portage/package.mask", "=cat/tool-4\n")
			write("world", "cat/tool\n")
			var entries []*metadata.PackageMetadata
			for _, v := range []string{"1", "2", "3", "4"} {
				m := &metadata.PackageMetadata{Category: "cat", Package: "tool", Version: v, SLOT: "0", Subslot: "new", Repository: "repo", EAPI: api, KEYWORDS: "amd64", IUSE: "ssl"}
				if v == "2" {
					m.KEYWORDS = "~amd64 -*"
				}
				if v == "3" {
					m.REQUIRED_USE = "ssl"
				}
				entries = append(entries, m)
				source := "EAPI=" + api + "\n"
				write("repo/cat/tool/tool-"+v+".ebuild", source)
				write("repo/metadata/md5-cache/cat/tool-"+v, fmt.Sprintf("EAPI=%s\nSLOT=0/new\nIUSE=ssl\nKEYWORDS=%s\nREQUIRED_USE=%s\n_md5_=%s\n", api, m.KEYWORDS, m.REQUIRED_USE, metadata.SourceDigest([]byte(source))))
			}
			ingestTestData(t, db, entries)
			for _, world := range []bool{false, true} {
				cfg := SearchConfig{ConfigRoot: filepath.Join(root, "etc/portage"), Query: "tool", Versions: true, World: world, WorldFile: filepath.Join(root, "world"), VDBPath: filepath.Join(root, "var/db/pkg"), RepoPath: filepath.Join(root, "repo")}
				rows, err := Search(db, cfg)
				if err != nil || len(rows) != 1 || rows[0].BestVisibleVersion != "2" || len(rows[0].VersionInfo) != 4 {
					t.Fatalf("world=%t: rows=%+v err=%v", world, rows, err)
				}
				data, err := JSONOutput(rows)
				if err != nil || !strings.Contains(data, `"BestVisibleVersion": "2"`) || strings.Contains(data, `"RequiredUse"`) {
					t.Fatalf("world=%t: json=%s err=%v", world, data, err)
				}
				if !world {
					cfg.SkipVisibility = true
					cfg.ConfigRoot = cfg.WorldFile // Not a directory.
					rows, err = Search(db, cfg)
					if err != nil || len(rows) != 1 || rows[0].BestVisibleVersion != "" || len(rows[0].VersionInfo) != 4 {
						t.Fatalf("metadata-only rows=%+v err=%v", rows, err)
					}
				}
			}
		})
	}
}
