package planadapter

import (
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/resolve"
)

// EAPI 7 lets tool merge before middle, which can merge before tail.
// An external client must see either the complete cycle or a working
// predecessor. Check all 4 client positions and 8 subsets of direct waits.
func TestPMSUsableProvider(t *testing.T) {
	for _, api := range []string{"7", "8", "9"} {
		t.Run(api, func(t *testing.T) {
			for _, old := range []bool{false, true} {
				for _, tc := range []struct {
					expr     string
					fallback bool
				}{
					{"cat/tool", false},
					{"cat/tool:=", false},
					{"|| ( cat/tool cat/ready )", true},
					{"|| ( cat/tool ( cat/ready cat/missing ) )", false},
				} {
					checkBootstrapPlan(t, api, old, tc.expr, tc.fallback)
				}
			}
		})
	}
}

func checkBootstrapPlan(t *testing.T, api string, old bool, expr string, fallback bool) {
	t.Helper()
	g := resolve.NewDepGraph()
	add := func(cp, version string, installed bool) *resolve.VersionInfo {
		v := g.AddVersionFromRepository(cp, version, "0", "0", installed, nil, "amd64", "test")
		v.EAPI, v.DependencyMetadataKnown = "7", true
		if installed {
			v.InstalledEAPI = "7"
		}
		return v
	}
	add("cat/ready", "1", true)
	if old {
		add("cat/tool", "0", true)
	}
	add("cat/tool", "1", false).Rdepend = "cat/middle"
	middle := add("cat/middle", "1", false)
	middle.Depend, middle.Rdepend = "=cat/tool-1", "cat/tail"
	add("cat/tail", "1", false).Depend = "=cat/tool-1 cat/middle"
	client := add("cat/client", "1", false)
	client.EAPI, client.Bdepend = api, expr
	targets := []string{"cat/tool", "cat/middle", "cat/tail", "cat/client"}
	cfg := resolve.DefaultResolveConfig()
	cfg.Update = true
	result, err := resolve.Resolve(g, targets, cfg)
	if err != nil || !result.Verified || len(result.Install) != 4 {
		t.Fatalf("resolve %s: %v %+v", expr, err, result)
	}
	f, p, err := Freeze(g, result, Options{Targets: targets, DomainsAliasToRoot: true})
	if err != nil {
		t.Fatal(err)
	}
	if replay := planvalidate.ValidatePlanImpact(f, p); !replay.Valid {
		t.Fatalf("generated %s: %+v", expr, replay)
	}
	for i, cp := range targets {
		if result.Install[i].Atom.CP() != cp {
			t.Fatalf("%s: unexpected order at %d: %s", expr, i, result.Install[i].Atom.CP())
		}
	}
	for position := 0; position <= 3; position++ {
		for mask := 0; mask < 8; mask++ {
			steps, plan := bootstrapSchedule(result.Install, p, position, mask)
			want := fallback || bootstrapSafe(position, mask, old)
			got, err := resolve.VerifyTransaction(g, steps, nil, cfg)
			if err != nil {
				t.Fatal(err)
			}
			if got.Verified != want || !want && !strings.Contains(strings.Join(got.Conflicts, " "), "BDEPEND") {
				t.Errorf("%s old=%v position=%d waits=%03b: want %t, got %v", expr, old, position, mask, want, got.Conflicts)
			}
			replay := planvalidate.ValidatePlanImpact(f, plan)
			if replay.Valid != want || !want && !slices.ContainsFunc(replay.Violations, func(issue planvalidate.Violation) bool {
				return issue.Kind == "phase-order" && issue.DependencyClass == "BDEPEND"
			}) {
				t.Errorf("replay %s old=%v position=%d waits=%03b: want %t, got %v", expr, old, position, mask, want, replay.Violations)
			}
		}
	}
}

// A set bit orders the client and that chain member in display order.
func bootstrapSchedule(original []resolve.PkgAction, plan planvalidate.Plan, position, mask int) ([]resolve.PkgAction, planvalidate.Plan) {
	steps := slices.Insert(slices.Clone(original[:3]), position, original[3])
	plan.Actions = slices.Insert(slices.Clone(plan.Actions[:3]), position, plan.Actions[3])
	for i := range steps {
		steps[i].Prerequisites = nil
		plan.Actions[i].Prerequisites = nil
	}
	wait := func(a, b int) {
		steps[b].Prerequisites = append(steps[b].Prerequisites, resolve.ActionIdentity(steps[a]))
		plan.Actions[b].Prerequisites = append(plan.Actions[b].Prerequisites, plan.Actions[a].ID)
	}
	previous := -1
	for member := 0; member < 3; member++ {
		i := member
		if i >= position {
			i++
		}
		if previous >= 0 {
			wait(previous, i)
		}
		previous = i
		if mask&(1<<member) != 0 {
			wait(min(i, position), max(i, position))
		}
	}
	return steps, plan
}

// Independently enumerate every possible number of commits when the
// client starts. Each wait must put the same member on the same side.
func bootstrapSafe(position, mask int, old bool) bool {
	for committed := 0; committed < 3; committed++ {
		if committed == 0 && old {
			continue
		}
		possible := true
		for member := 0; member < 3; member++ {
			if mask&(1<<member) != 0 && (member < committed) != (member < position) {
				possible = false
			}
		}
		if possible {
			return false
		}
	}
	return true // after all three commits the tool is always usable
}
