package resolve

import "testing"

func TestBuildOnlyDoesNotRebuildConsumersOfAnUninstalledArchive(t *testing.T) {
	g := makeGraph()
	old := pkg(g, "dev-libs/provider", "1", "0", "1", true, nil)
	old.Available = true
	next := pkg(g, "dev-libs/provider", "2", "0", "2", false, nil)
	next.DependencyMetadataKnown = true
	consumer := pkg(g, "app-misc/client", "1", "0", "0", true, nil)
	consumer.InstalledEAPI = "8"
	consumer.InstalledRdepend = "dev-libs/provider:0/1="
	consumer.Rdepend = "dev-libs/provider:="
	consumer.Available = true
	consumer.DependencyMetadataKnown = true
	result, err := Resolve(g, []string{"=dev-libs/provider-2"}, ResolveConfig{BuildPkgOnly: true, Update: true, CompleteGraph: true})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Verified || len(result.Conflicts) != 0 {
		t.Fatalf("archive broke retained dependency: %#v", result.Conflicts)
	}
	for _, action := range result.Install {
		if action.Atom.CP() == "app-misc/client" {
			t.Fatal("archive scheduled unnecessary consumer rebuild")
		}
	}
}

// Shallow archive construction must validate the dependency text even for
// classes whose providers are normally only needed at install time.
func TestPMSArchiveDependencies(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, tc := range []struct {
				field, expr string
				ok          bool
			}{
				{"RDEPEND", "cat/missing", true},
				{"RDEPEND", "off? ( cat/missing:= )", true},
				{"RDEPEND", "off? ( cat/lib[foo]:0 )", false},
				{"RDEPEND", "=cat/lib-2.*", false},
				{"RDEPEND", "unknown? ( cat/lib )", false},
				{"RDEPEND", "cat/lib:=", true},
				{"RDEPEND", "cat/lib:1=", false},
				{"RDEPEND", "cat/lib:0=", true},
				{"RDEPEND", "cat/lib:=[ssl=]", false},
				{"RDEPEND", "cat/lib:0/2=", false},
				{"PDEPEND", "off? ( cat/lib:= )", false},
				{"PDEPEND", "cat/post", true},
				{"IDEPEND", "cat/lib:1=", true},
				{"IDEPEND", "cat/lib:0=", api == "7"},
				{"IDEPEND", "!cat/lib-1", api == "7"},
				{"IDEPEND", "cat/installer", true},
			} {
				g := makeGraph()
				app := pkg(g, "cat/app", "1", "0", "0", false, map[string]bool{"off": false, "ssl": true})
				app.EAPI, app.IUse, app.DependencyMetadataKnown = api, "off ssl", true
				switch tc.field {
				case "RDEPEND":
					app.Rdepend = tc.expr
				case "PDEPEND":
					app.Pdepend = tc.expr
				case "IDEPEND":
					app.Idepend = tc.expr
				}
				sysroot, broot := makeGraph(), makeGraph()
				pkg(sysroot, "cat/lib", "1", "0", "2", true, nil).InstalledEAPI = api
				pkg(broot, "cat/lib", "1", "1", "3", true, nil).InstalledEAPI = api
				pkg(g, "cat/lib", "1", "1", "1", true, nil).InstalledEAPI = api
				cfg := DefaultResolveConfig()
				cfg.BuildPkgOnly, cfg.Deep = true, false
				cfg.InstalledByDomain = map[DependencyDomain]*DepGraph{DomainBROOT: broot, DomainSYSROOT: sysroot}
				if api == "7" {
					cfg.InstalledByDomain[DomainSYSROOT7] = sysroot
					cfg.InstalledByDomain[DomainSYSROOT] = broot
				}
				got, err := Resolve(g, []string{"cat/app"}, cfg)
				if (err == nil && got.Verified) != tc.ok || tc.ok && len(got.Install) != 1 {
					t.Errorf("%s %q: want valid %v, got %v %+v", tc.field, tc.expr, tc.ok, err, got)
				}
			}
		})
	}
}
