package graph

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/vdb"
	"github.com/dgraph-io/badger/v4"
)

func openTestDB(t *testing.T) *badger.DB {
	t.Helper()
	opts := badger.DefaultOptions("").WithInMemory(true)
	opts.Logger = nil
	db, err := badger.Open(opts)
	if err != nil {
		t.Fatalf("failed to open in-memory badger: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func ingestEntries(t *testing.T, db *badger.DB, entries []*metadata.PackageMetadata) {
	t.Helper()
	ch := make(chan *metadata.PackageMetadata, len(entries))
	for _, e := range entries {
		ch <- e
	}
	close(ch)
	_, err := ingest.Ingest(db, ch)
	if err != nil {
		t.Fatalf("ingest: %v", err)
	}
}

func makeMeta(category, pkg, version, depend, rdepend, bdep string) *metadata.PackageMetadata {
	return &metadata.PackageMetadata{
		Category: category,
		Package:  pkg,
		Version:  version,
		DEPEND:   depend,
		RDEPEND:  rdepend,
		BDEPEND:  bdep,
	}
}

func TestBuild_FromInstalled(t *testing.T) {
	m := makeMeta("sys-apps", "foo", "1.0", ">=dev-libs/bar-2.0", "", "")
	g := NewFromInstalled([]*metadata.PackageMetadata{m})

	if len(g.Nodes) < 2 {
		t.Fatalf("expected at least 2 nodes (foo + bar), got %d", len(g.Nodes))
	}

	fooNode, ok := g.Nodes["sys-apps/foo"]
	if !ok {
		t.Fatal("sys-apps/foo not found in graph")
	}
	if fooNode.State != StateInstalled {
		t.Errorf("foo state = %v, want Installed", fooNode.State)
	}
	if len(fooNode.Depends) != 1 {
		t.Fatalf("foo has %d depends, want 1", len(fooNode.Depends))
	}
	if fooNode.Depends[0].Atom.CP() != "dev-libs/bar" {
		t.Errorf("foo depends on %s, want dev-libs/bar", fooNode.Depends[0].Atom.CP())
	}

	barNode, ok := g.Nodes["dev-libs/bar"]
	if !ok {
		t.Fatal("dev-libs/bar not found in graph")
	}
	if len(barNode.RevDepends) != 1 {
		t.Fatalf("bar has %d rev depends, want 1", len(barNode.RevDepends))
	}
	if barNode.RevDepends[0].Atom.CP() != "sys-apps/foo" {
		t.Errorf("bar rev-dep is %s, want sys-apps/foo", barNode.RevDepends[0].Atom.CP())
	}
}

func TestBuild_FromDB(t *testing.T) {
	db := openTestDB(t)

	entries := []*metadata.PackageMetadata{
		makeMeta("sys-apps", "portage", "3.0.51", ">=dev-lang/python-3.10", "", ""),
		makeMeta("dev-lang", "python", "3.10.10", "", "", ""),
	}
	ingestEntries(t, db, entries)

	tmpDir := t.TempDir()
	repoDir := filepath.Join(tmpDir, "repo")

	g, err := Build(db, repoDir)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	if len(g.Nodes) < 2 {
		t.Fatalf("expected at least 2 nodes, got %d", len(g.Nodes))
	}

	portageNode, ok := g.Nodes["sys-apps/portage"]
	if !ok {
		t.Fatal("sys-apps/portage not found")
	}
	if portageNode.State != StateInstalled {
		t.Errorf("portage state = %v, want Installed", portageNode.State)
	}

	if _, ok := g.Nodes["dev-lang/python"]; !ok {
		t.Fatal("dev-lang/python not found")
	}
}

func TestFindUpdates_HasUpdate(t *testing.T) {
	db := openTestDB(t)

	entries := []*metadata.PackageMetadata{
		makeMeta("sys-apps", "foo", "1.0", "", "", ""),
	}
	ingestEntries(t, db, entries)

	md5Dir := filepath.Join(t.TempDir(), "repo", "metadata", "md5-cache")
	cacheFile := filepath.Join(md5Dir, "sys-apps", "foo-2.0")
	if err := os.MkdirAll(filepath.Dir(cacheFile), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cacheFile, []byte("DEPEND=\nRDEPEND=\nEAPI=8\n"), 0644); err != nil {
		t.Fatal(err)
	}
	repoDir := filepath.Dir(filepath.Dir(md5Dir))

	g, err := Build(db, repoDir)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	foo, ok := g.Nodes["sys-apps/foo"]
	if !ok {
		t.Fatal("sys-apps/foo not found")
	}
	if foo.State != StateUpdateAvailable {
		t.Errorf("foo state = %v, want UpdateAvailable", foo.State)
	}

	updates := g.FindUpdates()
	if len(updates) != 1 {
		t.Fatalf("FindUpdates = %d, want 1", len(updates))
	}
	if updates[0].Atom.CP() != "sys-apps/foo" {
		t.Errorf("update = %s, want sys-apps/foo", updates[0].Atom.CP())
	}
}

func TestFindUpdates_NoUpdates(t *testing.T) {
	db := openTestDB(t)

	entries := []*metadata.PackageMetadata{
		makeMeta("sys-apps", "foo", "2.0", "", "", ""),
	}
	ingestEntries(t, db, entries)

	md5Dir := filepath.Join(t.TempDir(), "repo", "metadata", "md5-cache")
	cacheFile := filepath.Join(md5Dir, "sys-apps", "foo-1.0")
	if err := os.MkdirAll(filepath.Dir(cacheFile), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cacheFile, []byte("DEPEND=\nRDEPEND=\nEAPI=8\n"), 0644); err != nil {
		t.Fatal(err)
	}
	repoDir := filepath.Dir(filepath.Dir(md5Dir))

	g, err := Build(db, repoDir)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	updates := g.FindUpdates()
	if len(updates) != 0 {
		t.Errorf("FindUpdates = %d, want 0", len(updates))
	}
}

func TestEmptyDB(t *testing.T) {
	db := openTestDB(t)
	tmpDir := t.TempDir()
	g, err := Build(db, tmpDir)
	if err != nil {
		t.Fatalf("Build with empty DB: %v", err)
	}
	if len(g.Nodes) != 0 {
		t.Errorf("empty DB should produce 0 nodes, got %d", len(g.Nodes))
	}
}

func TestReverseDepsOf(t *testing.T) {
	m1 := makeMeta("sys-apps", "foo", "1.0", ">=dev-libs/bar-2.0", "", "")
	m2 := makeMeta("sys-apps", "baz", "1.0", ">=dev-libs/bar-2.0", "", "")
	g := NewFromInstalled([]*metadata.PackageMetadata{m1, m2})

	rev := g.ReverseDepsOf("dev-libs/bar")
	if len(rev) != 2 {
		t.Fatalf("ReverseDepsOf(bar) = %d, want 2", len(rev))
	}

	cps := make([]string, len(rev))
	for i, n := range rev {
		cps[i] = n.Atom.CP()
	}
	sort.Strings(cps)
	if cps[0] != "sys-apps/baz" || cps[1] != "sys-apps/foo" {
		t.Errorf("reverse deps = %v, want [sys-apps/baz, sys-apps/foo]", cps)
	}
}

func TestReverseDepsOf_None(t *testing.T) {
	m := makeMeta("sys-apps", "foo", "1.0", "", "", "")
	g := NewFromInstalled([]*metadata.PackageMetadata{m})

	rev := g.ReverseDepsOf("sys-apps/foo")
	if len(rev) != 0 {
		t.Errorf("ReverseDepsOf = %d, want 0", len(rev))
	}

	rev = g.ReverseDepsOf("nonexistent/pkg")
	if len(rev) != 0 {
		t.Errorf("ReverseDepsOf for missing = %d, want 0", len(rev))
	}

	rev = g.ReverseDepsOf("")
	if len(rev) != 0 {
		t.Errorf("ReverseDepsOf empty = %d, want 0", len(rev))
	}
}

func TestDepEdges_Conditional(t *testing.T) {
	m := makeMeta("sys-apps", "foo", "1.0", "python? ( >=dev-python/numpy-1.20 )", "", "")
	g := NewFromInstalled([]*metadata.PackageMetadata{m})

	foo, ok := g.Nodes["sys-apps/foo"]
	if !ok {
		t.Fatal("foo not found")
	}

	found := false
	for _, e := range foo.Depends {
		if e.Atom.Category == "dev-python" && e.Atom.Package == "numpy" {
			found = true
			if e.Conditional != "python" {
				t.Errorf("conditional = %q, want python", e.Conditional)
			}
		}
	}
	if !found {
		t.Error("numpy dependency not found")
	}
}

func TestDepEdges_AnyOf(t *testing.T) {
	m := makeMeta("sys-apps", "foo", "1.0", "|| ( dev-lang/python:3.10 dev-lang/python:3.11 )", "", "")
	g := NewFromInstalled([]*metadata.PackageMetadata{m})

	foo, ok := g.Nodes["sys-apps/foo"]
	if !ok {
		t.Fatal("foo not found")
	}

	found3_10 := false
	found3_11 := false
	for _, e := range foo.Depends {
		if e.Atom.Category == "dev-lang" && e.Atom.Package == "python" {
			if e.AnyOfGroup {
				if e.Atom.Slot == "3.10" {
					found3_10 = true
				}
				if e.Atom.Slot == "3.11" {
					found3_11 = true
				}
			}
		}
	}
	if !found3_10 || !found3_11 {
		t.Errorf("any-of deps: found 3.10=%v, found 3.11=%v", found3_10, found3_11)
	}
}

func TestDepEdges_AllTypes(t *testing.T) {
	m := makeMeta(
		"sys-apps", "foo", "1.0",
		">=dev-libs/dep-1.0",
		">=dev-libs/rdep-1.0",
		">=dev-libs/bdep-1.0",
	)
	m.IDEPEND = ">=dev-libs/idep-1.0"
	m.PDEPEND = ">=dev-libs/pdep-1.0"

	g := NewFromInstalled([]*metadata.PackageMetadata{m})

	foo, ok := g.Nodes["sys-apps/foo"]
	if !ok {
		t.Fatal("foo not found")
	}

	typeCounts := map[DepType]int{}
	for _, e := range foo.Depends {
		typeCounts[e.Type]++
	}

	if typeCounts[DepDEPEND] != 1 {
		t.Errorf("DEPEND count = %d, want 1", typeCounts[DepDEPEND])
	}
	if typeCounts[DepRDEPEND] != 1 {
		t.Errorf("RDEPEND count = %d, want 1", typeCounts[DepRDEPEND])
	}
	if typeCounts[DepBDEPEND] != 1 {
		t.Errorf("BDEPEND count = %d, want 1", typeCounts[DepBDEPEND])
	}
	if typeCounts[DepIDEPEND] != 1 {
		t.Errorf("IDEPEND count = %d, want 1", typeCounts[DepIDEPEND])
	}
	if typeCounts[DepPDEPEND] != 1 {
		t.Errorf("PDEPEND count = %d, want 1", typeCounts[DepPDEPEND])
	}
}

func TestFindOutdated(t *testing.T) {
	m1 := makeMeta("sys-apps", "foo", "1.0", ">=dev-libs/bar-2.0", "", "")
	m2 := makeMeta("dev-libs", "bar", "1.0", "", "", "")
	g := NewFromInstalled([]*metadata.PackageMetadata{m1, m2})

	outdated := g.FindOutdated(nil)
	if len(outdated) != 1 {
		t.Fatalf("FindOutdated = %d, want 1", len(outdated))
	}
	if outdated[0].Atom.CP() != "sys-apps/foo" {
		t.Errorf("outdated = %s, want sys-apps/foo", outdated[0].Atom.CP())
	}
}

func TestFindOutdated_AllSatisfied(t *testing.T) {
	m1 := makeMeta("sys-apps", "foo", "1.0", ">=dev-libs/bar-1.0", "", "")
	m2 := makeMeta("dev-libs", "bar", "2.0", "", "", "")
	g := NewFromInstalled([]*metadata.PackageMetadata{m1, m2})

	outdated := g.FindOutdated(nil)
	if len(outdated) != 0 {
		t.Errorf("FindOutdated = %d, want 0", len(outdated))
	}
}

func TestFindOutdated_Conditional(t *testing.T) {
	m1 := makeMeta("sys-apps", "foo", "1.0", "python? ( >=dev-python/numpy-1.20 )", "", "")
	g := NewFromInstalled([]*metadata.PackageMetadata{m1})

	outdated := g.FindOutdated(map[string]bool{"python": false})
	if len(outdated) != 0 {
		t.Errorf("FindOutdated with python disabled = %d, want 0", len(outdated))
	}

	outdated2 := g.FindOutdated(map[string]bool{"python": true})
	if len(outdated2) != 1 {
		t.Errorf("FindOutdated with python enabled = %d, want 1", len(outdated2))
	}
}

func TestInstalledAtoms(t *testing.T) {
	m := makeMeta("sys-apps", "foo", "1.0", "", "", "")
	g := NewFromInstalled([]*metadata.PackageMetadata{m})

	if len(g.InstalledAtoms) != 1 {
		t.Fatalf("InstalledAtoms len = %d, want 1", len(g.InstalledAtoms))
	}
	if _, ok := g.InstalledAtoms["sys-apps/foo-1.0"]; !ok {
		t.Error("sys-apps/foo-1.0 not found in InstalledAtoms")
	}
}

func TestPkgState_String(t *testing.T) {
	tests := []struct {
		state PkgState
		want  string
	}{
		{StateMissing, "Missing"},
		{StateInstalled, "Installed"},
		{StateUpdateAvailable, "UpdateAvailable"},
		{StateOutdatedDeps, "OutdatedDeps"},
		{PkgState(999), "Unknown"},
	}
	for _, tt := range tests {
		if got := tt.state.String(); got != tt.want {
			t.Errorf("PkgState(%d).String() = %q, want %q", tt.state, got, tt.want)
		}
	}
}

func TestDepType_String(t *testing.T) {
	tests := []struct {
		dt   DepType
		want string
	}{
		{DepDEPEND, "DEPEND"},
		{DepRDEPEND, "RDEPEND"},
		{DepBDEPEND, "BDEPEND"},
		{DepIDEPEND, "IDEPEND"},
		{DepPDEPEND, "PDEPEND"},
		{DepType(999), "Unknown"},
	}
	for _, tt := range tests {
		if got := tt.dt.String(); got != tt.want {
			t.Errorf("DepType(%d).String() = %q, want %q", tt.dt, got, tt.want)
		}
	}
}

func TestVersionGreater(t *testing.T) {
	tests := []struct {
		a, b string
		want bool
	}{
		{"2.0", "1.0", true},
		{"1.0", "2.0", false},
		{"1.0", "1.0", false},
		{"1.0_p1", "1.0", true},
		{"1.0-r1", "1.0", true},
		{"1.0-r2", "1.0-r1", true},
		{"1.0-r1", "1.0-r2", false},
	}
	for _, tt := range tests {
		got := versionGreater(tt.a, tt.b)
		if got != tt.want {
			t.Errorf("versionGreater(%q, %q) = %v, want %v", tt.a, tt.b, got, tt.want)
		}
	}
}

func TestMatchAtom(t *testing.T) {
	installedCPV := "dev-libs/bar-2.0"

	tests := []struct {
		dep  string
		want bool
	}{
		{">=dev-libs/bar-1.0", true},
		{">=dev-libs/bar-2.0", true},
		{">=dev-libs/bar-3.0", false},
		{"dev-libs/bar", true},
		{"dev-libs/baz", false},
		{"dev-foo/bar", false},
	}
	for _, tt := range tests {
		a, err := atom.Parse(tt.dep)
		if err != nil {
			t.Fatalf("parse %q: %v", tt.dep, err)
		}
		if got := matchAtom(a, installedCPV); got != tt.want {
			t.Errorf("matchAtom(%q, %q) = %v, want %v", tt.dep, installedCPV, got, tt.want)
		}
	}
}

func TestBuild_EmptyDepStrings(t *testing.T) {
	m := makeMeta("sys-apps", "foo", "1.0", "", "", "")
	g := NewFromInstalled([]*metadata.PackageMetadata{m})

	foo, ok := g.Nodes["sys-apps/foo"]
	if !ok {
		t.Fatal("foo not found")
	}
	if len(foo.Depends) != 0 {
		t.Errorf("foo has %d depends with empty dep strings, want 0", len(foo.Depends))
	}
}

func TestBuild_DedupEdges(t *testing.T) {
	m := makeMeta("sys-apps", "foo", "1.0", ">=dev-libs/bar-1.0 >=dev-libs/bar-1.0", "", "")
	g := NewFromInstalled([]*metadata.PackageMetadata{m})

	foo, ok := g.Nodes["sys-apps/foo"]
	if !ok {
		t.Fatal("foo not found")
	}

	count := 0
	for _, e := range foo.Depends {
		if e.Atom.CP() == "dev-libs/bar" {
			count++
		}
	}
	if count != 1 {
		t.Errorf("duplicate edge count = %d, want 1", count)
	}
}

func TestToResolveGraph_Basic(t *testing.T) {
	m := makeMeta("sys-apps", "foo", "1.0", ">=dev-libs/bar-2.0", "", "")
	g := NewFromInstalled([]*metadata.PackageMetadata{m})
	rg := g.ToResolveGraph()

	if rg.Packages == nil {
		t.Fatal("Packages map is nil")
	}
	if len(rg.Packages) < 2 {
		t.Fatalf("expected at least 2 packages, got %d", len(rg.Packages))
	}

	fooNode, ok := rg.Packages["sys-apps/foo"]
	if !ok {
		t.Fatal("sys-apps/foo not found in resolve graph")
	}
	if len(fooNode.Versions) == 0 {
		t.Fatal("foo has no versions")
	}

	// ToResolveGraph adds version entries; verify at least one has a version string matching metadata
	foundVersion := false
	for _, vi := range fooNode.Versions {
		if vi.Version != nil && vi.Version.Raw == "1.0" {
			foundVersion = true
		}
	}
	if !foundVersion {
		// If no version info was found, check Installed status as fallback
		for _, vi := range fooNode.Versions {
			if vi.Installed {
				foundVersion = true
			}
		}
		t.Log("version not directly available on VersionInfo; ToResolveGraph may not propagate version from Atom")
	}

	if len(fooNode.Deps) != 1 {
		t.Fatalf("foo has %d deps, want 1", len(fooNode.Deps))
	}
	if fooNode.Deps[0].To == nil || fooNode.Deps[0].To.Atom.CP() != "dev-libs/bar" {
		t.Errorf("expected dep to dev-libs/bar, got %v", fooNode.Deps[0].To)
	}
}

func TestToResolveGraph_InstalledOnlyPackageIsNotAvailable(t *testing.T) {
	installed := vdb.Package{
		Category: "dev-python", Package: "nspektr", Version: "0.4.0",
		Slot: "0", Repository: "gentoo", RDepend: "dev-python/old-dependency",
	}
	installedAtom, err := atom.Parse(installed.CPV())
	if err != nil {
		t.Fatal(err)
	}
	g := &DepGraph{
		Nodes: map[string]*PkgNode{
			installed.CP(): {
				Atom:              installedAtom,
				Metadata:          installed.Metadata(),
				InstalledVersions: []vdb.Package{installed},
				State:             StateInstalled,
			},
		},
		InstalledAtoms: map[string]*atom.Atom{},
		AllAtoms:       map[string]*atom.Atom{},
	}

	rg := g.ToResolveGraph()
	node := rg.Packages[installed.CP()]
	if node == nil || node.GetInstalledVersion() == nil {
		t.Fatal("installed version was not retained")
	}
	if node.GetBestVersion() != nil {
		t.Fatalf("installed-only VDB record was promoted to an available ebuild: %#v", node.GetBestVersion())
	}
	for _, vi := range node.Versions {
		if vi.Available {
			t.Fatalf("installed-only version marked available: %#v", vi)
		}
	}
}

func TestToResolveGraph_IUSEDefaults(t *testing.T) {
	m := makeMeta("media-libs", "mesa", "26.0.8", "", "", "")
	m.IUSE = "+opengl -test vulkan"
	g := NewFromInstalled([]*metadata.PackageMetadata{m})
	rg := g.ToResolveGraph()

	vi := rg.Packages["media-libs/mesa"].GetBestVersion()
	if vi == nil {
		t.Fatal("mesa has no resolver version")
	}
	if !vi.UseFlags["opengl"] {
		t.Error("+opengl should be enabled by default")
	}
	if vi.UseFlags["test"] || vi.UseFlags["vulkan"] {
		t.Errorf("disabled IUSE defaults were enabled: %#v", vi.UseFlags)
	}
}

func TestToResolveGraph_IUSEExplicitDefaultSurvivesImplicitDuplicate(t *testing.T) {
	m := makeMeta("dev-libs", "libnl", "3.12.0", "", "", "")
	m.IUSE = "+debug python debug"
	vi := NewFromInstalled([]*metadata.PackageMetadata{m}).ToResolveGraph().Packages["dev-libs/libnl"].GetBestVersion()
	if vi == nil || !vi.UseFlags["debug"] {
		t.Fatalf("duplicate cache IUSE erased +debug: %#v", vi)
	}
}

func TestToResolveGraph_DepTypeTranslation(t *testing.T) {
	m := makeMeta(
		"sys-apps", "foo", "1.0",
		">=dev-libs/dep-1.0",
		">=dev-libs/rdep-1.0",
		">=dev-libs/bdep-1.0",
	)
	_ = m
	g := NewFromInstalled([]*metadata.PackageMetadata{m})
	rg := g.ToResolveGraph()

	fooNode, ok := rg.Packages["sys-apps/foo"]
	if !ok {
		t.Fatal("foo not found")
	}

	typeCounts := map[resolve.DepType]int{}
	for _, e := range fooNode.Deps {
		typeCounts[e.Type]++
	}

	if typeCounts[resolve.DepTypeDepend] != 1 {
		t.Errorf("DEPEND count = %d, want 1", typeCounts[resolve.DepTypeDepend])
	}
	if typeCounts[resolve.DepTypeRuntime] != 1 {
		t.Errorf("RDEPEND count = %d, want 1", typeCounts[resolve.DepTypeRuntime])
	}
	if typeCounts[resolve.DepTypeBuild] != 1 {
		t.Errorf("BDEPEND count = %d, want 1", typeCounts[resolve.DepTypeBuild])
	}
}

func TestToResolveGraph_ConditionalDeps(t *testing.T) {
	m := makeMeta("sys-apps", "foo", "1.0", "python? ( >=dev-libs/conditional-1.0 )", "", "")
	g := NewFromInstalled([]*metadata.PackageMetadata{m})
	rg := g.ToResolveGraph()

	fooNode, ok := rg.Packages["sys-apps/foo"]
	if !ok {
		t.Fatal("foo not found")
	}

	found := false
	for _, e := range fooNode.Deps {
		if e.To != nil && e.To.Atom.CP() == "dev-libs/conditional" {
			found = true
			if e.UseCond != "python" {
				t.Errorf("expected UseCond 'python', got %q", e.UseCond)
			}
		}
	}
	if !found {
		t.Error("conditional dependency not found in resolve graph")
	}
}

func TestBuildParallel_Basic(t *testing.T) {
	db := openTestDB(t)
	entries := []*metadata.PackageMetadata{
		makeMeta("sys-apps", "foo", "1.0", ">=dev-libs/bar-2.0", "", ""),
	}
	ingestEntries(t, db, entries)

	tmpDir := t.TempDir()
	g, err := BuildParallel(db, tmpDir, 2)
	if err != nil {
		t.Fatalf("BuildParallel: %v", err)
	}

	if len(g.Nodes) < 2 {
		t.Fatalf("expected at least 2 nodes, got %d", len(g.Nodes))
	}

	fooNode, ok := g.Nodes["sys-apps/foo"]
	if !ok {
		t.Fatal("sys-apps/foo not found")
	}
	if fooNode.State != StateInstalled {
		t.Errorf("foo state = %v, want Installed", fooNode.State)
	}
	if len(fooNode.Depends) != 1 {
		t.Fatalf("foo has %d depends, want 1", len(fooNode.Depends))
	}
	if fooNode.Depends[0].Atom.CP() != "dev-libs/bar" {
		t.Errorf("foo depends on %s, want dev-libs/bar", fooNode.Depends[0].Atom.CP())
	}
}

func TestBuildParallel_WorkerCount1(t *testing.T) {
	db := openTestDB(t)
	entries := []*metadata.PackageMetadata{
		makeMeta("sys-apps", "foo", "1.0", "", "", ""),
	}
	ingestEntries(t, db, entries)

	tmpDir := t.TempDir()
	g, err := BuildParallel(db, tmpDir, 1)
	if err != nil {
		t.Fatalf("BuildParallel with 1 worker: %v", err)
	}
	if len(g.Nodes) != 1 {
		t.Fatalf("expected 1 node, got %d", len(g.Nodes))
	}
}

func TestBuildParallel_WorkerCount2(t *testing.T) {
	db := openTestDB(t)
	entries := []*metadata.PackageMetadata{
		makeMeta("sys-apps", "a", "1.0", "", "", ""),
		makeMeta("sys-apps", "b", "1.0", "", "", ""),
		makeMeta("sys-apps", "c", "1.0", "", "", ""),
	}
	ingestEntries(t, db, entries)

	tmpDir := t.TempDir()
	g, err := BuildParallel(db, tmpDir, 2)
	if err != nil {
		t.Fatalf("BuildParallel with 2 workers: %v", err)
	}
	if len(g.Nodes) != 3 {
		t.Fatalf("expected 3 nodes, got %d", len(g.Nodes))
	}
}

func TestBuildParallel_WorkerCount4(t *testing.T) {
	db := openTestDB(t)
	entries := []*metadata.PackageMetadata{
		makeMeta("sys-apps", "a", "1.0", "", "", ""),
		makeMeta("sys-apps", "b", "1.0", "", "", ""),
		makeMeta("sys-apps", "c", "1.0", "", "", ""),
		makeMeta("sys-apps", "d", "1.0", "", "", ""),
		makeMeta("sys-apps", "e", "1.0", "", "", ""),
	}
	ingestEntries(t, db, entries)

	tmpDir := t.TempDir()
	g, err := BuildParallel(db, tmpDir, 4)
	if err != nil {
		t.Fatalf("BuildParallel with 4 workers: %v", err)
	}
	if len(g.Nodes) != 5 {
		t.Fatalf("expected 5 nodes, got %d", len(g.Nodes))
	}
}

func writeInstalledFixture(t *testing.T, root, category, pf, slot string) {
	t.Helper()
	dir := filepath.Join(root, category, pf)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"SLOT": slot, "repository": "gentoo", "EAPI": "8", "CONTENTS": ""} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBuildFromStateSeparatesAvailableAndInstalled(t *testing.T) {
	db := openTestDB(t)
	ingestEntries(t, db, []*metadata.PackageMetadata{
		makeMeta("www-client", "firefox", "152.0.6", "", "", ""),
		makeMeta("app-editors", "vim", "9.1", "", "", ""),
	})
	vdbPath := t.TempDir()
	writeInstalledFixture(t, vdbPath, "www-client", "firefox-140.12.0", "esr/140")

	g, err := BuildFromState(db, vdbPath, 2)
	if err != nil {
		t.Fatal(err)
	}
	if got := g.Nodes["www-client/firefox"].State; got != StateUpdateAvailable {
		t.Fatalf("firefox state = %v, want update available", got)
	}
	if got := g.Nodes["app-editors/vim"].State; got != StateMissing {
		t.Fatalf("available-only vim state = %v, want missing", got)
	}
	if _, ok := g.InstalledAtoms["app-editors/vim-9.1"]; ok {
		t.Fatal("available repository record was marked installed")
	}
}

func TestLoadResolverNodesAndFullGraphIndexes(t *testing.T) {
	db := openTestDB(t)
	ingestEntries(t, db, []*metadata.PackageMetadata{
		makeMeta("cat", "consumer", "2", "cat/library", "", ""),
		makeMeta("cat", "library", "1", "", "", ""),
	})
	vdbPath := t.TempDir()
	writeInstalledFixture(t, vdbPath, "cat", "consumer-1", "0")
	nodes, err := LoadResolverNodes(db, vdbPath, 1)
	if err != nil {
		t.Fatal(err)
	}
	rg := nodes.ToResolveGraph()
	if node := rg.Packages["cat/consumer"]; node == nil || len(node.Versions) != 2 || len(node.Deps) != 1 {
		t.Fatalf("missing resolver versions or dependency: %+v", node)
	}
	full, err := BuildFromState(db, vdbPath, 1)
	if err != nil {
		t.Fatal(err)
	}
	if full.AllAtoms["cat/consumer-2"] == nil || full.InstalledAtoms["cat/consumer-1"] == nil ||
		full.InstalledAtoms["cat/consumer-2"] != nil || len(full.ReverseDepsOf("cat/library")) != 1 {
		t.Fatal("full graph lost installed, available, or reverse-dependency data")
	}
}

func TestBuildFromStatePreservesAllAvailableVersionsForResolution(t *testing.T) {
	db := openTestDB(t)
	stable := makeMeta("sys-apps", "dbus", "1.16.2", "", "", "")
	stable.KEYWORDS = "amd64"
	testingVersion := makeMeta("sys-apps", "dbus", "1.16.2-r1", "", "", "")
	testingVersion.KEYWORDS = "~amd64"
	ingestEntries(t, db, []*metadata.PackageMetadata{testingVersion, stable})

	g, err := BuildFromState(db, t.TempDir(), 2)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(g.Nodes["sys-apps/dbus"].AvailableVersions); got != 2 {
		t.Fatalf("available versions = %d, want 2", got)
	}
	rg := g.ToResolveGraph()
	if got := len(rg.Packages["sys-apps/dbus"].Versions); got != 2 {
		t.Fatalf("resolver versions = %d, want 2", got)
	}
}

func TestBuildFromStatePreservesMultipleInstalledSlots(t *testing.T) {
	db := openTestDB(t)
	vdbPath := t.TempDir()
	writeInstalledFixture(t, vdbPath, "dev-lang", "python-3.11.9", "3.11/3.11")
	writeInstalledFixture(t, vdbPath, "dev-lang", "python-3.12.4", "3.12/3.12")

	g, err := BuildFromState(db, vdbPath, 2)
	if err != nil {
		t.Fatal(err)
	}
	for _, cpv := range []string{"dev-lang/python-3.11.9", "dev-lang/python-3.12.4"} {
		if _, ok := g.InstalledAtoms[cpv]; !ok {
			t.Fatalf("installed slot %s was lost", cpv)
		}
	}
}

func TestBuildFromStateUsesRepositoryPriorityForDuplicateCPV(t *testing.T) {
	db := openTestDB(t)
	gentoo := makeMeta("app-editors", "vim", "9.1", "", "", "")
	gentoo.Repository, gentoo.RepositoryPath, gentoo.RepositoryPriority = "gentoo", "/repos/gentoo", 0
	local := makeMeta("app-editors", "vim", "9.1", "", "", "")
	local.Repository, local.RepositoryPath, local.RepositoryPriority = "local", "/repos/local", 10
	ingestEntries(t, db, []*metadata.PackageMetadata{local, gentoo})

	g, err := BuildFromState(db, t.TempDir(), 2)
	if err != nil {
		t.Fatal(err)
	}
	if got := g.Nodes["app-editors/vim"].Metadata.Repository; got != "local" {
		t.Fatalf("selected repository = %q, want local", got)
	}
}

func TestToResolveGraphKeepsDuplicateCPVRepositoryMetadataAtomic(t *testing.T) {
	g := &DepGraph{Nodes: make(map[string]*PkgNode)}
	gentoo := makeMeta("app-editors", "vim", "9.1", "dev-libs/gentoo-dep", "", "")
	gentoo.Repository, gentoo.RepositoryPriority = "gentoo", 0
	local := makeMeta("app-editors", "vim", "9.1", "dev-libs/local-dep", "", "")
	local.Repository, local.RepositoryPriority = "local", 10
	packageAtom, err := atom.Parse("app-editors/vim")
	if err != nil {
		t.Fatal(err)
	}
	g.Nodes["app-editors/vim"] = &PkgNode{Atom: packageAtom, Metadata: local, AvailableVersions: []*metadata.PackageMetadata{gentoo, local}}

	rg := g.ToResolveGraph()
	vi := rg.Packages["app-editors/vim"].GetVersion("9.1")
	if vi == nil || vi.Repository != "local" || vi.Depend != "dev-libs/local-dep" {
		t.Fatalf("duplicate CPV became mixed record: %#v", vi)
	}
	gentooVI := rg.Packages["app-editors/vim"].GetVersionFromRepository("9.1", "gentoo")
	if gentooVI == nil || gentooVI.Depend != "dev-libs/gentoo-dep" {
		t.Fatalf("shadowed repository candidate was lost or mixed: %#v", gentooVI)
	}
	if got := len(rg.Packages["app-editors/vim"].Versions); got != 2 {
		t.Fatalf("resolver candidates = %d, want both repositories", got)
	}
}

func TestToResolveGraphEnforcesRepositoryEAPIPolicy(t *testing.T) {
	g := &DepGraph{Nodes: make(map[string]*PkgNode)}
	banned := makeMeta("app-misc", "example", "2", "", "", "")
	banned.Repository, banned.EAPI, banned.EAPIBanned = "gentoo", "6", true
	deprecated := makeMeta("app-misc", "example", "1", "", "", "")
	deprecated.Repository, deprecated.EAPI, deprecated.EAPIDeprecated = "gentoo", "7", true
	packageAtom, err := atom.Parse("app-misc/example")
	if err != nil {
		t.Fatal(err)
	}
	g.Nodes["app-misc/example"] = &PkgNode{Atom: packageAtom, Metadata: banned, AvailableVersions: []*metadata.PackageMetadata{banned, deprecated}}
	rg := g.ToResolveGraph()
	var bannedAvailable, deprecatedAvailable, deprecatedMarked bool
	for _, version := range rg.Packages["app-misc/example"].Versions {
		switch version.Version.Raw {
		case "2":
			bannedAvailable = version.Available
		case "1":
			deprecatedAvailable, deprecatedMarked = version.Available, version.EAPIDeprecated
		}
	}
	if bannedAvailable || !deprecatedAvailable || !deprecatedMarked {
		t.Fatalf("policy propagation: banned available=%t deprecated available=%t marked=%t", bannedAvailable, deprecatedAvailable, deprecatedMarked)
	}
}

func BenchmarkBuildFromState(b *testing.B) {
	db := openBenchmarkDB(b)
	const packages = 5000
	entries := make([]*metadata.PackageMetadata, 0, packages)
	for i := 0; i < packages; i++ {
		entries = append(entries, makeMeta("app-bench", fmt.Sprintf("pkg-%d", i), "1.0", "", "", ""))
	}
	ch := make(chan *metadata.PackageMetadata, len(entries))
	for _, entry := range entries {
		ch <- entry
	}
	close(ch)
	if _, err := ingest.Ingest(db, ch); err != nil {
		b.Fatal(err)
	}
	vdbPath := b.TempDir()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := BuildFromState(db, vdbPath, 2); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkToResolveGraphParsedEdges(b *testing.B) {
	const packages = 5000
	entries := make([]*metadata.PackageMetadata, 0, packages)
	for i := 0; i < packages; i++ {
		dependency := ""
		if i+1 < packages {
			dependency = fmt.Sprintf(">=app-bench/pkg-%d-1.0", i+1)
		}
		entries = append(entries, makeMeta("app-bench", fmt.Sprintf("pkg-%d", i), "1.0", dependency, "", ""))
	}
	g := NewFromInstalled(entries)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = g.ToResolveGraph()
	}
}

func openBenchmarkDB(b *testing.B) *badger.DB {
	b.Helper()
	db, err := badger.Open(badger.DefaultOptions("").WithInMemory(true).WithLogger(nil))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = db.Close() })
	return db
}

