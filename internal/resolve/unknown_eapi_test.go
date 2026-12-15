package resolve

import (
	"strings"
	"testing"
)

func TestPMSUnknownEAPI(t *testing.T) {
	for _, unknown := range []string{"10", "9999", "09", "+8", "8 ", "next", "paludis-1"} {
		for _, level := range []string{"7", "8", "9"} {
			t.Run(level+"/"+unknown, func(t *testing.T) {
				g := makeGraph()
				known := pkg(g, "cat/pkg", "1", "0", "0", false, nil)
				known.EAPI = level
				future := pkg(g, "cat/pkg", "2", "0", "0", false, nil)
				future.EAPI = unknown
				future.Rdepend = "cat/poison"
				pkg(g, "cat/poison", "1", "0", "0", false, nil).EAPI = level
				result, err := Resolve(g, []string{"cat/pkg"}, DefaultResolveConfig())
				if err != nil {
					t.Fatal(err)
				}
				if len(result.Install) != 1 || result.Install[0].Atom.Version.Raw != "1" {
					t.Fatalf("wanted fallback to recognised EAPI %s, actions=%v", level, collectCPV(result.Install))
				}
				result, err = Resolve(g, []string{"=cat/pkg-2"}, DefaultResolveConfig())
				if err == nil || !strings.Contains(err.Error(), "EAPI") || strings.Contains(err.Error(), "package.unmask") || strings.Contains(err.Error(), "package masked:") || (result != nil && len(result.Install) != 0) {
					t.Fatalf("unknown explicit target, got %v, %v", err, result)
				}
			})
		}
	}
}

func TestPMSUnknownInstalledBindings(t *testing.T) {
	g := makeGraph()
	v := pkg(g, "cat/pkg", "1", "0", "0", true, nil)
	v.EAPI = "8"
	v.InstalledEAPI = "next"
	v.InstalledDepsKnown = true
	v.InstalledRdepend = "cat/poison:0/1="
	r := &resolver{graph: g}
	if edges, err := r.dependenciesForVersionMetadata(v.Package, v, inspectInstalledBindings); err == nil || len(edges) != 0 || !strings.Contains(err.Error(), "EAPI") {
		t.Fatalf("unknown installed EAPI supplied bindings: %v %v", edges, err)
	}
}

func TestPMSUnknownDependencyClasses(t *testing.T) {
	g := makeGraph()
	v := pkg(g, "cat/pkg", "1", "0", "0", false, nil)
	v.EAPI = "9999"
	v.Bdepend = "dev-build/tool"
	v.Idepend = "app-admin/tool"
	r := &resolver{graph: g}
	if edges, err := r.dependenciesForVersion(v.Package, v); err == nil || len(edges) != 0 || !strings.Contains(err.Error(), "EAPI") {
		t.Fatalf("unknown EAPI supplied dependencies: %v %v", edges, err)
	}
}
