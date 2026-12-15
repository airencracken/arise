package resolve

import (
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/portage"
)

func TestPMSDependencyFlagDomain(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			g := makeGraph()
			node := g.AddPackage("cat/client")
			cfg := &portage.Config{MakeConf: map[string]string{"IUSE_IMPLICIT": "implicit"}, USE: []string{"unknown"}}
			r := &resolver{graph: g, portageConfig: cfg}
			for _, expr := range []string{
				"unknown? ( cat/lib )", "!unknown? ( cat/lib )",
				"off? ( unknown? ( cat/lib ) )",
				"|| ( cat/other ( cat/dep || ( cat/lib[unknown=] cat/lib2 ) ) )",
				"cat/lib[unknown?]", "cat/lib[!unknown(-)?]",
				"cat/lib[unknown(+)=]", "!!cat/lib[!unknown=]",
			} {
				// Reuse the parsed expression. A syntax cache hit does not establish
				// that the next owner has the same flag domain.
				for _, declared := range []bool{true, false, true} {
					v := &VersionInfo{Package: node, Version: mustParse("cat/client-1").Version, Available: true, DependencyMetadataKnown: true, EAPI: eapi, Rdepend: expr, UseFlags: map[string]bool{"off": false}}
					if declared {
						v.IUse = "off -unknown"
					}
					_, err := r.dependenciesForVersion(node, v)
					if declared && err != nil || !declared && (err == nil || !strings.Contains(err.Error(), "unknown") || !strings.Contains(err.Error(), "IUSE_EFFECTIVE")) {
						t.Errorf("%s, declared=%v: %v", expr, declared, err)
					}
				}
			}
			for _, expr := range []string{"implicit? ( cat/lib )", "cat/lib[implicit=]", "cat/lib[target]", "cat/lib[-target]", "cat/lib[target(+)]"} {
				v := &VersionInfo{Package: node, Available: true, DependencyMetadataKnown: true, EAPI: eapi, Rdepend: expr, UseFlags: map[string]bool{}}
				if _, err := r.dependenciesForVersion(node, v); err != nil {
					t.Errorf("valid %s: %v", expr, err)
				}
			}
			// A global USE setting cannot introduce a declaration for an
			// authoritative recipe with no IUSE or precomputed flags.
			empty := &VersionInfo{Package: node, Available: true, DependencyMetadataKnown: true, EAPI: eapi, Depend: "unknown? ( cat/lib )"}
			if _, err := r.dependenciesForVersion(node, empty); err == nil {
				t.Error("global USE supplied a missing declaration")
			}
			v := pkg(g, "cat/client", "1", "0", "0", false, map[string]bool{})
			v.DependencyMetadataKnown, v.EAPI, v.Rdepend = true, eapi, "unknown? ( cat/lib )"
			if p, err := Resolve(g, []string{"cat/client"}, DefaultResolveConfig()); err == nil && p.Verified {
				t.Error("verified an invalid source recipe")
			}
		})
	}
}

func TestPMSDependencySpacing(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			g := makeGraph()
			node := g.AddPackage("cat/client")
			r := &resolver{graph: g}
			v := &VersionInfo{Package: node, Available: true, DependencyMetadataKnown: true, EAPI: eapi, IUse: "opt"}
			for _, expr := range []string{"opt?( cat/lib )", "opt? (cat/lib )", "opt? ( cat/lib)", "||( cat/a cat/b )", "|| ( ( cat/a cat/b )cat/c )", "( cat/a )( cat/b )"} {
				v.Rdepend = expr
				if _, err := r.dependenciesForVersion(node, v); err == nil {
					t.Errorf("accepted %q", expr)
				}
			}
			v.Rdepend = "opt?\t(\n|| ( cat/lib[opt(+)?] cat/other[!opt(-)=] )\n)"
			if _, err := r.dependenciesForVersion(node, v); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestPMSMetadataFlagDomain(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			for _, field := range []string{"LICENSE", "RESTRICT", "SRC_URI", "PROPERTIES"} {
				g := makeGraph()
				v := pkg(g, "cat/client", "1", "0", "0", false, map[string]bool{"off": false})
				v.EAPI, v.DependencyMetadataKnown = eapi, true
				expr := "off? ( !bad? ( token ) )"
				switch field {
				case "LICENSE":
					v.License = expr
				case "RESTRICT":
					v.Restrict = expr
				case "SRC_URI":
					v.SrcURI = expr
				case "PROPERTIES":
					v.Properties = expr
				}
				if p, err := Resolve(g, []string{"cat/client"}, DefaultResolveConfig()); err == nil && p.Verified {
					t.Errorf("accepted undeclared flag in %s", field)
				}
				v.IUse = "off bad"
				if p, err := Resolve(g, []string{"cat/client"}, DefaultResolveConfig()); err != nil || !p.Verified {
					t.Errorf("declared flags in %s: %v", field, err)
				}
			}
		})
	}
}

func TestPMSSelectiveSources(t *testing.T) {
	for _, eapi := range []string{"7", "8", "9"} {
		t.Run(eapi, func(t *testing.T) {
			for _, src := range []string{"fetch+https://one/file", "mirror+mirror://group/path", "fetch+mirror+https://one/file", "mirror+bad://host/file", "off? ( fetch+https://one/file )"} {
				g := makeGraph()
				v := pkg(g, "cat/client", "1", "0", "0", false, map[string]bool{"off": false})
				v.EAPI, v.DependencyMetadataKnown, v.SrcURI, v.Restrict, v.Properties = eapi, true, src, "fetch", "interactive"
				p, err := Resolve(g, []string{"cat/client"}, DefaultResolveConfig())
				valid := eapi != "7" && src != "mirror+bad://host/file" && !strings.Contains(src, "fetch+mirror+")
				if !valid {
					if err == nil && p.Verified {
						t.Errorf("accepted %s", src)
					}
					continue
				}
				if err != nil || !p.Verified || len(p.Install) != 1 || p.Install[0].EAPI != eapi || p.Install[0].Properties != "interactive" || p.Install[0].Restrict != "fetch" {
					t.Errorf("lost policy for %s: %v", src, err)
				}
			}
		})
	}
}
