package repositoryquery

import (
	"fmt"
	"testing"

	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/portage"
	"github.com/dgraph-io/badger/v4"
)

func queryTestDB(t *testing.T, records ...*metadata.PackageMetadata) *badger.DB {
	t.Helper()
	db, err := badger.Open(badger.DefaultOptions("").WithInMemory(true).WithLogger(nil))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	entries := make(chan *metadata.PackageMetadata, len(records))
	for _, record := range records {
		entries <- record
	}
	close(entries)
	if _, err := ingest.Ingest(db, entries); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestBestBinaryHonorsAtomPolicyAndBuildOrdering(t *testing.T) {
	index := &binpkg.PackagesIndex{Packages: []binpkg.PackageIndexEntry{
		{"CPV": "cat/pkg-1", "SLOT": "0", "repository": "gentoo", "KEYWORDS": "amd64", "BUILD_ID": "1"},
		{"CPV": "cat/pkg-2", "SLOT": "1", "repository": "gentoo", "KEYWORDS": "~amd64", "BUILD_ID": "1"},
		{"CPV": "cat/pkg-1", "SLOT": "0", "repository": "gentoo", "KEYWORDS": "amd64", "BUILD_ID": "2"},
	}}
	cfg := &portage.Config{MakeConf: map[string]string{"ARCH": "amd64"}}
	entry, err := BestBinary(index, cfg, "cat/pkg:0")
	if err != nil || entry["BUILD_ID"] != "2" {
		t.Fatalf("BestBinary = %#v, %v", entry, err)
	}
	entry, err = BestBinary(index, cfg, "cat/pkg:1")
	if err != nil || entry != nil {
		t.Fatalf("testing binary unexpectedly visible: %#v, %v", entry, err)
	}
}

func TestBestVisibleHonorsAtomKeywordsMasksAndGentooVersionOrder(t *testing.T) {
	db := queryTestDB(t,
		&metadata.PackageMetadata{Category: "cat", Package: "pkg", Version: "1.9", SLOT: "0", Repository: "gentoo", KEYWORDS: "amd64"},
		&metadata.PackageMetadata{Category: "cat", Package: "pkg", Version: "1.10", SLOT: "1", Repository: "gentoo", KEYWORDS: "~amd64"},
		&metadata.PackageMetadata{Category: "cat", Package: "pkg", Version: "2", SLOT: "0", Repository: "overlay", KEYWORDS: "amd64"},
	)
	cfg := &portage.Config{
		MakeConf:    map[string]string{"ARCH": "amd64"},
		PackageMask: []string{"=cat/pkg-2"},
	}
	best, err := BestVisible(db, cfg, "cat/pkg")
	if err != nil || best == nil || best.Version != "1.9" {
		t.Fatalf("BestVisible = %#v, %v", best, err)
	}
	best, err = BestVisible(db, cfg, "cat/pkg:1")
	if err != nil || best != nil {
		t.Fatalf("masked-keyword slot unexpectedly visible: %#v, %v", best, err)
	}
	cfg.ACCEPT_KEYWORDS = []string{"~amd64"}
	best, err = BestVisible(db, cfg, "cat/pkg:1")
	if err != nil || best == nil || best.Version != "1.10" {
		t.Fatalf("testing-keyword slot = %#v, %v", best, err)
	}
}

func TestBestMatchingInspectsExactInvisibleRevision(t *testing.T) {
	db := queryTestDB(t,
		&metadata.PackageMetadata{Category: "dev-python", Package: "sphinx", Version: "9.1.0", SLOT: "0", Repository: "gentoo", KEYWORDS: "amd64"},
		&metadata.PackageMetadata{Category: "dev-python", Package: "sphinx", Version: "9.1.0-r1", SLOT: "0", Repository: "gentoo", KEYWORDS: "~amd64"},
	)
	record, err := BestMatching(db, "=dev-python/sphinx-9.1.0-r1")
	if err != nil {
		t.Fatal(err)
	}
	if record == nil || record.Version != "9.1.0-r1" || record.KEYWORDS != "~amd64" {
		t.Fatalf("BestMatching exact testing revision = %#v", record)
	}
}

func TestBestMatchingRejectsAdversarialAtom(t *testing.T) {
	db := queryTestDB(t)
	if _, err := BestMatching(db, "../../etc/passwd"); err == nil {
		t.Fatal("path-like exact metadata atom accepted")
	}
}

func TestAllBestVisibleReturnsOneSortedRecordPerPackage(t *testing.T) {
	db := queryTestDB(t,
		&metadata.PackageMetadata{Category: "z", Package: "last", Version: "1", SLOT: "0", Repository: "gentoo", KEYWORDS: "amd64"},
		&metadata.PackageMetadata{Category: "a", Package: "first", Version: "1", SLOT: "0", Repository: "gentoo", KEYWORDS: "amd64"},
		&metadata.PackageMetadata{Category: "a", Package: "first", Version: "2", SLOT: "0", Repository: "gentoo", KEYWORDS: "amd64"},
	)
	cfg := &portage.Config{MakeConf: map[string]string{"ARCH": "amd64"}}
	records, err := AllBestVisible(db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 || records[0].CPV() != "a/first-2" || records[1].CPV() != "z/last-1" {
		t.Fatalf("AllBestVisible = %#v", records)
	}
}

func TestVisibleRejectsAdversarialAtom(t *testing.T) {
	db := queryTestDB(t)
	if _, err := Visible(db, nil, "../../etc/passwd"); err == nil {
		t.Fatal("path-like atom accepted")
	}
}

func TestBestVisibleMutationMaskAndVersionComparisonsAreNotInvertible(t *testing.T) {
	db := queryTestDB(t,
		&metadata.PackageMetadata{Category: "cat", Package: "pkg", Version: "9", SLOT: "0", Repository: "gentoo", KEYWORDS: "amd64"},
		&metadata.PackageMetadata{Category: "cat", Package: "pkg", Version: "10", SLOT: "0", Repository: "gentoo", KEYWORDS: "amd64"},
	)
	cfg := &portage.Config{MakeConf: map[string]string{"ARCH": "amd64"}, PackageMask: []string{"=cat/pkg-10"}}
	best, err := BestVisible(db, cfg, ">=cat/pkg-9")
	if err != nil || best == nil || best.Version != "9" {
		t.Fatalf("masked highest version selected or comparison inverted: %#v, %v", best, err)
	}
}

func TestBestBinaryNumericBuildID(t *testing.T) {
	index := &binpkg.PackagesIndex{Packages: []binpkg.PackageIndexEntry{
		{"CPV": "cat/pkg-1", "BUILD_ID": "10"}, {"CPV": "cat/pkg-1", "BUILD_ID": "9"},
	}}
	entry, err := BestBinary(index, nil, "cat/pkg")
	if err != nil || entry["BUILD_ID"] != "10" {
		t.Fatalf("best=%v err=%v", entry, err)
	}
}

func TestQueriesRespectUseConstraints(t *testing.T) {
	index := &binpkg.PackagesIndex{Packages: []binpkg.PackageIndexEntry{
		{"CPV": "cat/lib-1", "USE": "ssl -test", "BUILD_ID": "1"},
		{"CPV": "cat/lib-1", "IUSE_EFFECTIVE": "ssl test", "USE": "test", "BUILD_ID": "2"},
		{"CPV": "cat/lib-2", "IUSE": "other", "BUILD_ID": "3"},
		{"CPV": "cat/lib-extra-9", "USE": "ssl", "BUILD_ID": "4"},
	}}
	for query, want := range map[string]string{
		"cat/lib[ssl,-test]": "1", "cat/lib[-ssl]": "2", "cat/lib[ssl(+)]": "3",
		"cat/lib[absent]": "", "cat/lib[-absent]": "", "cat/lib[ssl,test]": "",
	} {
		got, err := BestBinary(index, nil, query)
		if err != nil || got["BUILD_ID"] != want {
			t.Errorf("%s: got %v, %v, want build %q", query, got, err, want)
		}
	}
	db := queryTestDB(t,
		&metadata.PackageMetadata{Category: "cat", Package: "lib", Version: "1", SLOT: "0", IUSE: "+ssl test", KEYWORDS: "amd64"},
		&metadata.PackageMetadata{Category: "cat", Package: "lib", Version: "2", SLOT: "0", IUSE: "ssl test", KEYWORDS: "amd64"},
		&metadata.PackageMetadata{Category: "cat", Package: "lib", Version: "3", SLOT: "0", IUSE: "other", KEYWORDS: "amd64"},
	)
	cfg := &portage.Config{MakeConf: map[string]string{"ARCH": "amd64"}, USE: []string{"test", "other"}, UseStableMask: []string{"test"}}
	for query, want := range map[string]string{"cat/lib[ssl,-test]": "1", "cat/lib[-ssl]": "2", "cat/lib[other]": "3", "cat/lib[test]": ""} {
		got, err := BestVisible(db, cfg, query)
		if err != nil || want == "" && got != nil || want != "" && (got == nil || got.Version != want) {
			t.Errorf("%s: got %v, %v, want %q", query, got, err, want)
		}
	}
}

func BenchmarkBestBinaryIndex(b *testing.B) {
	index := &binpkg.PackagesIndex{}
	for i := range 10000 {
		index.Packages = append(index.Packages, binpkg.PackageIndexEntry{"CPV": fmt.Sprintf("cat/other%d-1", i)})
	}
	index.Packages = append(index.Packages, binpkg.PackageIndexEntry{"CPV": "cat/demo-1", "SLOT": "0"})
	b.ReportAllocs()
	for b.Loop() {
		entry, err := BestBinary(index, nil, "cat/demo:0")
		if err != nil || entry["CPV"] != "cat/demo-1" {
			b.Fatalf("%v %v", entry, err)
		}
	}
}

func TestPMSVisibleImplicitFlags(t *testing.T) {
	db := queryTestDB(t, &metadata.PackageMetadata{Category: "cat", Package: "pkg", Version: "1", SLOT: "0", Repository: "gentoo", KEYWORDS: "amd64", IUSE: "ssl"})
	cfg := &portage.Config{MakeConf: map[string]string{"ARCH": "amd64", "USE_EXPAND_UNPREFIXED": "ARCH", "IUSE_IMPLICIT": "prefix", "USE_EXPAND_VALUES_CPU": "a b", "USE_EXPAND_VALUES_ARCH": "amd64 arm64"}, UseExpand: []string{"CPU"}, UseExpandImplicit: []string{"CPU", "ARCH"}, USE: []string{"cpu_a", "prefix", "cpu_unknown"}}
	for query, want := range map[string]bool{"cat/pkg[-cpu_b]": true, "cat/pkg[cpu_unknown]": false, "cat/pkg[-arm64]": true, "cat/pkg[prefix]": true} {
		result, err := BestVisible(db, cfg, query)
		if err != nil || (result != nil) != want {
			t.Errorf("%s=%v %v", query, result, err)
		}
	}
}

func TestPMSUnknownRepositoryEAPI(t *testing.T) {
	var records []*metadata.PackageMetadata
	var index binpkg.PackagesIndex
	for i, level := range []string{"8", "09", "10", "future", "9"} {
		v := string(rune('1' + i))
		records = append(records, &metadata.PackageMetadata{Category: "cat", Package: "pkg", Version: v, EAPI: level, KEYWORDS: "amd64", EAPIBanned: level == "9"})
		if level != "9" {
			index.Packages = append(index.Packages, binpkg.PackageIndexEntry{"CPV": "cat/pkg-" + v, "EAPI": level, "KEYWORDS": "amd64"})
		}
	}
	db := queryTestDB(t, records...)
	cfg := &portage.Config{MakeConf: map[string]string{"ARCH": "amd64"}}
	if result, err := Visible(db, cfg, "cat/pkg"); err != nil || len(result) != 1 || result[0].Version != "1" {
		t.Errorf("visible %v: %v", result, err)
	}
	if result, err := AllBestVisible(db, cfg); err != nil || len(result) != 1 || result[0].Version != "1" {
		t.Errorf("bulk %v: %v", result, err)
	}
	if result, err := BestBinary(&index, cfg, "cat/pkg"); err != nil || result["CPV"] != "cat/pkg-1" {
		t.Errorf("binary %v: %v", result, err)
	}
	if result, err := BestMatching(db, "=cat/pkg-4"); err != nil || result == nil || result.EAPI != "future" {
		t.Errorf("missing raw evidence: %v %v", result, err)
	}
}

func TestPMSLegacyBinaryMetadata(t *testing.T) {
	index := &binpkg.PackagesIndex{Packages: []binpkg.PackageIndexEntry{
		{"CPV": "cat/pkg-1", "EAPI": "0"}, {"CPV": "cat/pkg-2", "EAPI": "09"},
	}}
	if raw, err := BestBinaryMetadata(index, nil, "cat/pkg"); err != nil || raw["CPV"] != "cat/pkg-1" {
		t.Fatalf("unsupported or missing legacy metadata: %v %v", raw, err)
	}
	if candidate, err := BestBinary(index, nil, "cat/pkg"); err != nil || candidate != nil {
		t.Fatalf("legacy binary offered for installation: %v %v", candidate, err)
	}
}

func TestPMSBinaryVersionComponents(t *testing.T) {
	idx := &binpkg.PackagesIndex{Packages: []binpkg.PackageIndexEntry{{"CPV": "cat/tool-1.2-r3", "SLOT": "1", "EAPI": "8"}}}
	for q, want := range map[string]bool{"~cat/tool-01.2:1/1": true, "=cat/tool-01.2*": true, "=cat/tool-1.20*": false, "cat/tool:1/2": false} {
		if got, err := BestBinary(idx, nil, q); err != nil || (got != nil) != want {
			t.Errorf("%s: got %v %v, want %v", q, got, err, want)
		}
	}
}

func TestPMSSourceVersionComponents(t *testing.T) {
	db := queryTestDB(t, &metadata.PackageMetadata{Category: "cat", Package: "tool", Version: "1.2-r3", EAPI: "9", SLOT: "1", Repository: "gentoo"})
	for q, want := range map[string]bool{"~cat/tool-01.2:1/1": true, "=cat/tool-01.2*": true, "=cat/tool-1.20*": false, "cat/tool:1/2": false} {
		if got, err := BestMatching(db, q); err != nil || (got != nil) != want {
			t.Errorf("%s: got %v %v, want %v", q, got, err, want)
		}
	}
}

func TestPMSDiagnosticIdentity(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			db := queryTestDB(t, &metadata.PackageMetadata{Category: "cat", Package: "pkg", Version: "1", Repository: "repo", EAPI: api},
				&metadata.PackageMetadata{Category: "cat", Package: "pkg", Version: "2", Repository: "repo", EAPI: "next", IUSE: "bad", DEPEND: "cat/poison", SLOT: "5", KEYWORDS: "amd64"})
			id, err := BestMatching(db, "=cat/pkg-2::repo")
			if err != nil || id == nil || id.EAPI != "next" || id.CPV() != "cat/pkg-2" || id.Repository != "repo" || id.DEPEND != "" || id.IUSE != "" || id.SLOT != "" || id.KEYWORDS != "" {
				t.Errorf("diagnostic identity: %+v %v", id, err)
			}
			for _, query := range []string{">cat/pkg-1", "=cat/pkg-2:5", "=cat/pkg-2[-bad]", "=cat/pkg-2::other", "=cat/pkg-2-r0", "~cat/pkg-2", "=cat/pkg-2*"} {
				if m, err := BestMatching(db, query); err != nil || m != nil {
					t.Errorf("%s: %+v %v", query, m, err)
				}
			}
		})
	}
}
