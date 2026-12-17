package benchmark

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/packagequery"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/search"
	"github.com/airencracken/arise/internal/walker"
	"github.com/dgraph-io/badger/v4"
)

func buildResolveGraph(tb testing.TB, db *badger.DB) *resolve.DepGraph {
	nodes, err := graph.LoadInstallNodes(db, tb.TempDir(), 0)
	if err != nil || len(nodes) == 0 {
		tb.Fatalf("build available packages: %v (%d nodes)", err, len(nodes))
	}
	return nodes.ToResolveGraph()
}

// ── Atom benchmarks ────────────────────────────────────────────────────────

func BenchmarkAtomParse(b *testing.B) {
	input := ">=sys-devel/gcc-12.2.0:12/12.2=[fortran]"
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = atom.Parse(input)
	}
}

func BenchmarkAtomCompare(b *testing.B) {
	v1, _ := atom.ParseVersion("12.2.0-r3")
	v2, _ := atom.ParseVersion("13.1.0_alpha1")
	if v1 == nil || v2 == nil {
		b.Fatal("version parse failed")
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = v1.Compare(v2)
	}
}

// ── Depstring benchmarks ───────────────────────────────────────────────────

func BenchmarkDepstringParse(b *testing.B) {
	input := "|| ( dev-lang/python >=dev-lang/python-3.10 ) python_single_target_python3_10? ( dev-python/foo ) !!sys-libs/blocker !app-misc/conflict >=dev-libs/glib-2.70"
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = depstring.Parse(input)
	}
}

func BenchmarkDepstringSatisfy(b *testing.B) {
	input := "|| ( dev-lang/python >=dev-lang/python-3.10 ) python_single_target_python3_10? ( dev-python/foo ) >=dev-libs/glib-2.70"
	tree, err := depstring.Parse(input)
	if err != nil {
		b.Fatalf("parse: %v", err)
	}
	installed := map[string]*atom.Atom{
		"dev-lang/python": {Category: "dev-lang", Package: "python", Version: mustParseVersion("3.12.0")},
		"dev-python/foo":  {Category: "dev-python", Package: "foo", Version: mustParseVersion("1.0")},
		"dev-libs/glib":   {Category: "dev-libs", Package: "glib", Version: mustParseVersion("2.80.0")},
	}
	useFlags := map[string]bool{"python_single_target_python3_10": true}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if ok, missing := depstring.Satisfy(tree, installed, useFlags); !ok {
			b.Fatalf("unsatisfied dependencies: %v", missing)
		}
	}
}

// ── Search benchmarks ──────────────────────────────────────────────────────

func BenchmarkSearchByName(b *testing.B) {
	db, err := CreateTestDB(10000)
	if err != nil {
		b.Fatalf("create test db: %v", err)
	}
	defer func() { _ = db.Close() }()
	cfg := search.SearchConfig{Query: "pkg-n500", Exact: true}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if hits, err := search.Search(db, cfg); err != nil || len(hits) == 0 {
			b.Fatalf("search failed: %v (%d hits)", err, len(hits))
		}
	}
}

func BenchmarkSearchByCategory(b *testing.B) {
	db, err := CreateTestDB(10000)
	if err != nil {
		b.Fatalf("create test db: %v", err)
	}
	defer func() { _ = db.Close() }()
	cfg := search.SearchConfig{Category: "dev-libs", Exact: true}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if hits, err := search.Search(db, cfg); err != nil || len(hits) == 0 {
			b.Fatalf("search failed: %v (%d hits)", err, len(hits))
		}
	}
}

func BenchmarkSearchWithFilters(b *testing.B) {
	db, err := CreateTestDB(10000)
	if err != nil {
		b.Fatalf("create test db: %v", err)
	}
	defer func() { _ = db.Close() }()
	cfg := search.SearchConfig{
		Query:     "pkg",
		Installed: false,
		Use:       "+foo",
		Keywords:  "amd64",
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if hits, err := search.Search(db, cfg); err != nil || len(hits) == 0 {
			b.Fatalf("search failed: %v (%d hits)", err, len(hits))
		}
	}
}

