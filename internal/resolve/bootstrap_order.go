package resolve

import (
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
	node := r.installedNode(action.Atom.CP(), DomainROOT)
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
func (b *buildOrder) order(component []int) []int {
	sort.Ints(component)
	remaining := make(map[int]bool, len(component))
	blocked := make(map[int][]int)
	if len(b.phases.r.blockOrder)+len(b.phases.r.departureOrder) > 0 {
		local := make(map[string]int, len(component))
		for _, i := range component {
			local[ActionIdentity(b.phases.actions[i])] = i
		}
		for id, after := range local {
			for _, orders := range []map[string][]string{b.phases.r.blockOrder, b.phases.r.departureOrder} {
				for _, pre := range orders[id] {
					if before, ok := local[pre]; ok {
						blocked[after] = append(blocked[after], before)
					}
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
	ordered := make([]int, 0, len(component))
	for len(remaining) > 0 {
		chosen, best := -1, 3
		for _, member := range component {
			if !remaining[member] {
				continue
			}
			score, _ := b.phases.readiness(member, func(i int) bool { return !remaining[i] })
			for _, before := range blocked[member] {
				if remaining[before] {
					score = 2
					break
				}
			}
			if score == 0 && degree[member] == 0 {
				chosen = member
				break
			}
			if score < best || score == best && required[member] < required[chosen] {
				chosen, best = member, score
			}
		}
		delete(remaining, chosen)
		ordered = append(ordered, chosen)
		for _, after := range b.out[chosen] {
			if remaining[after] {
				degree[after]--
				if b.required[[2]int{chosen, after}] {
					required[after]--
				}
			}
		}
	}
	return ordered
}
