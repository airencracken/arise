package planvalidate

import (
	"slices"
	"strings"
)

// A correct final graph can still rely on an upgrade that runs in parallel
// or a removal that runs too late. Reconstruct which old packages may
// still be installed at each boundary using only the frozen plan.
type blockerTransitions struct {
	actions    map[string]Action
	owners     map[string]Action
	departures map[string]Action
}

func indexBlockerTransitions(actions []Action) *blockerTransitions {
	var transitions *blockerTransitions
	for _, a := range actions {
		if a.Kind != ActionInstall {
			continue
		}
		for _, expr := range a.Package.Dependencies {
			if strings.Contains(expr, "!!") {
				if transitions == nil {
					transitions = &blockerTransitions{actions: map[string]Action{}, owners: map[string]Action{}, departures: map[string]Action{}}
				}
				transitions.owners[packageIdentity(a.Package)] = a
				break
			}
		}
	}
	if transitions == nil {
		return nil
	}
	for _, a := range actions {
		if a.ID != "" {
			transitions.actions[a.ID] = a
		}
		switch {
		case a.Kind == ActionRemove:
			transitions.departures[a.Package.CPV] = a
		case a.Kind == ActionInstall && a.Replaces != "":
			transitions.departures[a.Replaces] = a
			if a.AlsoReplacesSlot != "" {
				transitions.departures[a.Package.CPV] = a
			}
		}
	}
	return transitions
}

func (t *blockerTransitions) pending(installed []Package, owner Package, class string) packageState {
	a, ok := t.owners[packageIdentity(owner)]
	if !ok {
		return packageState{}
	}
	done := map[string]bool{}
	stack := slices.Clone(a.Prerequisites)
	for len(stack) > 0 {
		id := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if !done[id] {
			done[id] = true
			stack = append(stack, t.actions[id].Prerequisites...)
		}
	}
	var remaining []Package
	for _, old := range installed {
		departure, leaves := t.departures[old.CPV]
		if !leaves {
			// This package is already checked in the final state.
			continue
		}
		if departure.Kind == ActionRemove {
			if slices.Contains(a.BeforeBuildRemovals, departure.ID) {
				continue
			}
			if class != "BDEPEND" && class != "DEPEND" && slices.Contains(departure.RemovalBefore, cpFromPackage(owner.CPV)) {
				continue
			}
		} else if done[departure.ID] {
			continue
		}
		remaining = append(remaining, old)
	}
	return newPackageState(remaining)
}