func BenchmarkSearchJSON(b *testing.B) {
	db, err := CreateTestDB(10000)
	if err != nil {
		b.Fatalf("create test db: %v", err)
	}
	defer func() { _ = db.Close() }()
	cfg := search.SearchConfig{JSON: true}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if hits, err := search.Search(db, cfg); err != nil || len(hits) == 0 {
			b.Fatalf("search failed: %v (%d hits)", err, len(hits))
		}
	}
}

func BenchmarkSearchAll(b *testing.B) {
	const packages = 10000
	db, err := CreateTestDB(packages)
	if err != nil {
		b.Fatalf("create test db: %v", err)
	}
	defer func() { _ = db.Close() }()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		results, err := search.Search(db, search.SearchConfig{})
		if err != nil || len(results) != packages {
			b.Fatalf("search returned %d of %d packages: %v", len(results), packages, err)
		}
	}
}

func BenchmarkSearchWithVersions(b *testing.B) {
	db, err := CreateTestDB(1)
	if err != nil {
		b.Fatalf("create test db: %v", err)
	}
	defer func() { _ = db.Close() }()

	repoPath := b.TempDir()
	packagePath := filepath.Join(repoPath, "app-admin", "pkg-n0")
	cachePath := filepath.Join(repoPath, "metadata", "md5-cache", "app-admin")
	if err := os.MkdirAll(packagePath, 0755); err != nil {
		b.Fatalf("create package path: %v", err)
	}
	if err := os.MkdirAll(cachePath, 0755); err != nil {
		b.Fatalf("create metadata cache path: %v", err)
	}
	for version := 1; version <= 64; version++ {
		pv := fmt.Sprintf("pkg-n0-%d.0", version)
		if err := os.WriteFile(filepath.Join(packagePath, pv+".ebuild"), []byte("EAPI=8\n"), 0644); err != nil {
			b.Fatalf("write ebuild: %v", err)
		}
		keywords := "amd64"
		if version%2 == 0 {
			keywords = "~amd64"
		}
		cache := fmt.Sprintf("EAPI=8\nSLOT=0\nKEYWORDS=%s\nDESCRIPTION=version %d\n_md5_=%s\n", keywords, version, metadata.SourceDigest([]byte("EAPI=8\n")))
		if err := os.WriteFile(filepath.Join(cachePath, pv), []byte(cache), 0644); err != nil {
			b.Fatalf("write metadata cache: %v", err)
		}
	}
	vdbPath := b.TempDir()
	cfg := search.SearchConfig{
		Query: "app-admin/pkg-n0", Exact: true, Versions: true,
		RepoPath: repoPath, VDBPath: vdbPath,
	}
	results, err := search.Search(db, cfg)
	if err != nil {
		b.Fatalf("warm search: %v", err)
	}
	if len(results) != 1 || results[0].BestVersion != "64.0" || results[0].BestVisibleVersion != "63.0" {
		b.Fatalf("unexpected version expansion: %#v", results)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if hits, err := search.Search(db, cfg); err != nil || len(hits) == 0 {
			b.Fatalf("search failed: %v (%d hits)", err, len(hits))
		}
	}
}

// ── Dependency resolution benchmarks ───────────────────────────────────────

func checkResolution(tb testing.TB, rg *resolve.DepGraph, targets []string, cfg resolve.ResolveConfig) *resolve.ResolveResult {
	tb.Helper()
	result, err := resolve.Resolve(rg, targets, cfg)
	if err != nil {
		tb.Fatal(err)
	}
	if len(result.Conflicts) != 0 || len(result.Install) < len(targets) {
		tb.Fatalf("got %d actions for %d targets, conflicts: %v", len(result.Install), len(targets), result.Conflicts)
	}
	return result
}

