package resolve

import (
	"fmt"
	"slices"
)

// OrderUninstalls returns the exact installed actions in an executable
// order. Preserve the requested order wherever possible and respect ELF
// consumers even when no runtime dependency was recorded.
func OrderUninstalls(g *DepGraph, removals []PkgAction, consumers map[string][]string) ([]PkgAction, error) {
	ordered := slices.Clone(removals)
	positions := make(map[string]int, len(ordered))
	for i := range ordered {
		a := &ordered[i]
		if err := completeRemovalIdentity(g, a); err != nil {
			return nil, err
		}
		id := a.Atom.CPV()
		if _, dup := positions[id]; dup {
			return nil, fmt.Errorf("duplicate package %s", id)
		}
		positions[id] = i
	}
	r := resolver{graph: g}
	d := r.departures(nil, ordered, nil)
	after := map[int][]int{}
	for i, a := range ordered {
		for _, cpv := range consumers[a.Atom.CPV()] {
			j, ok := positions[cpv]
			if !ok {
				return nil, fmt.Errorf("%s supplies shared libraries required by installed package %s outside the removal plan", a.Atom.CPV(), cpv)
			}
			if j == i {
				return nil, fmt.Errorf("cyclic shared library dependency on %s", cpv)
			}
			after[j] = append(after[j], i)
		}
	}
	return d.ordered(after)
}

type removalNeed struct {
	owner departingPackage
	dep   *DepAtom
}

func addRequester(a *PkgAction, cp string) {
	if !slices.Contains(a.RemovalBefore, cp) {
		a.RemovalBefore = append(slices.Clone(a.RemovalBefore), cp)
		slices.Sort(a.RemovalBefore)
	}
}

// Build the order backwards. Every package already placed stays available
// through the hooks of the next candidate. Re-evaluate complete alternatives
// against this set instead of committing to a branch that creates a cycle.
func (d *departureCheck) ordered(after map[int][]int) ([]PkgAction, error) {
	if len(d.needs)+len(after) == 0 {
		return d.removals, nil
	}
	n := len(d.removals)
	pending := make([]int, n, 2*n)
	d.placed = make([]bool, n)
	out := make([]PkgAction, n)
	for i := range pending {
		pending[i] = n - 1 - i
	}
	// Retry a blocked consumer only when a possible provider of its
	// first unmet requirement is placed. An alternative may wake more
	// than once, so enqueue each consumer at most once per attempt.
	waiting := make([][]int, n)
	blocked := make([]bool, n)
	next := n
	for head := 0; head < len(pending); head++ {
		index := pending[head]
		if !d.place(index, after[index]) {
			blocked[index] = true
			for _, rank := range d.missing {
				waiting[rank] = append(waiting[rank], index)
			}
			continue
		}
		next--
		out[next] = d.removals[index]
		d.placed[index] = true
		for _, consumer := range waiting[index] {
			if blocked[consumer] {
				blocked[consumer] = false
				pending = append(pending, consumer)
			}
		}
	}
	if next > 0 {
		index := slices.Index(blocked, true)
		return nil, fmt.Errorf("cyclic removal order at %s: cannot keep providers available through pkg_postrm", d.removals[index].Atom.CPV())
	}
	return out, nil
}

func (d *departureCheck) place(index int, after []int) bool {
	for _, provider := range after {
		if !d.placed[provider] {
			d.missing = append(d.missing[:0], provider)
			return false
		}
	}
	needs := d.needs[index]
	if len(needs) == 0 {
		return true
	}
	p := needs[0].owner
	d.current, d.owner, d.flags = p.old, p.index, installedFlags(p.old)
	var waits []int
	for _, need := range needs {
		d.missing = d.missing[:0]
		w, ok := d.option([]*DepAtom{need.dep}, d.provider)
		if !ok {
			return false
		}
		waits = append(waits, w...)
	}
	for _, provider := range waits {
		if provider >= len(d.actions) {
			d.inheritDeadline(index, provider-len(d.actions))
		} else {
			// A blocker can leave at a provider replacement's own commit.
			addRequester(&d.removals[index], d.actions[provider].Atom.CP())
		}
	}
	return true
}

// Any requester can reach the mutation lock first. Propagate each
// provider's earliest deadline back through the chain of consumers.
func (d *departureCheck) inheritDeadline(consumer, provider int) {
	client, lib := &d.removals[consumer], d.removals[provider]
	for _, cp := range lib.RemovalBefore {
		addRequester(client, cp)
	}
	for i := range d.actions {
		a := &d.actions[i]
		if slices.Contains(a.BeforeBuildRemovals, ActionIdentity(lib)) && !slices.Contains(a.BeforeBuildRemovals, ActionIdentity(*client)) {
			a.BeforeBuildRemovals = append(slices.Clone(a.BeforeBuildRemovals), ActionIdentity(*client))
			slices.Sort(a.BeforeBuildRemovals)
		}
	}
}

func (r *resolver) planDepartures(actions []PkgAction) []PkgAction {
	removals := mapToSlice(r.toUninstall)
	d := r.departures(actions, removals, nil)
	ordered, err := d.ordered(nil)
	if err != nil {
		r.conflicts = append(r.conflicts, err.Error())
		return removals
	}
	// A consumer may have inherited another requester's deadline.
	// Only now can we decide which jobs must wait for each replacement.
	if len(d.upgrades) > 0 && len(d.needs) > 0 {
		for old, i := range d.rank {
			d.removed[old] = d.requesters(d.removals[i])
		}
	}
	for _, choices := range []bool{false, true} {
		d.fixed, d.choices = !choices, choices
		for _, p := range d.upgrades {
			d.check(p)
		}
	}
	return ordered
}