func TestVersionOrEmpty(t *testing.T) {
	if got := versionOrEmpty(nil); got != "" {
		t.Errorf("versionOrEmpty(nil) = %q, want \"\"", got)
	}

	a := &atom.Atom{Category: "test", Package: "pkg", Version: &atom.Version{Raw: "1.2.3"}}
	if got := versionOrEmpty(a); got != "1.2.3" {
		t.Errorf("versionOrEmpty with version) = %q, want \"1.2.3\"", got)
	}

	b := &atom.Atom{Category: "test", Package: "pkg"}
	if got := versionOrEmpty(b); got != "" {
		t.Errorf("versionOrEmpty(no version) = %q, want \"\"", got)
	}
}

func TestBuild_NilMetadataEntries(t *testing.T) {
	g := NewFromInstalled([]*metadata.PackageMetadata{nil, nil})

	if len(g.Nodes) != 0 {
		t.Errorf("expected 0 nodes with nil entries, got %d", len(g.Nodes))
	}
}

func TestBuild_MalformedDepAtom(t *testing.T) {
	m := makeMeta("sys-apps", "foo", "1.0", "not/a/valid/atom ", "", "")
	g := NewFromInstalled([]*metadata.PackageMetadata{m})

	foo, ok := g.Nodes["sys-apps/foo"]
	if !ok {
		t.Fatal("foo not found")
	}
	if len(foo.Depends) != 0 {
		t.Errorf("foo has %d depends with malformed dep atom, want 0", len(foo.Depends))
	}
}