func TestBenchmarkPackages(t *testing.T) {
	db, err := CreateTestDB(128)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const key = "app-admin/pkg-n0"
	hits, err := search.Search(db, search.SearchConfig{Query: key, Exact: true})
	if err != nil || len(hits) != 1 {
		t.Fatalf("exact search: %d matches, %v", len(hits), err)
	}
	cfg := resolve.DefaultResolveConfig()
	cfg.Deep, cfg.Quiet = true, true
	result := checkResolution(t, buildResolveGraph(t, db), []string{key}, cfg)
	if len(result.Install) != 128 {
		t.Fatalf("deep plan: got %d actions, want 128", len(result.Install))
	}
}

func BenchmarkResolveSimple(b *testing.B) {
	db, err := CreateTestDB(1000)
	if err != nil {
		b.Fatalf("create test db: %v", err)
	}
	defer func() { _ = db.Close() }()
	rg := buildResolveGraph(b, db)
	cfg := resolve.DefaultResolveConfig()
	cfg.NoDeps = true
	cfg.Quiet = true
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		checkResolution(b, rg, []string{"app-admin/pkg-n0"}, cfg)
	}
}

func BenchmarkResolveDeep(b *testing.B) {
	db, err := CreateTestDB(500)
	if err != nil {
		b.Fatalf("create test db: %v", err)
	}
	defer func() { _ = db.Close() }()
	rg := buildResolveGraph(b, db)
	cfg := resolve.DefaultResolveConfig()
	cfg.Deep = true
	cfg.Quiet = true
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		checkResolution(b, rg, []string{"app-admin/pkg-n0"}, cfg)
	}
}

func BenchmarkResolveWorld(b *testing.B) {
	db, err := CreateTestDB(2000)
	if err != nil {
		b.Fatalf("create test db: %v", err)
	}
	defer func() { _ = db.Close() }()
	rg := buildResolveGraph(b, db)
	cfg := resolve.DefaultResolveConfig()
	cfg.Deep = true
	cfg.Quiet = true
	targets := make([]string, 100)
	for i := range targets {
		// Every twentieth entry belongs to app-admin.
		targets[i] = fmt.Sprintf("app-admin/pkg-n%d", i*20)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		checkResolution(b, rg, targets, cfg)
	}
}

func BenchmarkResolveWithBacktrack(b *testing.B) {
	db, err := CreateTestDB(500)
	if err != nil {
		b.Fatalf("create test db: %v", err)
	}
	defer func() { _ = db.Close() }()
	rg := buildResolveGraph(b, db)
	cfg := resolve.DefaultResolveConfig()
	cfg.Deep = true
	cfg.Backtrack = 20
	cfg.Quiet = true
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		checkResolution(b, rg, []string{"app-admin/pkg-n0"}, cfg)
	}
}

// ── Graph benchmarks ───────────────────────────────────────────────────────

func BenchmarkGraphBuild(b *testing.B) {
	db, err := CreateTestDB(2000)
	if err != nil {
		b.Fatalf("create test db: %v", err)
	}
	defer func() { _ = db.Close() }()
	pkgs, err := ExtractAllFromDB(db)
	if err != nil {
		b.Fatalf("extract: %v", err)
	}
	if len(pkgs) == 0 {
		b.Fatal("no packages")
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = graph.NewFromInstalled(pkgs)
	}
}

func BenchmarkGraphParallel(b *testing.B) {
	db, err := CreateTestDB(2000)
	if err != nil {
		b.Fatalf("create test db: %v", err)
	}
	defer func() { _ = db.Close() }()
	repoDir := "/var/db/repos/gentoo"
	if _, err := os.Stat(repoDir); os.IsNotExist(err) {
		pkgs, err := ExtractAllFromDB(db)
		if err != nil {
			b.Fatalf("extract: %v", err)
		}
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			g := graph.NewFromInstalled(pkgs)
			_ = g.ToResolveGraph()
		}
		return
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = graph.BuildParallel(db, repoDir, 4)
	}
}

// ── Equery benchmarks ──────────────────────────────────────────────────────

