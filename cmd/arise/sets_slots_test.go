package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/vdb"
)

func TestSetCatalog(t *testing.T) {
	cleanupFixture(t)
	if err := os.MkdirAll(localSetDir(), 0755); err != nil {
		t.Fatal(err)
	}
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(localSetDir(), "tools"), "@system\n@nested\ncat/base\n")
	write(filepath.Join(localSetDir(), "nested"), "cat/client:0 # keep current slot\n")
	policy, err := portage.LoadEffectiveConfig(*portageConfigRoot)
	if err != nil {
		t.Fatal(err)
	}
	fingerprint := func() string {
		digest, err := mutationStateSHA256(*vdbDir, *worldFile, *portageConfigRoot, nil)
		if err != nil {
			t.Fatal(err)
		}
		return digest
	}
	before := fingerprint()
	write(savedSetsPath(*worldFile), "@tools\n")
	if fingerprint() == before {
		t.Fatal("changed saved selections did not invalidate plan")
	}
	cfg := resolve.ResolveConfig{PortageConfig: policy}
	configureSets(&cfg)
	for name, want := range map[string][]string{
		"@world":     {"cat/base", "cat/new", "cat/client:0"},
		"@selected":  {"cat/new", "cat/base", "cat/client:0"},
		"@tools":     {"cat/base", "cat/client:0"},
		"@installed": {"cat/base:0", "cat/client:0", "cat/new:0", "cat/old:0"},
	} {
		got, err := expandIndependentAuditTargets([]string{name}, cfg)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: %v %v", name, got, err)
		}
	}
	write(filepath.Join(localSetDir(), "nested"), "@tools\n")
	if _, err := newSetCatalog(policy).expand("@world"); err == nil || !strings.Contains(err.Error(), "@tools -> @nested -> @tools") {
		t.Fatal(err)
	}
	write(filepath.Join(localSetDir(), "bad"), "cat/base\n$(echo cat/client)\n")
	if err := os.Symlink(*worldFile, filepath.Join(localSetDir(), "outside")); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"@../world", "@bad", "@outside", "@missing", "@"} {
		if got, err := newSetCatalog(policy).expand(s); err == nil || len(got) > 0 {
			t.Errorf("accepted %q: %v", s, got)
		}
	}
}

func TestSlotEvidence(t *testing.T) {
	pkgs := []vdb.Package{
		{Category: "cat", Package: "lib", Version: "1", Slot: "0", Subslot: "1"},
		{Category: "cat", Package: "lib", Version: "2", Slot: "2"},
		{Category: "cat", Package: "app", Version: "3", Slot: "0", RDepend: "cat/lib:0/1= cat/lib:2", Depend: "cat/lib:0/1="},
		{Category: "cat", Package: "other", Version: "4", Slot: "0", RDepend: "disabled? ( cat/lib:0/1= ) !cat/lib:2"},
	}
	groups, err := slotGroups(pkgs, "cat/lib")
	if err != nil {
		t.Fatal(err)
	}
	records := groups["cat/lib"]
	text, n, users := describeSlots(records, nil)
	if n != 2 || users != 1 || !strings.Contains(text, "RDEPEND cat/lib:0/1=") || !strings.Contains(text, "DEPEND cat/lib:0/1=") || strings.Contains(text, "other") {
		t.Fatal(text)
	}
	for _, tc := range []struct{ slot, subslot, effect, old string }{{"2", "", "same slot", "cat/lib-2"}, {"0", "3", "subslot change", "cat/lib-1"}, {"3", "", "new slot", ""}} {
		r := describeSlotRecipe(&metadata.PackageMetadata{Category: "cat", Package: "lib", Version: "4", SLOT: tc.slot, Subslot: tc.subslot}, slotIdentities(pkgs, "cat/lib"))
		if r.Effect != tc.effect || strings.Join(r.Replaces, ",") != tc.old {
			t.Fatal(r)
		}
	}
}

func TestSavedWorldProtection(t *testing.T) {
	cleanupFixture(t)
	if err := os.MkdirAll(localSetDir(), 0755); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{
		savedSetsPath(*worldFile):              "@tools\n",
		filepath.Join(localSetDir(), "tools"):  "@nested\ncat/new\n",
		filepath.Join(localSetDir(), "nested"): "cat/client\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{nil, {"--after-deselect", "cat/new"}, {"cat/client", "cat/old"}} {
		preview, err := planDepclean(t.Context(), args)
		if err != nil || len(preview.Results) != 0 {
			t.Errorf("%v: %+v %v", args, preview, err)
		}
	}
	for _, args := range [][]string{{"cat/client"}, {"cat/new", "cat/new"}} {
		if _, err := planDepclean(t.Context(), append([]string{"--after-deselect"}, args...)); err == nil {
			t.Errorf("allowed deselection of inherited entries %v", args)
		}
	}
}

