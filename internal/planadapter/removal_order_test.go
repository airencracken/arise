package planadapter

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/resolve"
)

// upgrade is a package moving from version 1 to 2 in place.
type upgrade struct{ eapi, old, run, build string }

type upgradeSet struct {
	t       testing.TB
	g       *resolve.DepGraph
	targets []string
	cfg     resolve.ResolveConfig
	recipe  []upgrade
}

func newUpgradeSet(t testing.TB, mode resolve.Strictness, recipe []upgrade) *upgradeSet {
	s := &upgradeSet{t: t, g: resolve.NewDepGraph(), cfg: resolve.DefaultResolveConfig(), recipe: recipe}
	s.cfg.Update, s.cfg.Strictness = true, mode
	for i, u := range recipe {
		s.add(upgradeName(i), u)
	}
	return s
}

func (s *upgradeSet) add(cp string, u upgrade) {
	old := s.g.AddVersionFromRepository(cp, "1", "0", "1", true, nil, "amd64", "test")
	old.InstalledEAPI, old.InstalledDepsKnown, old.InstalledRdepend = "8", true, u.old
	next := s.g.AddVersionFromRepository(cp, "2", "0", "2", false, nil, "amd64", "test")
	next.EAPI, next.DependencyMetadataKnown, next.Rdepend, next.Depend = u.eapi, true, u.run, u.build
	s.targets = append(s.targets, "="+cp+"-2")
}

func upgradeName(i int) string { return "cat/" + string(rune('a'+i)) }

// audit replays a plan in the resolver and in the independent validator.
// They must agree. It returns the verdict and the number of hook warnings.
func (s *upgradeSet) audit(steps []resolve.PkgAction) (bool, int) {
	s.t.Helper()
	replay, err := resolve.VerifyTransaction(s.g, steps, nil, s.cfg)
	if err != nil {
		s.t.Fatal(err)
	}
	f, p, err := Freeze(s.g, replay, Options{Strictness: s.cfg.Strictness, Targets: s.targets, DomainsAliasToRoot: true})
	if err != nil {
		s.t.Fatal(err)
	}
	if check := planvalidate.ValidatePlanImpact(f, p); check.Valid != replay.Verified {
		var order []string
		for _, a := range steps {
			order = append(order, a.Atom.CP())
		}
		s.t.Errorf("%s: %q in order %v: resolver %v %v, validator %v %v", s.cfg.Strictness, s.recipe, order, replay.Verified, replay.Conflicts, check.Valid, check.Violations)
	}
	return replay.Verified, hookWarnings(replay)
}

func hookWarnings(r *resolve.ResolveResult) int {
	count := 0
	for _, w := range r.Warnings {
		if strings.HasPrefix(w, resolve.RemovalWarningPrefix) {
			count++
		}
	}
	return count
}

// serial runs the actions one at a time in the order of the given letters.
func serial(actions []resolve.PkgAction, order string) []resolve.PkgAction {
	var steps []resolve.PkgAction
	for _, name := range order {
		i := slices.IndexFunc(actions, func(a resolve.PkgAction) bool { return a.Atom.CP() == "cat/"+string(name) })
		a := actions[i]
		a.Prerequisites = nil
		if len(steps) > 0 {
			a.Prerequisites = []string{resolve.ActionIdentity(steps[len(steps)-1])}
		}
		steps = append(steps, a)
	}
	return steps
}

func serialOrders(n int) []string {
	orders := []string{""}
	for range n {
		var longer []string
		for _, prefix := range orders {
			for i := range n {
				if name := string(rune('a' + i)); !strings.Contains(prefix, name) {
					longer = append(longer, prefix+name)
				}
			}
		}
		orders = longer
	}
	return orders
}