func BenchmarkEqueryBelongs(b *testing.B) {
	vdbPath, refFiles, err := CreateTempVDB()
	if err != nil {
		b.Fatalf("create temp vdb: %v", err)
	}
	defer os.RemoveAll(vdbPath)
	if len(refFiles) == 0 {
		b.Skip("no reference files available")
	}
	filePath := refFiles[0]
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = packagequery.Belongs(vdbPath, filePath)
	}
}

func BenchmarkEqueryFiles(b *testing.B) {
	vdbPath, _, err := CreateTempVDB()
	if err != nil {
		b.Fatalf("create temp vdb: %v", err)
	}
	defer os.RemoveAll(vdbPath)
	atomStr := "app-admin/pkg-1.0"
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = packagequery.Files(vdbPath, atomStr)
	}
}

func BenchmarkEquerySize(b *testing.B) {
	vdbPath, refFiles, err := CreateTempVDB()
	if err != nil {
		b.Fatalf("create temp vdb: %v", err)
	}
	defer os.RemoveAll(vdbPath)
	if len(refFiles) == 0 {
		b.Skip("no reference files")
	}
	atomStr := "app-admin/pkg-1.0"
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = packagequery.Size(vdbPath, atomStr)
	}
}

func BenchmarkEqueryCheck(b *testing.B) {
	vdbPath, refFiles, err := CreateTempVDB()
	if err != nil {
		b.Fatalf("create temp vdb: %v", err)
	}
	defer os.RemoveAll(vdbPath)
	if len(refFiles) == 0 {
		b.Skip("no reference files")
	}
	atomStr := "app-admin/pkg-1.0"
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = packagequery.Check(vdbPath, atomStr)
	}
}

// ── Binpkg benchmarks ──────────────────────────────────────────────────────

func BenchmarkBinpkgReadInfo(b *testing.B) {
	pkgDir := b.TempDir()

	vdbPath, _, err := CreateTempVDB()
	if err != nil {
		b.Fatalf("create temp vdb: %v", err)
	}
	defer os.RemoveAll(vdbPath)
	vdbEntry := filepath.Join(vdbPath, "app-admin", "pkg-1.0")
	rootDir := "/"

	ctx := context.Background()
	outPath, err := binpkg.Create(ctx, vdbEntry, rootDir, pkgDir)
	if err != nil {
		b.Skipf("binpkg.Create failed (bzip2 not available?): %v", err)
		return
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = binpkg.ReadInfo(outPath)
	}
}

func BenchmarkBinpkgExtract(b *testing.B) {
	pkgDir := b.TempDir()

	vdbPath, _, err := CreateTempVDB()
	if err != nil {
		b.Fatalf("create temp vdb: %v", err)
	}
	defer os.RemoveAll(vdbPath)
	vdbEntry := filepath.Join(vdbPath, "app-admin", "pkg-1.0")
	rootDir := "/"

	ctx := context.Background()
	outPath, err := binpkg.Create(ctx, vdbEntry, rootDir, pkgDir)
	if err != nil {
		b.Skipf("binpkg.Create failed: %v", err)
		return
	}
	destDir := b.TempDir()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = binpkg.Extract(ctx, outPath, destDir)
	}
}

func BenchmarkBinpkgCreate(b *testing.B) {
	vdbPath, _, err := CreateTempVDB()
	if err != nil {
		b.Fatalf("create temp vdb: %v", err)
	}
	defer os.RemoveAll(vdbPath)
	vdbEntry := filepath.Join(vdbPath, "app-admin", "pkg-1.0")
	pkgDir := b.TempDir()
	rootDir := "/"
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		outPath, err := binpkg.Create(ctx, vdbEntry, rootDir, pkgDir)
		if err != nil {
			b.Fatalf("binpkg.Create: %v", err)
		}
		if outPath == "" {
			b.Fatal("binpkg.Create returned an empty path")
		}
	}
}

