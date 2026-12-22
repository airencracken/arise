package resolve

import (
	"slices"
	"sort"

	"github.com/airencracken/arise/internal/atom"
)

// Compute these edges once for the entire transaction. A build edge is
// required if any constraint on that provider needs the new version.
type buildOrder struct {
	phases   *phaseOrder
	out      map[int][]int
	required map[[2]int]bool
}

func (r *resolver) installedBuildProvider(action PkgAction, need *atom.Atom) *VersionInfo {
	node := r.occupantNode(action.Atom.CP(), DomainROOT)
	if node == nil || normalizedActionDomain(action.Domain) != DomainROOT {
		return nil
	}
	old := node.GetInstalledVersionForSlot(action.Slot)
	// A build against the retiring ABI would immediately need a rebuild.
	if old != nil && need.SlotOp == atom.SlotOpEq && atom.EffectiveSubslot(old.Slot, old.Subslot) != atom.EffectiveSubslot(action.Slot, action.Subslot) {
		return nil
	}
	if old == nil || r.toUninstall[versionActionKey(node.Atom.CP(), old)] != nil || !versionAtomMatches(node.Atom, need, old, installedFlags(old)) {
		return nil
	}
	return old
}

// Within a runtime cycle prefer the complete build order. If that stalls,
// break only edges whose old providers satisfy the build whenever possible.
// The normal final-state and independent build-order checks still apply.
//
// Portage's policy relaxes a cycle only after the full rules find no order.
func (b *buildOrder) order(component []int) []int {
	sort.Ints(component)
	if b.phases.r.config.portageOrder() {
		b.phases.fullRules = true
		ordered, complete := b.arrange(component, false, false)
		b.phases.fullRules = false
		if complete {
			return ordered
		}
		first, complete := b.arrange(component, true, false)
		if complete {
			return first
		}
		// Deferring a dependency can leave no way to spare a later hook.
		// Accepting a forced loss before that deferral may still work.
		if ordered, complete = b.arrange(component, true, true); complete {
			return ordered
		}
		return first
	}
	ordered, _ := b.arrange(component, false, false)
	return ordered
}

// arrange reports whether each package was ready when placed, with no hook
// loss that looks avoidable. While looking for a complete order it stops at
// the first package that was not ready.
func (b *buildOrder) arrange(component []int, relaxed, lossFirst bool) ([]int, bool) {
	complete := true
	remaining := make(map[int]bool, len(component))
	blocked := make(map[int][]int)
	departing := make(map[int][]int)
	if len(b.phases.r.blockOrder)+len(b.phases.r.departureOrder) > 0 {
		local := make(map[string]int, len(component))
		for _, i := range component {
			local[ActionIdentity(b.phases.actions[i])] = i
		}
		for id, after := range local {
			for _, pre := range b.phases.r.blockOrder[id] {
				if before, ok := local[pre]; ok {
					blocked[after] = append(blocked[after], before)
				}
			}
			for _, pre := range b.phases.r.departureOrder[id] {
				before, ok := local[pre]
				if !ok {
					continue
				}
				if relaxed && !b.phases.r.firmDepartures[[2]string{pre, id}] {
					departing[after] = append(departing[after], before)
				} else {
					blocked[after] = append(blocked[after], before)
				}
			}
		}
	}
	for _, member := range component {
		remaining[member] = true
	}
	degree, required := map[int]int{}, map[int]int{}
	for _, before := range component {
		for _, after := range b.out[before] {
			if !remaining[after] {
				continue
			}
			degree[after]++
			if b.required[[2]int{before, after}] {
				required[after]++
			}
		}
	}
	// A score depends only on which providers have been placed. Refresh just
	// the members that mention the package placed last.
	watchers := b.watchers(component)
	scores := make([]int, len(b.phases.actions))
	unfinished := b.phases.unfinishedCycles(component)
	refresh := func(member int) {
		// A consumer outside the cycle can use a committed member
		// as soon as its runtime closure is ready.
		b.phases.blocked = nil
		b.phases.checkBootstrap(member, unfinished.pending, func(i, j int) bool { return !remaining[i] })
		score, _ := b.phases.readiness(member, func(i int) bool { return !remaining[i] })
		scores[member] = score
	}
	for _, member := range component {
		refresh(member)
	}
	ordered := make([]int, 0, len(component))
	// Keep the two readiness scores (ready, deferred) in that order
	// both with and without a forced provider loss. A speculative
	// loss still has to pass both audits before execution.
	const (
		forcedLoss   = 2
		unprovenLoss = 4
		notReady     = 5
	)
	var losses *departureCheck
	for len(remaining) > 0 {
		chosen, best := -1, notReady+1
		for _, member := range component {
			if !remaining[member] {
				continue
			}
			score := scores[member]
			if score == 2 || waitsFor(blocked[member], remaining) {
				score = notReady
			} else if waitsFor(departing[member], remaining) {
				// Even a deferred runtime edge (1) is preferable to
				// running removal hooks without their providers.
				score += forcedLoss
				if lossFirst || best >= forcedLoss {
					if losses == nil {
						losses = b.phases.r.departures(b.phases.actions, nil, nil)
					}
					for _, owner := range departing[member] {
						if remaining[owner] && !losses.requires(member, owner) {
							score = unprovenLoss
							break
						}
					}
				}
			}
			if lossFirst && (score == 1 || score == forcedLoss) {
				score = 1 + forcedLoss - score
			}
			if score == 0 && degree[member] == 0 {
				chosen, best = member, score
				break
			}
			if score < best || score == best && required[member] < required[chosen] {
				chosen, best = member, score
			}
		}
		if best >= unprovenLoss {
			complete = false
			if b.phases.fullRules {
				return nil, false
			}
		}
		delete(remaining, chosen)
		ordered = append(ordered, chosen)
		for _, placed := range unfinished.place(chosen, scores[chosen] == 1) {
			for _, member := range watchers[b.phases.actions[placed].Atom.CP()] {
				if remaining[member] {
					refresh(member)
				}
			}
		}
		for _, after := range b.out[chosen] {
			if remaining[after] {
				degree[after]--
				if b.required[[2]int{chosen, after}] {
					required[after]--
				}
			}
		}
	}
	b.phases.blocked = nil
	return ordered, complete
}

