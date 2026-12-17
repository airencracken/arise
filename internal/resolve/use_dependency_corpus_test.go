package resolve

import (
	"testing"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/gentooling/pmscheck"
)

// Check the query matcher and the resolver's reduction of caller-relative
// dependencies independently. A disabled flag still has a declaration.
func TestPMSUseDependencyCorpus(t *testing.T) {
	provider := mustParse("cat/pkg-1")
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			cases := pmscheck.UseDependencyCases(api)
			if len(cases) != 126 {
				t.Fatalf("got %d probes", len(cases))
			}
			for _, tc := range cases {
				constraint, err := atom.ParsePackageAtom(tc.Atom)
				if err != nil {
					t.Fatal(err)
				}
				flags := map[string]bool{}
				if tc.Provider != "absent" {
					flags["x"] = tc.Provider == "on"
				}
				caller := map[string]bool{"x": tc.Caller}
				query := atom.UseDependenciesMatch(constraint.UseFlags, flags, map[string]bool{"x": tc.Provider != "absent"}, caller)
				g := makeGraph()
				owner := pkg(g, "cat/client", "1", "0", "0", false, caller)
				owner.EAPI, owner.DependencyMetadataKnown, owner.IUse, owner.Rdepend = api, true, "x", tc.Atom
				target := pkg(g, "cat/pkg", "1", "0", "0", false, flags)
				target.EAPI, target.DependencyMetadataKnown = api, true
				if tc.Provider != "absent" {
					target.IUse = "x"
				}
				plan, err := Resolve(g, []string{"cat/client"}, DefaultResolveConfig())
				if planned := err == nil && plan.Verified && len(plan.Install) == 2; planned != tc.Want {
					t.Errorf("%+v: planned=%v, %v", tc, planned, err)
				}
				resolved := resolveUseDependencies(constraint, caller)
				match := atomMatches(provider, resolved, "0", "0", flags, provider.Version)
				if match != tc.Want || query != tc.Want {
					t.Errorf("%+v: resolver=%t query=%t", tc, match, query)
				}
			}
		})
	}
}