func TestSetReferenceCannotMasqueradeAsDirectSelection(t *testing.T) {
	cleanupFixture(t)
	healthWrite(t, *worldFile, "@tools\n")
	healthWrite(t, filepath.Join(localSetDir(), "tools"), "cat/client\n")
	if _, err := planDepclean(t.Context(), []string{"--after-deselect", "cat/client"}); err == nil || !strings.Contains(err.Error(), "world_sets") {
		t.Fatal(err)
	}
}

func TestGeneratedSets(t *testing.T) {
	dir := cleanupFixture(t)
	policy, err := portage.LoadEffectiveConfig(*portageConfigRoot)
	if err != nil {
		t.Fatal(err)
	}
	healthWrite(t, filepath.Join(dir, "cat/client-1/PROPERTIES"), "live\n")
	healthWrite(t, filepath.Join(dir, "cat/client-1/SLOT"), "2/3\n")
	healthWrite(t, filepath.Join(dir, "cat/client-1/CONTENTS"), "dir /usr/lib64/xorg/modules\n")
	healthWrite(t, filepath.Join(dir, "cat/base-1/CONTENTS"), "dir /usr/lib/xorg/modules\nobj /usr/bin/Xorg hash 0\n")
	healthWrite(t, filepath.Join(dir, "cat/new-2/BDEPEND"), "|| ( >=dev-lang/rust-1.75:* dev-lang/rust-bin ) dev-lang/go-bootstrap\n")
	healthWrite(t, filepath.Join(dir, "cat/client-1/BDEPEND"), "dev-lang/go:0 rust? ( dev-lang/rust )\n")
	c := newSetCatalog(policy)
	for name, want := range map[string]string{"@live-rebuild": "cat/client:2", "@x11-module-rebuild": "cat/client:2", "@golang-rebuild": "cat/client:2", "@rust-rebuild": "cat/new:0"} {
		got, err := c.expand(name)
		if err != nil || !slices.Equal(got, []string{want}) {
			t.Errorf("%s = %v %v", name, got, err)
		}
	}
	healthWrite(t, savedSetsPath(*worldFile), "@unavailable\n")
	if _, err := cleanupRoots(*worldFile, policy); err == nil {
		t.Error("accepted volatile cleanup protection")
	}
}

func TestIndexedSets(t *testing.T) {
	cleanupFixture(t)
	policy, err := portage.LoadEffectiveConfig(*portageConfigRoot)
	if err != nil {
		t.Fatal(err)
	}
	old := *dbPath
	t.Cleanup(func() { *dbPath = old })
	*dbPath = t.TempDir()
	c := newSetCatalog(policy)
	c.installed = []vdb.Package{
		{Category: "cat", Package: "lib", Version: "2", Slot: "0", Subslot: "1"},
		{Category: "cat", Package: "lib", Version: "1", Slot: "1"},
		{Category: "cat", Package: "client", Version: "1", Slot: "0", RDepend: "cat/lib:0/1="},
	}
	if _, err := c.expand("@unavailable"); err == nil {
		t.Error("classified without an index")
	}
	db, err := ingest.OpenDB(*dbPath)
	if err != nil {
		t.Fatal(err)
	}
	records := make(chan *metadata.PackageMetadata, 5)
	for _, p := range []*metadata.PackageMetadata{
		{Package: "lib", Version: "1", SLOT: "0", Subslot: "2", KEYWORDS: "amd64"},
		{Package: "lib", Version: "3", SLOT: "0", Subslot: "1", KEYWORDS: "arm64"},
		{Package: "lib", Version: "4", SLOT: "1", KEYWORDS: "amd64", LICENSE: "video? ( Restricted )", IUSE: "+video"},
		{Package: "client", Version: "1", SLOT: "0", KEYWORDS: "amd64", RDEPEND: "cat/lib:=", PDEPEND: "cat/extra"},
	} {
		p.Category, p.EAPI, p.Repository = "cat", "8", "gentoo"
		records <- p
	}
	close(records)
	if _, err = ingest.Ingest(db, records); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	policy.ACCEPT_LICENSE = []string{"-*", "@FREE"}
	policy.LicenseGroups = map[string][]string{"FREE": {"MIT"}}
	for name, want := range map[string]string{"@changed-subslot": "cat/lib:0", "@downgrade": "cat/lib:0", "@unavailable": "cat/lib:1", "@changed-deps": "=cat/client-1"} {
		got, err := c.expand(name)
		if err != nil || !slices.Equal(got, []string{want}) {
			t.Errorf("%s = %v %v", name, got, err)
		}
	}
	policy.PackageLicense = map[string]string{"cat/lib:1": "Restricted"}
	allowed := newSetCatalog(policy)
	allowed.installed = c.installed
	if got, err := allowed.expand("@unavailable"); err != nil || len(got) != 0 {
		t.Errorf("package.license exception ignored: %v %v", got, err)
	}
}

