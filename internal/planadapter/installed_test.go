package planadapter

import (
	"testing"

	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/vdb"
)

func TestInstalledStatePreservesUseAndBuiltABIConstraints(t *testing.T) {
	packages := []vdb.Package{
		{Category: "dev-libs", Package: "codec", Version: "1", Slot: "0", Subslot: "2", Repository: "gentoo", EAPI: "8", IUse: []string{"+feature"}, Use: []string{"feature"}, RequiredUse: "feature", RDepend: "sys-libs/runtime:0/1="},
		{Category: "sys-libs", Package: "runtime", Version: "1", Slot: "0", Subslot: "1", Repository: "gentoo", EAPI: "8"},
	}
	validate := func() bool {
		fixture := planvalidate.Fixture{Schema: planvalidate.SchemaVersion, Request: planvalidate.Request{Operation: "install", Targets: []string{"dev-libs/codec[feature]"}}, Installed: InstalledState(packages)}
		return planvalidate.ValidateFinalState(fixture, planvalidate.Plan{Schema: planvalidate.SchemaVersion}).Valid
	}
	if !validate() {
		t.Fatal("fresh VDB metadata did not satisfy its installed USE and ABI bindings")
	}
	packages[0].Use = nil
	if validate() {
		t.Fatal("disabled installed USE was lost in translation")
	}
	packages[0].Use = []string{"feature"}
	packages[1].Subslot = "2"
	if validate() {
		t.Fatal("installed subslot dependency was replaced with current repository semantics")
	}
}

func TestInstalledEffectiveIUSE(t *testing.T) {
	provider := vdb.Package{Category: "app-misc", Package: "provider", Version: "1", Slot: "0", EAPI: "9", IUse: []string{"visible"}}
	owner := planvalidate.Package{CPV: "app-misc/client-1", EAPI: "9", Dependencies: map[string]string{"RDEPEND": "app-misc/provider[-implicit]"}}
	for _, test := range []struct {
		flags []string
		valid bool
	}{{nil, false}, {[]string{"visible", "implicit"}, true}, {[]string{}, false}} {
		provider.EffectiveIUse = test.flags
		state := InstalledState([]vdb.Package{provider})
		if got := planvalidate.InstalledDependencies(owner, state, nil); (len(got) == 0) != test.valid {
			t.Errorf("IUSE_EFFECTIVE=%#v: %v", test.flags, got)
		}
	}
}
