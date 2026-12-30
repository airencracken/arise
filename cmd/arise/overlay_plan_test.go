package main

import (
	"testing"

	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/vdb"
)

func TestOverlayExclusionKeepsInstalledIdentityAndOtherRepositories(t *testing.T) {
	nodes := graph.ResolverNodes{
		"cat/test": {AvailableVersions: []*metadata.PackageMetadata{
			{Repository: "extra", Category: "cat", Package: "test", Version: "1", SLOT: "0", EAPI: "8", RDEPEND: "cat/extra"},
			{Repository: "gentoo", Category: "cat", Package: "test", Version: "1", SLOT: "0", EAPI: "8", RDEPEND: "cat/base"},
			{Repository: "gentoo", Category: "cat", Package: "test", Version: "2", SLOT: "1", EAPI: "8"},
			{Repository: "gentoo", Category: "cat", Package: "test", Version: "3", SLOT: "0", EAPI: "8", EAPIBanned: true},
		}, InstalledVersions: []vdb.Package{{Repository: "extra", Category: "cat", Package: "test", Version: "1", Slot: "0", EAPI: "8", RDepend: "cat/installed"}}},
		"cat/lost": {AvailableVersions: []*metadata.PackageMetadata{{Repository: "extra", Category: "cat", Package: "lost", Version: "2", SLOT: "0", EAPI: "8"}}},
	}
	r := overlayPlan{Without: "extra"}
	filtered := r.exclude(nodes)
	r.origins(filtered)
	if r.Recipes != 2 || len(nodes["cat/test"].AvailableVersions) != 4 || filtered["cat/lost"] != nil || len(r.Installed) != 1 || len(r.Installed[0].Recipes) != 1 || r.Installed[0].Recipes[0] != "cat/test-1::gentoo" {
		t.Fatal(r)
	}
	g := filtered.ToResolveGraph()
	installed := g.Packages["cat/test"].GetVersionFromRepository("1", "extra")
	alt := g.Packages["cat/test"].GetVersionFromRepository("1", "gentoo")
	if installed == nil || !installed.Installed || installed.Available || installed.InstalledRdepend != "cat/installed" || alt == nil || !alt.Available || alt.Rdepend != "cat/base" {
		t.Fatalf("installed %+v, alternate %+v", installed, alt)
	}
}