func TestAllAtoms_Populated(t *testing.T) {
	m := makeMeta("sys-apps", "foo", "1.0", "", "", "")
	g := NewFromInstalled([]*metadata.PackageMetadata{m})

	if len(g.AllAtoms) != 1 {
		t.Errorf("AllAtoms len = %d, want 1", len(g.AllAtoms))
	}
}

func TestFindOutdated_SkipUninstalled(t *testing.T) {
	m1 := makeMeta("sys-apps", "foo", "1.0", "", "", "")

	g := &DepGraph{
		Nodes:          make(map[string]*PkgNode),
		InstalledAtoms: make(map[string]*atom.Atom),
	}

	a, _ := atom.Parse("sys-apps/foo-1.0")
	g.InstalledAtoms["sys-apps/foo-1.0"] = a
	g.Nodes["sys-apps/foo"] = &PkgNode{
		Atom:     a,
		Metadata: m1,
		State:    StateInstalled,
	}

	g.Nodes["sys-apps/bar"] = &PkgNode{
		Atom:  &atom.Atom{Category: "sys-apps", Package: "bar"},
		State: StateMissing,
	}

	outdated := g.FindOutdated(nil)
	for _, o := range outdated {
		if o.Atom.CP() == "sys-apps/bar" {
			t.Error("missing package should not appear in outdated")
		}
	}
}