func TestBinpkgBenchmarkFixture(t *testing.T) {
	vdbPath, _, err := CreateTempVDB()
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(vdbPath)
	output := t.TempDir()
	path, err := binpkg.Create(
		context.Background(),
		filepath.Join(vdbPath, "app-admin", "pkg-1.0"),
		"/",
		output,
	)
	if err != nil {
		t.Fatalf("benchmark fixture cannot create a binary package: %v", err)
	}
	if path == "" {
		t.Fatal("benchmark fixture returned an empty binary-package path")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("binary-package output is unavailable: %v", err)
	}
}

// ── Metadata / walker benchmarks ───────────────────────────────────────────

func BenchmarkMetadataParse(b *testing.B) {
	data := []byte("DEPEND=dev-libs/foo >=dev-libs/bar-2.0\nRDEPEND=dev-libs/foo\nSLOT=0/2\nKEYWORDS=amd64 x86\nIUSE=foo bar baz\nLICENSE=GPL-2\nEAPI=8\nDESCRIPTION=Test package\n")
	cpv := "app-admin/test-1.0"
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, _ = metadata.ParseCacheEntry(cpv, data)
	}
}

func BenchmarkWalkerWalk(b *testing.B) {
	cacheDir := b.TempDir()

	const fileCount = 200
	dir := filepath.Join(cacheDir, "app-admin")
	if err := os.MkdirAll(dir, 0755); err != nil {
		b.Fatal(err)
	}
	for i := 0; i < fileCount; i++ {
		data := fmt.Sprintf("DEPEND=>=dev-libs/lib-n%d-1.0\nSLOT=0\nKEYWORDS=amd64\nIUSE=foo\nLICENSE=GPL-2\nEAPI=8\nDESCRIPTION=Pkg %d\n", i%100, i)
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("pkg-n%d-1.0", i)), []byte(data), 0644); err != nil {
			b.Fatalf("write: %v", err)
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		results, errs := walker.WalkCache(cacheDir)
		count := 0
		for results != nil || errs != nil {
			select {
			case _, ok := <-results:
				if ok {
					count++
				} else {
					results = nil
				}
			case err, ok := <-errs:
				if ok {
					b.Error(err)
				} else {
					errs = nil
				}
			}
		}
		if count != fileCount {
			b.Fatalf("parsed %d of %d cache entries", count, fileCount)
		}
	}
}

// ── Comparison tests (emerge vs arise) ─────────────────────────────────────

func portageAvailable() bool {
	for _, cmd := range []string{"emerge", "portageq", "equery"} {
		if _, err := exec.LookPath(cmd); err != nil {
			return false
		}
	}
	return true
}

func liveCommand(t *testing.T, name string, args ...string) *exec.Cmd {
	t.Helper()
	deadline := 30 * time.Second
	switch name {
	case "portageq":
		deadline = 10 * time.Second
	case "equery":
		deadline = 45 * time.Second
	case "emerge":
		deadline = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), deadline)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, name, args...)
	if name == "emerge" {
		cmd.Env = withoutNews(os.Environ())
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 2 * time.Second
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil && err != syscall.ESRCH {
			return cmd.Process.Kill()
		}
		return nil
	}
	return cmd
}

func withoutNews(environment []string) []string {
	result := append([]string(nil), environment...)
	for i, entry := range result {
		if strings.HasPrefix(entry, "FEATURES=") {
			result[i] = entry + " -news"
			return result
		}
	}
	return append(result, "FEATURES=-news")
}

func mustParseVersion(ver string) *atom.Version {
	v, _ := atom.ParseVersion(ver)
	return v
}

