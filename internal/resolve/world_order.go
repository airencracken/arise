package resolve

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/airencracken/arise/internal/atom"
)

type worldSlot struct{ cp, slot string }

// WorldDeferral describes the rejected part of an otherwise verified update.
// Reasons refer to the original proposal, never the executable remainder.
type WorldDeferral struct {
	Causes   map[string]string `json:"causes,omitempty"`
	Packages []string          `json:"packages"`
	Reasons  []string          `json:"reasons"`
}

func (d *WorldDeferral) Summary() string {
	return fmt.Sprintf("Partial @world update: deferred %d actions because replacement cycles would break phase dependencies: %s", len(d.Packages), strings.Join(d.Packages, ", "))
}

// InspectWorldCycles returns the rejected proposal and the installed
// consumers whose removal hooks require a departing provider. It never
// approves removals or substitutes a partial update.
func InspectWorldCycles(ctx context.Context, g *DepGraph, cfg ResolveConfig) (*ResolveResult, []string, error) {
	cfg.AllowWorldHolds = false
	cfg.inspectWorldCycles = true
	result, err := ResolveContext(ctx, g, []string{"@world"}, cfg)
	if result == nil || err != nil {
		return result, nil, err
	}
	return result, result.cycleConsumers, nil
}

// A confirmed replacement cycle can block the entire request. Keep that
// evidence separate from permission to retry or to inspect removal targets.
type worldOrderEvidence struct {
	holds     map[worldSlot]bool
	consumers []string
	cycle     bool
	subjects  map[string]bool
}

// Only an update of the entire world may retain installed versions on a
// phase conflict. Never relax an explicit request, repair, or saved plan.
func (r *resolver) worldOrderAlternatives(targets []string, roots []*atom.Atom, actions, removals []PkgAction) worldOrderEvidence {
	c := r.config
	// Empty-tree rebuilds can use cycle evidence to avoid unrelated
	// backtracking, but must never silently omit a requested rebuild.
	update := (c.AllowWorldHolds || c.inspectWorldCycles) && c.Update && c.Deep && c.CompleteGraph
	if (!update && !c.EmptyTree) || len(r.phaseFailures) == 0 || len(r.phaseFailures) != len(r.conflicts) ||
		len(targets) != 1 || targets[0] != "@world" || len(removals) != 0 ||
		c.Reinstall || c.Resume ||
		c.OnlyDeps || c.FetchOnly || c.PythonRepair != "" || c.heldSlots != nil {
		return worldOrderEvidence{}
	}

	// A cycle alone is harmless. Require an actual phase failure and
	// an old consumer's wait within the same strongly connected component.
	component, groups := stronglyConnectedPlanComponents(r.plannedOrderGraph(actions), len(actions))
	positions := make(map[string]int, len(actions))
	for i, a := range actions {
		positions[ActionIdentity(a)] = i
	}
	blocked := make(map[int][]int)
	owners := map[int]bool{}
	for provider, consumers := range r.departureOrder {
		to, ok := positions[provider]
		if !ok {
			continue
		}
		for _, consumer := range consumers {
			if from, found := positions[consumer]; found && component[from] == component[to] {
				blocked[component[to]] = append(blocked[component[to]], to)
				if !c.inspectWorldCycles {
					break
				}
				owners[from] = true
			}
		}
	}
	var providers, members []int
	seen := make(map[int]bool)
	for _, i := range r.phaseFailures {
		if i < 0 || i >= len(actions) || len(blocked[component[i]]) == 0 {
			return worldOrderEvidence{}
		}
		group := component[i]
		if !seen[group] {
			seen[group] = true
			providers = append(providers, blocked[group]...)
			members = append(members, groups[group]...)
		}
	}
	if c.inspectWorldCycles {
		var cpvs []string
		for _, i := range members {
			if !owners[i] {
				continue
			}
			a := actions[i]
			if normalizedActionDomain(a.Domain) != DomainROOT || a.InstalledVersion == "" || a.InstalledSlot != a.Slot || a.AlsoReplacesSlot != "" {
				return worldOrderEvidence{}
			}
			cpvs = append(cpvs, a.Atom.CP()+"-"+a.InstalledVersion)
		}
		sort.Strings(cpvs)
		return worldOrderEvidence{consumers: cpvs}
	}
	order := worldOrderEvidence{cycle: true, subjects: r.cycleChoices(actions, component, groups)}
	if c.EmptyTree {
		return order
	}
	held := r.holdWorldProviders(actions, providers, members)
	if len(held) == 0 || len(held) == len(actions) {
		return order
	}
	for _, root := range roots {
		for slot := range held {
			if slot.cp != root.CP() || root.Slot != "" && root.Slot != slot.slot {
				continue
			}
			node := r.installedNode(slot.cp, DomainROOT)
			if node == nil {
				return order
			}
			old := node.GetInstalledVersionForSlot(slot.slot)
			if old == nil || !versionAtomMatches(node.Atom, root, old, installedFlags(old)) {
				return order
			}
		}
	}
	order.holds = held
	return order
}