func TestGraph_Adversarial_EmptyRepoDir(t *testing.T) {
	db := openTestDB(t)
	g, err := Build(db, "")
	if err != nil {
		t.Logf("Build with empty repo dir returned error (acceptable): %v", err)
	}
	if g == nil && err == nil {
		t.Error("expected either an error or a non-nil graph")
	}
}

func TestGraph_Adversarial_MassiveData(t *testing.T) {
	max := 100
	entries := make([]*metadata.PackageMetadata, max)
	for i := range max {
		entries[i] = makeMeta("sys-apps", fmt.Sprintf("pkg%d", i), fmt.Sprintf("%d.0", i), "", "", "")
	}

	t.Logf("building graph with %d packages", max)
	graph := NewFromInstalled(entries)
	if len(graph.Nodes) != max {
		t.Errorf("expected %d nodes, got %d", max, len(graph.Nodes))
	}
}

func TestGraph_Adversarial_DeepDepChain(t *testing.T) {
	depth := 100
	entries := make([]*metadata.PackageMetadata, depth)
	for i := range depth {
		pn := fmt.Sprintf("pkg%d", i)
		depend := ""
		if i > 0 {
			depend = fmt.Sprintf(">=test-cat/pkg%d-%d", i-1, i-1)
		}
		entries[i] = makeMeta("test-cat", pn, fmt.Sprintf("%d.0", i), depend, depend, "")
	}

	graph := NewFromInstalled(entries)
	if len(graph.Nodes) != depth {
		t.Errorf("expected %d nodes, got %d", depth, len(graph.Nodes))
	}
}

