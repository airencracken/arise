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