// Every policy can defer something, since PMS allows it for EAPI 7.
// A deferral can affect even an earlier member that used an installed
// provider. Recheck the whole committed portion until the cycle closes.
type cycleProgress struct {
	phases  *phaseOrder
	left    map[int]int
	placed  map[int][]int
	pending map[int][]int
}

func (p *phaseOrder) unfinishedCycles(component []int) *cycleProgress {
	c := &cycleProgress{phases: p, left: map[int]int{}, placed: map[int][]int{}, pending: map[int][]int{}}
	p.blocked = nil
	for _, i := range component {
		p.circular(i, i)
		c.left[p.cycles[i]]++
	}
	return c
}

// place returns the packages whose availability changed.
func (c *cycleProgress) place(i int, deferred bool) []int {
	group := c.phases.cycles[i]
	c.left[group]--
	c.placed[group] = append(c.placed[group], i)
	if !deferred && c.pending[group] == nil {
		return []int{i}
	}
	if c.left[group] > 0 {
		c.pending[group] = c.placed[group]
	} else {
		delete(c.pending, group)
	}
	return c.placed[group]
}

func waitsFor(before []int, remaining map[int]bool) bool {
	return slices.ContainsFunc(before, func(i int) bool { return remaining[i] })
}

// watchers maps each package to the members whose phase requirements could
// change when it is placed, including through an old-style virtual.
func (b *buildOrder) watchers(component []int) map[string][]int {
	result := make(map[string][]int)
	for _, member := range component {
		var atoms []*atom.Atom
		for _, e := range b.phases.needs(member) {
			if e.DepAtom != nil {
				atoms = append(atoms, e.DepAtom)
			}
			if len(e.AnyOf) > 0 {
				for _, leaf := range appendChoiceLeaves(nil, edgeAnyOfGroups(e), "") {
					if leaf.Atom != nil {
						atoms = append(atoms, leaf.Atom)
					}
				}
			}
		}
		add := func(cp string) {
			if list := result[cp]; len(list) == 0 || list[len(list)-1] != member {
				result[cp] = append(list, member)
			}
		}
		for _, a := range atoms {
			add(a.CP())
			for _, provider := range b.phases.r.graph.ProvidersOf[a.CP()] {
				add(provider)
			}
		}
	}
	return result
}