func TestRemovalOrders(t *testing.T) {
	both := []resolve.Strictness{resolve.StrictnessPMS, resolve.StrictnessPortage}
	for _, tc := range []struct {
		name   string
		modes  []resolve.Strictness
		losses int
		recipe []upgrade
	}{
		// b can keep either library, but only a can wait: b builds with c-2.
		{"library that can wait", both, 0, []upgrade{{"8", "", "", ""}, {"8", "|| ( =cat/c-1 =cat/a-1 )", "", "=cat/c-2"}, {"8", "", "cat/a", ""}}},
		// c already has to go before b, so its choice must not hold back a.
		{"fixed order before choices", both, 0, []upgrade{{"8", "=cat/b-1 || ( =cat/c-1 =cat/b-1 )", "", ""}, {"8", "", "", ""}, {"7", "=cat/a-1", "", ""}}},
		{"choices that pick each other", both, 0, []upgrade{{"8", "cat/b || ( =cat/c-1 =cat/b-1 )", "cat/b", ""}, {"7", "cat/a", "", ""}, {"8", "|| ( =cat/a-1 =cat/b-1 )", "", ""}}},
		// a cannot build until c's deferred requirement on b is met.
		{"EAPI 7 deferral", []resolve.Strictness{resolve.StrictnessPortage}, 1, []upgrade{{"8", "=cat/b-1", "", "=cat/c-2"}, {"7", "", "=cat/c-2", ""}, {"7", "", "=cat/b-2", ""}}},
		// Both of b's providers look circular. The build edge a -> d
		// and the old hook wait d -> b rule out keeping a, but c can wait.
		{"overlapping runtime cycles", []resolve.Strictness{resolve.StrictnessPortage}, 0, []upgrade{
			{"7", "", "=cat/b-2 =cat/d-2", ""},
			{"7", "|| ( =cat/a-1 =cat/c-1 ) || ( =cat/c-1 =cat/a-1 ) cat/d", "=cat/a-2 =cat/c-2", ""},
			{"7", "", "=cat/d-2", ""},
			{"8", "|| ( =cat/b-1 =cat/a-1 ) =cat/c-1", "|| ( =cat/c-2 =cat/a-1 )", "=cat/a-2"},
		}},
		// A's fixed wait already covers its choice. Reconsidering it
		// after C loses its provider can incorrectly delay D past C.
		{"fixed wait covers a flexible choice", []resolve.Strictness{resolve.StrictnessPortage}, 1, []upgrade{
			{"8", "=cat/b-1 || ( =cat/d-1 =cat/b-1 )", "=cat/b-2 =cat/c-2", ""},
			{"7", "|| ( =cat/a-1 =cat/c-1 ) =cat/c-1", "=cat/a-2", ""},
			{"8", "|| ( =cat/a-1 =cat/b-1 )", "cat/a =cat/b-2", ""},
			{"8", "cat/a =cat/c-1", "cat/b", ""},
		}},
		// A cannot keep its old provider. Its requested wait must not
		// force C ahead of D, which can still keep C until its hooks finish.
		{"unavoidable loss leaves another choice", []resolve.Strictness{resolve.StrictnessPortage}, 1, []upgrade{
			{"8", "|| ( =cat/b-1 =cat/d-1 ) cat/c", "", "=cat/c-2 =cat/d-2"},
			{"8", "=cat/c-1 =cat/d-1", "=cat/a-2 cat/c cat/d", ""},
			{"8", "cat/b", "cat/b", ""},
			{"8", "|| ( =cat/b-1 =cat/c-1 )", "cat/c", ""},
		}},
		// Saving b's hooks first would cost c its own.
		{"one of two losses", []resolve.Strictness{resolve.StrictnessPortage}, 1, []upgrade{
			{"8", "cat/c cat/d", "cat/b", "=cat/e-2"}, {"8", "=cat/e-1", "=cat/a-2", ""}, {"8", "=cat/a-1", "cat/b =cat/d-2", ""},
			{"8", "=cat/a-1 cat/e", "", "=cat/e-2"}, {"8", "cat/a cat/d", "cat/a", ""},
		}},
	} {
		for _, mode := range tc.modes {
			t.Run(tc.name+"/"+string(mode), func(t *testing.T) {
				s := newUpgradeSet(t, mode, tc.recipe)
				r, err := resolve.Resolve(s.g, s.targets, s.cfg)
				if err != nil || !r.Verified || len(r.Install) != len(tc.recipe) || hookWarnings(r) != tc.losses {
					t.Fatalf("%v %v %v", err, r.Conflicts, r.Warnings)
				}
				if ok, losses := s.audit(r.Install); !ok || losses != tc.losses {
					t.Errorf("replay: %v, %d losses", ok, losses)
				}
			})
		}
	}
}

// c can go before a and keep its library. Neither checker may excuse the
// loss because of the order in which the plan lists the packages.
func TestAvoidableLossIsRefused(t *testing.T) {
	s := newUpgradeSet(t, resolve.StrictnessPortage, []upgrade{
		{"7", "cat/c", "cat/c", ""}, {"7", "cat/a =cat/c-1", "cat/d", ""},
		{"8", "=cat/a-1", "=cat/a-2 =cat/d-2", ""}, {"7", "=cat/a-1", "=cat/c-2", "=cat/a-2"},
	})
	r, err := resolve.Resolve(s.g, s.targets, s.cfg)
	if err != nil || len(r.Install) != 4 {
		t.Fatalf("%v %+v", err, r)
	}
	for _, order := range serialOrders(4) {
		if ok, _ := s.audit(serial(r.Install, order)); ok != (order == "bcad") {
			t.Errorf("%s: accepted %v", order, ok)
		}
	}
}

