package planadapter

import (
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/gentooling/pmscheck"
)

func TestPMSBlockCorpus(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		for _, tc := range pmscheck.BlockCases(api) {
			t.Run(api+"/"+tc.Name, func(t *testing.T) {
				g := resolve.NewDepGraph()
				old := g.AddVersionFromRepository("cat/lib", "1", "0", "0", true, nil, "amd64", "test")
				old.InstalledEAPI, old.InstalledDepsKnown = api, true
				for _, spec := range tc.Recipes {
					version, slot, _ := strings.Cut(spec, ":")
					v := g.AddVersionFromRepository("cat/lib", version, slot, slot, false, nil, "amd64", "test")
					v.EAPI, v.DependencyMetadataKnown = api, true
				}
				app := g.AddVersionFromRepository("cat/app", "1", "0", "0", false, nil, "amd64", "test")
				app.EAPI, app.DependencyMetadataKnown = api, true
				fields := map[string]*string{"RDEPEND": &app.Rdepend, "BDEPEND": &app.Bdepend, "DEPEND": &app.Depend, "IDEPEND": &app.Idepend}
				*fields[tc.Field] = tc.Expression
				cfg := resolve.DefaultResolveConfig()
				cfg.Update = true
				targets := []string{"cat/app"}
				p, err := resolve.Resolve(g, targets, cfg)
				if tc.Expect == "reject" {
					if err == nil && p.Verified {
						t.Fatal("approved strong self-block")
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				if !p.Verified {
					t.Fatalf("unverified plan: %v", p.Conflicts)
				}
				f, plan, err := Freeze(g, p, Options{Targets: targets, DomainsAliasToRoot: true})
				if err != nil {
					t.Fatal(err)
				}
				if check := planvalidate.ValidatePlanImpact(f, plan); !check.Valid {
					t.Fatalf("independent verification: %v", check.Violations)
				}
				var requester, other *planvalidate.Action
				for i := range plan.Actions {
					a := &plan.Actions[i]
					if a.Package.CPV == "cat/app-1" {
						requester = a
					} else {
						other = a
					}
				}
				if requester == nil || requester.Kind != planvalidate.ActionInstall {
					t.Fatal("missing requester")
				}
				if tc.Expect == "keep" {
					if len(plan.Actions) != 1 {
						t.Fatalf("unnecessary change: %+v", other)
					}
					return
				}
				if other == nil || len(plan.Actions) != 2 {
					t.Fatalf("expected exactly one departure, got %d actions", len(plan.Actions))
				}
				switch tc.Expect {
				case "remove":
					if other.Kind != planvalidate.ActionRemove || other.Package.CPV != "cat/lib-1" || !slices.Contains(other.RemovalBefore, "cat/app") {
						t.Fatalf("wrong removal: %+v", other)
					}
					early := slices.Contains(requester.BeforeBuildRemovals, other.ID)
					if early != (tc.Before == "setup") {
						t.Fatalf("wrong pre-build removals: %v", requester.BeforeBuildRemovals)
					}
				case "upgrade":
					if other.Kind != planvalidate.ActionInstall || other.Package.CPV != "cat/lib-2" || other.Replaces != "cat/lib-1" {
						t.Fatalf("wrong replacement: %+v", other)
					}
					if tc.Before != "" && !slices.Contains(requester.Prerequisites, other.ID) {
						t.Fatal("missing replacement barrier")
					}
				default:
					t.Fatalf("unknown outcome %q", tc.Expect)
				}
				// Revalidate a plan that allows the requester and upgrade to run in
				// parallel. A weak block may wait for the replacement, a strong one cannot.
				if tc.Expect == "upgrade" {
					requester.Prerequisites = nil
					check := planvalidate.ValidatePlanImpact(f, plan)
					if check.Valid != (tc.Before == "") {
						t.Fatalf("wrong parallel result: %v", check.Violations)
					}
				}
			})
		}
	}
}
