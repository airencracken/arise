package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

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
		r := describeSlotRecipe(&metadata.PackageMetadata{Category: "cat", Package: "lib", Version: "4", SLOT: tc.slot, Subslot: tc.subslot}, records)
		if r.Effect != tc.effect || strings.Join(r.Replaces, ",") != tc.old {
			t.Fatal(r)
		}
	}
}