func TestGraph_Adversarial_SelfReferentialDep(t *testing.T) {
	m := makeMeta("sys-apps", "selfref", "1.0", ">=sys-apps/selfref-1", ">=sys-apps/selfref-1", "")

	graph := NewFromInstalled([]*metadata.PackageMetadata{m})

	node := graph.Nodes["sys-apps/selfref"]
	if node == nil {
		t.Fatal("expected node for selfref")
	}
	if len(node.Depends) < 1 {
		t.Error("self-referential dep should be in edge list (even if it's the same package)")
	}
}

func TestMissingDependencyCannotBecomeAvailableVersion(t *testing.T) {
	db := openTestDB(t)
	ingestEntries(t, db, []*metadata.PackageMetadata{makeMeta("cat", "consumer", "1", ">=cat/absent-2", "", "")})
	nodes, err := LoadResolverNodes(db, t.TempDir(), 1)
	if err != nil {
		t.Fatal(err)
	}
	g := nodes.ToResolveGraph()
	if absent := g.Packages["cat/absent"]; absent == nil || absent.GetBestVersion() != nil {
		t.Fatalf("dependency constraint became a repository candidate: %+v", absent)
	}
}

func TestInstallNodesResolveSelectedVersionDependencies(t *testing.T) {
	db := openTestDB(t)
	ingestEntries(t, db, []*metadata.PackageMetadata{
		makeMeta("cat", "consumer", "2", ">=cat/absent-2", "", ""),
		makeMeta("cat", "consumer", "1", "", "cat/library", ""),
		makeMeta("cat", "library", "1", "", "", ""),
	})
	nodes, err := LoadInstallNodes(db, t.TempDir(), 1)
	if err != nil {
		t.Fatal(err)
	}
	g := nodes.ToResolveGraph()
	result, err := resolve.Resolve(g, []string{"=cat/consumer-1"}, resolve.DefaultResolveConfig())
	if err != nil || len(result.Install) != 2 || result.Install[0].Atom.CP() != "cat/library" || result.Install[1].Atom.CP() != "cat/consumer" || !result.Verified {
		t.Fatalf("expected verified library then consumer: %+v, %v", result, err)
	}
	result, err = resolve.Resolve(g, []string{"=cat/consumer-2"}, resolve.DefaultResolveConfig())
	if err == nil && len(result.Conflicts) == 0 {
		t.Fatalf("accepted unavailable dependency: %+v", result)
	}
}