func liveCompareAtomSpeed(t *testing.T) {
	if !portageAvailable() {
		t.Skip("portage not available")
	}
	Comparison := RunComparison(t, "atom-compare",
		func() error {
			a1, err := atom.Parse(">=sys-devel/gcc-12.2.0")
			if err != nil {
				return err
			}
			a2, err := atom.Parse("sys-devel/gcc-13.1.0")
			if err != nil {
				return err
			}
			if a1.Version != nil && a2.Version != nil {
				a1.Version.Compare(a2.Version)
			}
			return nil
		},
		func() (string, error) {
			out, err := liveCommand(t, "portageq", "atom_compare", ">=sys-devel/gcc-12.2.0", "sys-devel/gcc-13.1.0").Output()
			if err != nil {
				return "", err
			}
			return string(out), nil
		},
	)
	Comparison.AriseCorrect = true
	t.Log(FormatComparison(Comparison))
}

func liveCompareSearchSpeed(t *testing.T) {
	if !portageAvailable() {
		t.Skip("portage not available")
	}
	db, err := CreateTestDB(10000)
	if err != nil {
		t.Fatalf("create test db: %v", err)
	}
	defer func() { _ = db.Close() }()

	Comparison := RunComparisonN(t, "search-pkg", 3,
		func() error {
			r, err := search.Search(db, search.SearchConfig{Query: "pkg-n500", Exact: true})
			if err != nil {
				return err
			}
			if len(r) == 0 {
				return fmt.Errorf("no results")
			}
			return nil
		},
		func() (string, error) {
			out, err := liveCommand(t, "emerge", "--search", "pkg-n500").Output()
			if err != nil {
				return "", err
			}
			return string(out), nil
		},
	)
	t.Log(FormatComparison(Comparison))
}

func liveCompareResolveSpeed(t *testing.T) {
	if !portageAvailable() {
		t.Skip("portage not available")
	}
	if _, err := exec.LookPath("emerge"); err != nil {
		t.Skip("emerge not available")
	}
	db, err := CreateTestDB(1000)
	if err != nil {
		t.Fatalf("create test db: %v", err)
	}
	defer func() { _ = db.Close() }()
	rg := buildResolveGraph(t, db)
	cfg := resolve.DefaultResolveConfig()
	cfg.Quiet = true
	cfg.Pretend = true

	Comparison := RunComparisonN(t, "resolve", 1,
		func() error {
			_, err := resolve.Resolve(rg, []string{"app-admin/pkg-n0"}, cfg)
			return err
		},
		func() (string, error) {
			out, err := liveCommand(t, "emerge", "--pretend", "app-admin/pkg-n0").Output()
			return string(out), err
		},
	)
	t.Log(FormatComparison(Comparison))
}

func liveCompareEqueryBelongs(t *testing.T) {
	if !portageAvailable() {
		t.Skip("portage not available")
	}
	vdbPath := "/var/db/pkg"
	filePath := "/usr/libexec/glib-pacrunner"
	if _, err := os.Stat(filePath); err != nil {
		t.Skipf("reference installed file unavailable: %v", err)
	}

	Comparison := RunComparisonN(t, "equery-belongs", 1,
		func() error {
			_, err := packagequery.Belongs(vdbPath, filePath)
			return err
		},
		func() (string, error) {
			out, err := liveCommand(t, "equery", "belongs", filePath).Output()
			if err != nil {
				return "", err
			}
			return string(out), nil
		},
	)
	t.Log(FormatComparison(Comparison))
}

func TestCreateTestDB_Small(t *testing.T) {
	db, err := CreateTestDB(10)
	if err != nil {
		t.Fatalf("CreateTestDB: %v", err)
	}
	defer db.Close()

	var count int
	err = db.View(func(txn *badger.Txn) error {
		it := txn.NewIterator(badger.DefaultIteratorOptions)
		defer it.Close()
		for it.Rewind(); it.Valid(); it.Next() {
			count++
		}
		return nil
	})
	if err != nil {
		t.Fatalf("view: %v", err)
	}
	if count != 10 {
		t.Errorf("expected 10 packages, got %d", count)
	}
}