func TestChangedInstallDependencies(t *testing.T) {
	for _, tc := range []struct {
		name, recorded, recipe string
		flags                  []string
		want                   bool
	}{
		{"new installer", "", "!prefix? ( >=sys-apps/shadow-4.6 )", nil, true},
		{"inactive on Prefix", "", "!prefix? ( >=sys-apps/shadow-4.6 )", []string{"prefix"}, false},
		{"removed installer", "cat/install", "", nil, true},
		{"stored binding", "cat/install:0/1=", "cat/install:=", nil, false},
		{"literal slot", "cat/install:0", "cat/install:1", nil, true},
		{"nested binding", "|| ( cat/a cat/install:0/1= )", "|| ( cat/a cat/install:= )", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := vdb.Package{Category: "cat", Package: "tool", Version: "1", Slot: "0", IDepend: tc.recorded, Use: tc.flags}
			m := &metadata.PackageMetadata{IDEPEND: tc.recipe, DEPEND: "cat/build", BDEPEND: "cat/compiler"}
			c := setCatalog{installed: []vdb.Package{p}, index: &setIndex{exact: map[string]*metadata.PackageMetadata{"cat/tool-1": m}}}
			got, err := c.repositorySet("@changed-deps")
			var want []string
			if tc.want {
				want = []string{"=cat/tool-1"}
			}
			if err != nil || !slices.Equal(got, want) {
				t.Fatalf("members=%v want=%v err=%v", got, want, err)
			}
		})
	}
}

func TestChangedRuntime(t *testing.T) {
	p := vdb.Package{RDepend: "cat/lib:0/2=[ssl] || ( cat/a cat/b cat/c )", Use: []string{"ssl"}}
	for source, want := range map[string]bool{
		"ssl? ( cat/lib:=[ssl?,debug?] ) || ( cat/a ssl? ( || ( cat/b cat/c ) ) )": false,
		"cat/lib:0[ssl] || ( cat/a cat/b cat/c )":                                  true,
		"cat/lib:=[ssl] || ( cat/a ( cat/b cat/c ) )":                              true,
		"cat/lib:=[ssl] || ( cat/a cat/b cat/c ) !cat/d":                           true,
	} {
		got, err := changedSetDependencies(p, &metadata.PackageMetadata{RDEPEND: source})
		if err != nil || got != want {
			t.Errorf("%q: %v %v", source, got, err)
		}
	}
}

func TestRetirement(t *testing.T) {
	cleanupFixture(t)
	old := *dbPath
	t.Cleanup(func() { *dbPath = old })
	*dbPath = t.TempDir()
	for _, q := range []string{"cat/old", "cat/old:0", "=cat/old-1*", "=cat/old-1::gentoo"} {
		if _, err := browseRetirement(t.Context(), q); err == nil {
			t.Errorf("accepted %s", q)
		}
	}
	b, err := browseRetirement(t.Context(), "=cat/old-1")
	if err != nil || len(b.rows) != 1 || b.rows[0].Status != "keep" || !strings.Contains(b.rows[0].text, "cat/client-1") {
		t.Fatalf("%+v %v", b, err)
	}
	r := keepReview{CPV: "sys-kernel/gentoo-kernel-bin-1", Protection: noCleanupProtection}
	if status, _ := retirementDecision(r, nil); status != "review boot" {
		t.Fatal(status)
	}
	r.CPV = "cat/lib-1"
	if status, _ := retirementDecision(r, []string{"missing evidence"}); status != "incomplete" {
		t.Fatal(status)
	}
	if status, next := retirementDecision(r, nil); status != "preview" || !strings.Contains(next, "--pretend depclean =cat/lib-1") {
		t.Fatal(status, next)
	}
}

func TestSetCatalogCacheIsolation(t *testing.T) {
	cleanupFixture(t)
	if err := os.MkdirAll(localSetDir(), 0755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i <= 64; i++ {
		body := fmt.Sprintf("@set%d\n", i+1)
		if i == 64 {
			body = "cat/base\n"
		}
		if err := os.WriteFile(filepath.Join(localSetDir(), fmt.Sprintf("set%d", i)), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	warm := newSetCatalog(nil)
	got, err := warm.expand("@set1")
	if err != nil || !slices.Equal(got, []string{"cat/base"}) {
		t.Fatalf("64 levels: %v, %v", got, err)
	}
	got[0] = "cat/changed"
	if again, err := warm.expand("@set1"); err != nil || !slices.Equal(again, []string{"cat/base"}) {
		t.Errorf("caller changed snapshot: %v, %v", again, err)
	}
	for name, c := range map[string]*setCatalog{"warm": warm, "cold": newSetCatalog(nil)} {
		if _, err := c.expand("@set0"); err == nil || !strings.Contains(err.Error(), "nested too deeply") {
			t.Errorf("%s cache accepted 65 levels: %v", name, err)
		}
	}
}