// Every failed component must be resolved. Start with the one with the
// fewest remaining choices, then recompute after each replay. Walk only
// planned parents: following every installed reverse dependency can turn
// an unrelated compiler or libc choice into a candidate for every cycle.
func (r *resolver) cycleChoices(actions []PkgAction, component []int, groups [][]int) map[string]bool {
	planned := make(map[string]bool, len(actions))
	for _, a := range actions {
		planned[a.Atom.CP()] = true
	}
	var best map[string]bool
	fewest := len(r.replayChoices) + 1
	seen := make(map[int]bool)
	for _, i := range r.phaseFailures {
		id := component[i]
		if seen[id] {
			continue
		}
		seen[id] = true
		related := make(map[string]bool)
		var queue []string
		for _, j := range groups[id] {
			cp := actions[j].Atom.CP()
			queue = append(queue, cp)
			related[cp] = true
		}
		for len(queue) > 0 {
			cp := queue[0]
			queue = queue[1:]
			for _, origin := range r.dependencyProvenance[cp] {
				if planned[origin.parent] && !related[origin.parent] {
					related[origin.parent] = true
					queue = append(queue, origin.parent)
				}
			}
		}
		count := 0
		for _, choice := range r.replayChoices {
			pos := slices.Index(choice.order, choice.chosen)
			if pos < 0 || pos+1 == len(choice.order) {
				continue
			}
			for _, cp := range choice.subjects {
				if related[cp] {
					count++
					break
				}
			}
		}
		if count < fewest {
			best, fewest = related, count
		}
		if fewest == 0 {
			break
		}
	}
	return best
}

func (r *resolver) holdWorldProviders(actions []PkgAction, providers, members []int) map[worldSlot]bool {
	held := make(map[worldSlot]bool)
	// Retain the departing providers first. Only constrain consumers
	// that really need their replacements. Rebuilds against an unchanged
	// ABI and upgrades compatible with the old libraries can still proceed.
	view := *r
	view.toInstall = maps.Clone(r.toInstall)
	hold := func(i int) bool {
		a := actions[i]
		if normalizedActionDomain(a.Domain) != DomainROOT || a.InstalledVersion == "" || a.InstalledSlot != a.Slot || a.AlsoReplacesSlot != "" {
			return false
		}
		held[worldSlot{a.Atom.CP(), a.Slot}] = true
		v, _ := r.versionForAction(&a)
		delete(view.toInstall, versionActionKey(a.Atom.CP(), v))
		return true
	}
	for _, i := range providers {
		if !hold(i) {
			return nil
		}
	}
	p := r.newPhaseOrder(actions)
	for changed := true; changed; {
		changed = false
		for _, i := range members {
			a := actions[i]
			if held[worldSlot{a.Atom.CP(), a.Slot}] {
				continue
			}
			for _, edge := range p.needs(i) {
				if len(edge.AnyOf) > 0 {
					if view.finalChoiceSatisfied(edgeAnyOfGroups(edge), edge.UseFlags, nil, edge) {
						continue
					}
				} else if edge.DepAtom == nil || view.finalAtomSatisfied(resolveUseDependencies(edge.DepAtom, edge.UseFlags), nil) {
					continue
				}
				if !hold(i) {
					return nil
				}
				changed = true
				break
			}
		}
	}
	return held
}

// Only accept a freshly solved, verified strict subset. This also catches
// dependencies no longer reached after retaining the old world members.
func (original *ResolveResult) acceptWorldRetry(next *ResolveResult) bool {
	if !next.Verified || len(next.Conflicts) != 0 || len(next.Uninstall) != 0 || len(next.Install) == 0 || len(next.Install) >= len(original.Install) {
		return false
	}
	kept := make(map[string]bool, len(next.Install))
	for _, a := range next.Install {
		if original.worldHolds[worldSlot{a.Atom.CP(), a.Slot}] {
			return false
		}
		kept[ActionIdentity(a)] = true
	}
	var skipped []string
	causes := map[string]string{}
	for _, a := range original.Install {
		id := ActionIdentity(a)
		if kept[id] {
			delete(kept, id)
		} else {
			skipped = append(skipped, a.Atom.CPV())
			cause := "no longer selected after resolving with the held packages"
			if original.worldHolds[worldSlot{a.Atom.CP(), a.Slot}] {
				cause = "held to preserve removal dependencies in the replacement cycle"
			}
			causes[a.Atom.CPV()] = cause
		}
	}
	if len(kept) != 0 {
		return false
	}
	sort.Strings(skipped)
	reasons := append([]string(nil), original.Conflicts...)
	sort.Strings(reasons)
	next.DeferredUpdates = &WorldDeferral{Causes: causes, Packages: skipped, Reasons: reasons}
	next.Warnings = append(next.Warnings, next.DeferredUpdates.Summary())
	return true
}