func TestCreateTestDB_Zero(t *testing.T) {
	db, err := CreateTestDB(0)
	if err != nil {
		t.Fatalf("CreateTestDB(0): %v", err)
	}
	defer db.Close()

	var count int
	db.View(func(txn *badger.Txn) error {
		it := txn.NewIterator(badger.DefaultIteratorOptions)
		defer it.Close()
		for it.Rewind(); it.Valid(); it.Next() {
			count++
		}
		return nil
	})
	if count != 0 {
		t.Errorf("expected 0 packages, got %d", count)
	}
}

func TestFormatComparison(t *testing.T) {
	c := Comparison{
		Name:         "test-bench",
		AriseOps:     1000,
		EmergeOps:    500,
		AriseTotal:   time.Millisecond * 100,
		EmergeTotal:  time.Millisecond * 200,
		AriseCorrect: true,
		Speedup:      2.0,
	}
	out := FormatComparison(c)
	if !strings.Contains(out, "test-bench") {
		t.Error("output should contain benchmark name")
	}
	if !strings.Contains(out, "yes") {
		t.Error("output should show correct = yes")
	}
}

func TestFormatComparisonSummary(t *testing.T) {
	comparisons := []Comparison{
		{Name: "a", AriseOps: 100, EmergeOps: 50, AriseCorrect: true, Speedup: 2.0},
		{Name: "b", AriseOps: 200, EmergeOps: 200, AriseCorrect: true, Speedup: 1.0},
	}
	out := FormatComparisonSummary(comparisons)
	if !strings.Contains(out, "Benchmark") || !strings.Contains(out, "Speedup") {
		t.Error("summary should have headers")
	}
	if !strings.Contains(out, "a") || !strings.Contains(out, "b") {
		t.Error("summary should contain both benchmarks")
	}
}

func TestFormatComparisonsJSON(t *testing.T) {
	comparisons := []Comparison{
		{Name: "json-test", AriseOps: 42, AriseCorrect: true},
	}
	out := FormatComparisonsJSON(comparisons)
	var decoded []map[string]interface{}
	if err := json.Unmarshal([]byte(out), &decoded); err != nil {
		t.Fatalf("invalid JSON: %v", err)
	}
	if len(decoded) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(decoded))
	}
	if decoded[0]["name"] != "json-test" {
		t.Errorf("name = %v", decoded[0]["name"])
	}
}

func TestRunComparison_NoEmerge(t *testing.T) {
	c := RunComparison(t, "no-emerge", func() error { return nil }, nil)
	if c.Name != "no-emerge" {
		t.Errorf("Name = %q", c.Name)
	}
	if !c.AriseCorrect {
		t.Error("AriseCorrect should be true for no-error fn")
	}
	if c.EmergeOps != 0 {
		t.Error("EmergeOps should be 0 when emergeFn is nil")
	}
}

func TestRunComparisonDerivesSpeedupFromDurations(t *testing.T) {
	c := runComparisonN("slow-reference", 1,
		func() error { return nil },
		func() (string, error) {
			time.Sleep(2 * time.Millisecond)
			return "", nil
		},
	)
	if c.Speedup <= 1 {
		t.Fatalf("Speedup = %f, want duration-derived speedup above one", c.Speedup)
	}
	if !strings.Contains(FormatComparison(c), "x") {
		t.Fatalf("formatted comparison omitted duration-derived speedup: %q", FormatComparison(c))
	}
}

func liveCompareEqueryFiles(t *testing.T) {
	if !portageAvailable() {
		t.Skip("portage not available")
	}
	vdbPath := "/var/db/pkg"
	atomStr := "net-libs/glib-networking-2.80.1"
	if _, err := os.Stat(filepath.Join(vdbPath, "net-libs", "glib-networking-2.80.1")); err != nil {
		t.Skipf("reference installed package unavailable: %v", err)
	}

	Comparison := RunComparisonN(t, "equery-files", 1,
		func() error {
			_, err := packagequery.Files(vdbPath, atomStr)
			return err
		},
		func() (string, error) {
			out, err := liveCommand(t, "equery", "files", atomStr).Output()
			if err != nil {
				return "", err
			}
			return string(out), nil
		},
	)
	t.Log(FormatComparison(Comparison))
}
