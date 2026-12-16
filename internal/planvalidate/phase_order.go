package planvalidate

import (
	"slices"

	"github.com/airencracken/arise/internal/atom"
)

// Check positive dependencies against scheduler barriers independently of
// the resolver. A provider in the final ROOT might still be queued when
// another worker enters pkg_setup or pkg_preinst (PMS 8.1).
type phaseTransitions struct {
	fixture   *Fixture
	actions   []Action
	positions map[string]int
	incoming  map[string]int
	old       map[string]Package
	cycles    map[string][]Edge
}

func indexPhaseTransitions(f *Fixture, actions []Action) *phaseTransitions {
	if len(actions) == 0 {
		return nil
	}
	t := &phaseTransitions{fixture: f, actions: actions, positions: make(map[string]int), incoming: make(map[string]int)}
	for i, a := range actions {
		if a.Kind != ActionInstall {
			continue
		}
		t.incoming[packageIdentity(a.Package)] = i
		if a.ID != "" {
			t.positions[a.ID] = i
		}
	}
	return t
}

func (t *phaseTransitions) precedes(provider, owner int) bool {
	if provider >= owner {
		return false
	}
	id := t.actions[provider].ID
	if id == "" {
		return false
	}
	if slices.Contains(t.actions[owner].Prerequisites, id) {
		return true
	}
	seen := map[int]bool{}
	stack := []int{owner}
	for len(stack) > 0 {
		i := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[i] {
			continue
		}
		seen[i] = true
		for _, required := range t.actions[i].Prerequisites {
			j, ok := t.positions[required]
			if !ok || j >= i {
				continue
			}
			if j == provider {
				return true
			}
			if j > provider {
				stack = append(stack, j)
			}
		}
	}
	return false
}

// If both versions in a slot satisfy the same requirement, an upgrade
// need not finish first. Use the installed flags, not the proposed flags.
func (t *phaseTransitions) priorMatches(provider int, need *atom.Atom, owner *Package) bool {
	a := t.actions[provider]
	if a.Replaces == "" {
		return false
	}
	if t.old == nil {
		t.old = make(map[string]Package)
		for _, p := range t.fixture.Installed {
			t.old[p.CPV] = p
		}
	}
	old, ok := t.old[a.Replaces]
	if !ok || old.Slot != a.Package.Slot {
		return false
	}
	if need.SlotOp == atom.SlotOpEq && atom.EffectiveSubslot(old.Slot, old.Subslot) != atom.EffectiveSubslot(a.Package.Slot, a.Package.Subslot) {
		return false
	}
	v, err := parseCPV(old.CPV)
	return err == nil && matches(v, old, need) && useDependenciesMatch(old, need.UseFlags, owner)
}

// Derive the EAPI 7 runtime-cycle exception from dependency expressions,
// never from the very prerequisite list being audited. Ignore PDEPEND,
// inactive branches, binary build tools and separate build roots.
func (t *phaseTransitions) runtimeCycle(state packageState, from, to string) bool {
	if t.cycles == nil {
		t.cycles = map[string][]Edge{}
		state.order = nil
		state.phaseClass = ""
		state.before = nil
		graph := installedGraph{state: state, ids: map[string]*atom.Atom{}, edges: t.cycles}
		for _, group := range state.byCP {
			for _, pkg := range group {
				id, err := parseCPV(pkg.CPV)
				if err != nil {
					return false
				}
				graph.ids[pkg.CPV] = id
			}
		}
		for _, i := range t.incoming {
			p := t.actions[i].Package
			fields := map[string]string{"RDEPEND": p.Dependencies["RDEPEND"]}
			for _, class := range []string{"DEPEND", "BDEPEND", "IDEPEND"} {
				if p.MergeType == "binary" && class != "IDEPEND" {
					continue
				}
				if root, ok := dependencyDomainState(*t.fixture, class, p.EAPI, state); ok && !root.separateRoot {
					fields[class] = p.Dependencies[class]
				}
			}
			p.Dependencies = fields
			if err := graph.add(p); err != nil {
				return false
			}
		}
	}
	seen := map[string]bool{}
	stack := []string{from}
	for len(stack) > 0 {
		cpv := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cpv == to {
			return true
		}
		if seen[cpv] {
			continue
		}
		seen[cpv] = true
		for _, edge := range t.cycles[cpv] {
			stack = append(stack, edge.To)
		}
	}
	return false
}

func (state packageState) available(need *atom.Atom, owner *Package, provider Package) bool {
	if state.departure != nil {
		return state.departure.survives(provider, need, owner)
	}
	if state.phaseClass == "" || state.order == nil {
		return true
	}
	t := state.order
	i, changes := t.incoming[packageIdentity(provider)]
	if !changes {
		return true
	}
	j, installing := t.incoming[packageIdentity(*owner)]
	if !installing || t.precedes(i, j) || t.priorMatches(i, need, owner) {
		return true
	}
	return need.SlotOp != atom.SlotOpEq && owner.EAPI == "7" && state.phaseClass == "RDEPEND" && t.runtimeCycle(state, provider.CPV, owner.CPV)
}
