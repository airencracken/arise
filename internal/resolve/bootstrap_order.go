package resolve

import (
	"sort"

	"github.com/airencracken/arise/internal/atom"
)

// Compute these edges once for the entire transaction. A build edge is
// required if any constraint on that provider needs the new version.
type buildOrder struct {
	out      map[int][]int
	required map[[2]int]bool
}

func (r *resolver) installedBuildProvider(action PkgAction, need *atom.Atom) bool {
	node := r.graph.Packages[action.Atom.CP()]
	if node == nil || normalizedActionDomain(action.Domain) != DomainROOT {
		return false
	}
	old := node.GetInstalledVersionForSlot(action.Slot)
	return old != nil && versionAtomMatches(node.Atom, need, old, installedFlags(old))
}

// Within a runtime cycle prefer the complete build order. If that stalls,
// break only edges whose old providers satisfy the build whenever possible.
// The normal final-state and independent build-order checks still apply.
func (b *buildOrder) order(component []int) []int {
	sort.Ints(component)
	remaining := make(map[int]bool, len(component))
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
		chosen := -1
		for _, member := range component {
			if !remaining[member] {
				continue
			}
			if degree[member] == 0 {
				chosen = member
				break
			}
			if chosen < 0 || required[member] < required[chosen] {
				chosen = member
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
