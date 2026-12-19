package planvalidate

import "slices"

type WorldGroup struct {
	Direct    int
	Exclusive []string
}

// WorldCosts groups installed world selections without recorded consumers
// with the dependencies exclusive to each one. Account for every installed
// alternative and matching slot, even on a root with inconsistent USE flags.
// This is an attribution report, never a removal plan.
func WorldCosts(installed []Package, world, system []string, elf map[string][]string) (map[string]WorldGroup, error) {
	g, err := newCleanupGraph(installed, nil, true)
	if err != nil {
		return nil, err
	}
	protected := map[string]bool{}
	roots := map[string]bool{}
	if err := g.protect(world, "world", func(id, _ string) {
		roots[id], protected[id] = true, true
	}); err != nil {
		return nil, err
	}
	if err := g.protect(system, "system", func(id, _ string) {
		delete(roots, id)
		protected[id] = true
	}); err != nil {
		return nil, err
	}
	for provider, consumers := range elf {
		for _, id := range consumers {
			if id != provider {
				g.providers[id] = append(g.providers[id], provider)
			}
		}
	}
	users := map[string]int{}
	for id, deps := range g.providers {
		slices.Sort(deps)
		g.providers[id] = slices.Compact(deps)
		for _, dep := range g.providers[id] {
			users[dep]++
		}
	}
	result := map[string]WorldGroup{}
	for id := range roots {
		if users[id] == 0 {
			result[id] = WorldGroup{Direct: len(g.providers[id]), Exclusive: exclusiveDeps(id, g.providers, users, protected)}
		}
	}
	return result, nil
}

// Only follow an edge once every consumer is in the same group. This leaves
// shared subtrees and cycles unattributed, and counts diamonds once.
func exclusiveDeps(root string, edges map[string][]string, users map[string]int, protected map[string]bool) []string {
	seen := map[string]int{}
	queue := []string{root}
	for i := 0; i < len(queue); i++ {
		for _, dep := range edges[queue[i]] {
			seen[dep]++
			if !protected[dep] && seen[dep] == users[dep] {
				queue = append(queue, dep)
			}
		}
	}
	slices.Sort(queue[1:])
	return queue[1:]
}
