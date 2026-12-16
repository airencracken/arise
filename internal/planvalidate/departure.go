package planvalidate

import (
	"slices"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/eapi"
)

// Independently reconstruct providers that cannot disappear before the
// installed instance's pkg_prerm and pkg_postrm. A prerequisite pointing
// the other way or an unordered parallel replacement can retire the old
// provider before either hook runs.
type departureState struct {
	order    *phaseTransitions
	replaced map[string]int
	removed  map[string][]int
	rank     map[string]int
	owner    int
}

func (d *departureState) survives(old Package, need *atom.Atom, owner *Package) bool {
	if rank, removing := d.rank[old.CPV]; removing {
		if old.CPV == owner.CPV {
			return true
		}
		triggers := d.removed[old.CPV]
		if len(triggers) == 0 {
			return d.owner < rank
		}
		for _, i := range triggers {
			if !d.retiredBy(owner.CPV, i, rank) {
				return false
			}
		}
		return true
	}
	i, changes := d.replaced[old.CPV]
	if !changes || i == d.owner || d.retiredBy(owner.CPV, i, -1) {
		return true
	}
	next := d.order.actions[i].Package
	id, err := parseCPV(next.CPV)
	return err == nil && matches(id, next, need) && useDependenciesMatch(next, need.UseFlags, owner)
}

// Each requester can reach the mutation lock first. For unmerges at
// the same requester, the executor runs the early subset in list order,
// then the remaining subset in list order at commit.
func (d *departureState) retiredBy(cpv string, requester, provider int) bool {
	index, unmerge := d.rank[cpv]
	if !unmerge {
		return d.order.precedes(d.owner, requester)
	}
	for _, at := range d.removed[cpv] {
		if d.order.precedes(at, requester) {
			return true
		}
		if at != requester {
			continue
		}
		if provider < 0 {
			return true
		}
		early := d.order.actions[at].BeforeBuildRemovals
		first := slices.Contains(early, d.order.actions[index].ID)
		second := slices.Contains(early, d.order.actions[provider].ID)
		if first && !second || first == second && index < provider {
			return true
		}
	}
	return false
}

func (t *phaseTransitions) checkDepartures(violations *[]Violation) {
	if t == nil || len(t.actions) < 2 || t.fixture.Request.PartialMode == "nodeps" {
		return
	}
	d := departureState{order: t, replaced: map[string]int{}, removed: map[string][]int{}, rank: map[string]int{}}
	for i, a := range t.actions {
		if a.Kind == ActionRemove {
			d.rank[a.Package.CPV] = i
			for j, step := range t.actions {
				if step.Kind == ActionInstall && slices.Contains(a.RemovalBefore, cpFromPackage(step.Package.CPV)) {
					d.removed[a.Package.CPV] = append(d.removed[a.Package.CPV], j)
				}
			}
		}
		if a.Kind != ActionInstall {
			continue
		}
		if a.Replaces != "" {
			d.replaced[a.Replaces] = i
		}
		if a.AlsoReplacesSlot != "" {
			d.replaced[a.Package.CPV] = i
		}
	}
	if len(d.replaced)+len(d.rank) < 2 {
		return
	}
	var before packageState
	for _, old := range t.fixture.Installed {
		i, leaves := d.replaced[old.CPV]
		if rank, ok := d.rank[old.CPV]; ok {
			i, leaves = rank, true
		}
		raw := old.Dependencies["RDEPEND"]
		if !leaves || old.NoRemovalHooks || raw == "" || !eapi.Lookup(old.EAPI).Executable {
			continue
		}
		node, err := depstring.Parse(raw)
		if err != nil {
			*violations = append(*violations, violation("invalid-removal-dependency", old.CPV, raw, old.CPV, err.Error()))
			continue
		}
		if before.byCP == nil {
			before = newPackageState(t.fixture.Installed)
		}
		d.owner = i
		during := before
		during.departure = &d
		checkRemovalNode(node, old, before, during, violations)
	}
}

// Check each active requirement separately. A pre-existing broken atom
// cannot hide the loss of a second provider, or prevent its own repair.
func checkRemovalNode(node depstring.DepNode, owner Package, before, during packageState, violations *[]Violation) {
	var children []depstring.DepNode
	switch n := node.(type) {
	case *depstring.AllOfGroup:
		children = n.Children
	case *depstring.UseConditional:
		if !activeOption(n, owner.Use) {
			return
		}
		children = n.Children
	default:
		var issues []Violation
		if !validateNode(node, owner, during, &issues) && validateNode(node, owner, before, &issues) {
			v := violation("removal-phase-order", owner.CPV, node.String(), owner.CPV, "RDEPEND may disappear before pkg_prerm or pkg_postrm finishes")
			v.DependencyClass = "RDEPEND"
			*violations = append(*violations, v)
		}
	}
	for _, child := range children {
		checkRemovalNode(child, owner, before, during, violations)
	}
}