// Compare the resolver and the validator on every serial order of small
// random upgrades, and the generated plan with the best of those orders.
func TestRandomRemovalOrders(t *testing.T) {
	rng := rand.New(rand.NewSource(11))
	verified, warned, missed := 0, 0, 0
	for range 700 {
		recipe := randomUpgrades(rng)
		for _, mode := range []resolve.Strictness{resolve.StrictnessPMS, resolve.StrictnessPortage} {
			s := newUpgradeSet(t, mode, recipe)
			r, err := resolve.Resolve(s.g, s.targets, s.cfg)
			if err != nil {
				continue // the final versions conflict in any order
			}
			if r.Verified {
				verified++
				if ok, _ := s.audit(r.Install); !ok {
					t.Errorf("%s: generated plan rejected: %q", mode, recipe)
				}
			}
			losses := hookWarnings(r)
			if losses > 0 {
				warned++
			}
			possible, clean := "", ""
			for _, order := range serialOrders(len(recipe)) {
				if ok, n := s.audit(serial(r.Install, order)); ok {
					possible = order
					if n == 0 {
						clean = order
					}
				}
			}
			if r.Verified && losses > 0 && clean != "" {
				t.Errorf("%s: %q can run as %s without %v", mode, recipe, clean, r.Warnings)
			}
			if !r.Verified && possible != "" {
				missed++
				t.Logf("%s: %q refused, but %s works", mode, recipe, possible)
			}
		}
	}
	// Choosing among several alternatives at once is a heuristic. Refusing
	// a rare solvable plan is safe, but it must stay rare.
	if missed > 3 || verified < 500 || warned < 100 {
		t.Errorf("%d verified, %d with hook warnings, %d solvable plans refused", verified, warned, missed)
	}
}

func randomUpgrades(rng *rand.Rand) []upgrade {
	recipe := make([]upgrade, 2+rng.Intn(3))
	for i := range recipe {
		u := &recipe[i]
		u.eapi = []string{"7", "8"}[rng.Intn(2)]
		for j := range recipe {
			if i == j {
				continue
			}
			name, k := upgradeName(j), rng.Intn(len(recipe))
			other, choice := upgradeName(k), k != i && k != j
			switch rng.Intn(8) {
			case 0, 1:
				u.old += " =" + name + "-1"
			case 2:
				u.old += " " + name
			case 3:
				if choice {
					u.old += " || ( =" + name + "-1 =" + other + "-1 )"
				}
			}
			switch rng.Intn(9) {
			case 0, 1:
				u.run += " =" + name + "-2"
			case 2:
				u.run += " " + name
			case 3:
				u.build += " =" + name + "-2"
			case 4:
				if choice {
					u.run += " || ( =" + name + "-2 =" + other + "-1 )"
				}
			}
		}
	}
	return recipe
}

// D builds against A-2, so its old hooks must keep B-1. That forces
// A before B, even though B's own new recipe doesn't require A. Keep
// C-1 for B, including when two expressions list the choices differently.
func TestOverlappingRemovalChoices(t *testing.T) {
	for _, mode := range []resolve.Strictness{resolve.StrictnessPMS, resolve.StrictnessPortage} {
		for _, extra := range []string{"", " || ( <cat/c-2 <cat/a-2 )"} {
			s := newUpgradeSet(t, mode, []upgrade{
				{"8", "", "", ""},
				{"8", "|| ( =cat/a-1 =cat/c-1 )" + extra, "", ""},
				{"8", "", "", ""},
				{"8", "|| ( =cat/b-1 =cat/a-1 )", "", "=cat/a-2"},
			})
			r, err := resolve.Resolve(s.g, s.targets, s.cfg)
			if err != nil || !r.Verified || hookWarnings(r) != 0 {
				t.Errorf("%s %q: %v %v %v", mode, extra, err, r.Conflicts, r.Warnings)
				continue
			}
			if ok, n := s.audit(r.Install); !ok || n != 0 {
				t.Errorf("%s: missing provider protection", mode)
			}
			// Display order alone cannot protect B's remaining provider.
			steps := slices.Clone(r.Install)
			for i := range steps {
				if steps[i].Atom.CP() == "cat/c" {
					steps[i].Prerequisites = nil
				}
			}
			if ok, _ := s.audit(steps); ok {
				t.Errorf("%s: accepted C racing B", mode)
			}
		}
	}
}

// Hold the indirect replacement cycle constant while growing a separate
// chain of upgrades whose old and new providers are interchangeable.
func BenchmarkIndirectRemovalOrder(b *testing.B) {
	for _, size := range []int{128, 512, 1024} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			s := newUpgradeSet(b, resolve.StrictnessPortage, []upgrade{
				{"8", "=cat/b-1", "", "=cat/c-2"},
				{"8", "", "", ""},
				{"8", "", "", "=cat/b-2"},
			})
			previous := ""
			for i := range size {
				cp := fmt.Sprintf("cat/pkg%d", i)
				s.add(cp, upgrade{eapi: "8", run: previous})
				previous = cp
			}
			r, err := resolve.Resolve(s.g, s.targets, s.cfg)
			if err != nil || !r.Verified || len(r.Install) != size+3 || hookWarnings(r) != 1 {
				b.Fatalf("unexpected plan: %v %+v", err, r)
			}
			f, p, err := Freeze(s.g, r, Options{Strictness: s.cfg.Strictness, Targets: s.targets, DomainsAliasToRoot: true})
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				if check := planvalidate.ValidatePlanImpact(f, p); !check.Valid {
					b.Fatal(check.Violations)
				}
			}
		})
	}
}
