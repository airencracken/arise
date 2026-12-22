package planvalidate

import (
	"slices"
	"strings"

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
	incoming map[string][]int
	removed  map[string][]int
	rank     map[string]int
	owner    int
	record   *[]int
	until    []int
	relaxed  bool // the old owner may lose a provider that must be replaced first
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
	if !changes || i == d.owner || d.retiredBy(owner.CPV, i, -1) || d.relaxed && d.order.precedes(i, d.owner) {
		return true
	}
	if d.record != nil {
		*d.record = append(*d.record, i)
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
	if t == nil || t.fixture.Request.PartialMode == "nodeps" {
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
	if len(d.replaced)+len(d.rank) == 0 {
		return
	}
	var before packageState
	for _, old := range t.fixture.Installed {
		i, leaves := d.replaced[old.CPV]
		if rank, ok := d.rank[old.CPV]; ok {
			i, leaves = rank, true
		}
		raw := old.Dependencies["RDEPEND"]
		if !leaves || raw == "" || !eapi.Lookup(old.EAPI).Executable {
			continue
		}
		if (old.NoRemovalHooks || len(d.replaced)+len(d.rank) == 1) && !strings.Contains(raw, "!!") {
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
		_, unmerged := d.rank[old.CPV]
		d.relaxed = t.fixture.Request.portageOrder() && !unmerged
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
		if depstring.InactiveChoice(n, owner.Use) {
			return
		}
		children = n.Children
	default:
		if owner.NoRemovalHooks && !strings.Contains(node.String(), "!!") {
			return
		}
		var issues []Violation
		if !validateNode(node, owner, during, &issues) && validateNode(node, owner, before, &issues) && !continuousAlternative(node, owner, during) {
			v := violation("removal-phase-order", owner.CPV, node.String(), owner.CPV, "RDEPEND may disappear before pkg_prerm or pkg_postrm finishes")
			v.DependencyClass = "RDEPEND"
			*violations = append(*violations, v)
		}
	}
	for _, child := range children {
		checkRemovalNode(child, owner, before, during, violations)
	}
}

// The commit lock covers both removal hooks. Check the expression on
// both sides of the earliest replacement of any old witness. Never count
// a staged replacement or infer a prerequisite from display order.
func continuousAlternative(node depstring.DepNode, owner Package, state packageState) bool {
	if _, choice := node.(*depstring.AnyOfGroup); !choice {
		return false
	}
	d := *state.departure
	if _, removed := d.rank[owner.CPV]; removed {
		return false
	}
	state.departure = &d
	var issues []Violation
	var retiring []int
	d.record = &retiring
	if !validateNode(node, owner, state, &issues) || len(retiring) == 0 {
		return false
	}
	d.record, d.until = nil, retiring
	return validateNode(node, owner, state, &issues)
}

// Check incoming providers separately from the installed snapshot. A
// positive atom needs a guaranteed earlier commit. A strong blocker needs
// a guarantee in the opposite direction, even for parallel builds.
func (d *departureState) incomingMatch(need *atom.Atom, owner *Package, block bool) bool {
	if _, unmerge := d.rank[owner.CPV]; unmerge && !block {
		return false
	}
	if d.incoming == nil {
		d.incoming = map[string][]int{}
		for i, a := range d.order.actions {
			if a.Kind == ActionInstall {
				cp := cpFromPackage(a.Package.CPV)
				d.incoming[cp] = append(d.incoming[cp], i)
			}
		}
	}
	for _, i := range d.incoming[need.CP()] {
		p := d.order.actions[i].Package
		id, err := parseCPV(p.CPV)
		if err != nil || !matches(id, p, need) || !useDependenciesMatch(p, need.UseFlags, owner) {
			continue
		}
		if block && !d.retiredBy(owner.CPV, i, -1) || !block && d.arrived(i) {
			return true
		}
	}
	return false
}

func (d *departureState) arrived(i int) bool {
	if i == d.owner {
		return false
	}
	if d.order.precedes(i, d.owner) {
		return true
	}
	for _, at := range d.until {
		if !d.order.precedes(i, at) {
			return false
		}
	}
	return len(d.until) > 0
}