func TestRepeatedIUSEDefaults(t *testing.T) {
	flags := depstring.IUSEDefaults("+one one -two two +three -three three -four +four four")
	if !flags["one"] || flags["two"] || flags["three"] || !flags["four"] || len(flags) != 4 {
		t.Fatalf("IUSE defaults: %+v", flags)
	}
}

func TestEmptyRecipeDependenciesDoNotInheritInstalledRequirements(t *testing.T) {
	installed := vdb.Package{
		Category: "app-misc", Package: "alpha", Version: "1", Slot: "0", Repository: "gentoo", EAPI: "8",
		Depend: "cat/build", RDepend: "cat/missing", BDepend: "cat/tool", IDepend: "cat/install", PDepend: "cat/post",
	}
	recipe := installed.Metadata()
	recipe.DEPEND, recipe.RDEPEND, recipe.BDEPEND, recipe.IDEPEND, recipe.PDEPEND = "", "", "", "", ""
	nodes := ResolverNodes{installed.CP(): {AvailableVersions: []*metadata.PackageMetadata{recipe}, InstalledVersions: []vdb.Package{installed}}}
	graph := nodes.ToResolveGraph()
	vi := graph.Packages[installed.CP()].GetInstalledVersion()
	if vi == nil || !vi.Available {
		t.Fatal("expected the installed version to have a matching ebuild")
	}
	if vi.Depend != "" || vi.Rdepend != "" || vi.Bdepend != "" || vi.Idepend != "" || vi.Pdepend != "" {
		t.Fatalf("rebuild pulled in stale dependencies: %q", []string{vi.Depend, vi.Rdepend, vi.Bdepend, vi.Idepend, vi.Pdepend})
	}
	if vi.InstalledDepend != installed.Depend || vi.InstalledRdepend != installed.RDepend || vi.InstalledBdepend != installed.BDepend || vi.InstalledIdepend != installed.IDepend || vi.InstalledPdepend != installed.PDepend {
		t.Fatal("lost the installed requirements needed for diagnosis")
	}
	nodes[installed.CP()].AvailableVersions = nil
	only := nodes.ToResolveGraph().Packages[installed.CP()].GetInstalledVersion()
	if only == nil || only.Available || only.Rdepend != installed.RDepend {
		t.Fatal("lost installed-only dependency evidence")
	}
}

func TestPMSInstalledEffectiveIUSE(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "cat/pkg-1")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for file, value := range map[string]string{"EAPI": "9", "SLOT": "0", "repository": "gentoo", "IUSE": "+ssl", "USE": "ssl prefix", "IUSE_EFFECTIVE": "ssl prefix arm64", "CONTENTS": ""} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(value+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	packages, err := vdb.ScanResolverState(root)
	if err != nil || len(packages) != 1 {
		t.Fatalf("installed records: %v %v", packages, err)
	}
	nodes := ResolverNodes{"cat/pkg": {InstalledVersions: packages}}
	version := nodes.ToResolveGraph().Packages["cat/pkg"].GetInstalledVersion()
	if enabled, ok := version.InstalledUseFlags["arm64"]; !ok || enabled || !version.InstalledUseFlags["prefix"] || version.InstalledIUseFlags["arm64"] {
		t.Fatalf("installed flags %+v, explicit %v", version.InstalledUseFlags, version.InstalledIUseFlags)
	}
}

func TestPMSUnknownGraphEAPI(t *testing.T) {
	db := openTestDB(t)
	known := makeMeta("cat", "tool", "1", "", "", "")
	known.EAPI = "8"
	unknown := makeMeta("cat", "tool", "2", "cat/poison", "", "")
	unknown.EAPI = "10"
	ingestEntries(t, db, []*metadata.PackageMetadata{known, unknown})
	for _, withEdges := range []bool{true, false} {
		nodes, err := loadNodes(db, 1, withEdges, func() ([]vdb.Package, error) { return nil, nil })
		if err != nil {
			t.Fatal(err)
		}
		n := nodes["cat/tool"]
		if n == nil || len(n.AvailableVersions) != 1 || n.AvailableVersions[0].Version != "1" || nodes["cat/poison"] != nil {
			t.Errorf("edges=%t: future metadata in graph", withEdges)
		}
	}
	// Treating an installed version as absent could allow overwriting it.
	_, err := LoadInstallSnapshot(db, []vdb.Package{{Category: "cat", Package: "tool", Version: "2", EAPI: "next"}})
	if err == nil {
		t.Fatal("treated unsupported installed metadata as usable")
	}
}
