package resolve

import (
	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/depstring"
)

// An exact target or a range with one matching version can constrain a
// backend chosen much earlier in the plan. Never exclude a candidate on this
// basis. Ordering hints must still pass normal selection and validation.
func (r *resolver) worldPins(targets []*atom.Atom) map[string]*VersionInfo {
	if (!r.setScoped && !r.config.CompleteGraph) || r.config.OnlyDeps || len(targets) < 2 {
		return nil
	}
	var pins map[string]*VersionInfo
	for _, target := range targets {
		if target.Version == nil || len(target.UseFlags) > 0 {
			continue
		}
		node := r.graph.Packages[target.CP()]
		pin := uniqueRuntimeChoice(node, target)
		if pin == nil {
			continue
		}
		if pins == nil {
			pins = make(map[string]*VersionInfo)
		}
		pins[target.CP()+":"+pin.Slot] = pin
	}
	return pins
}

func uniqueRuntimeChoice(node *PkgNode, constraint *atom.Atom) *VersionInfo {
	if node == nil {
		return nil
	}
	var match *VersionInfo
	for _, vi := range node.Versions {
		if vi.Slot == "" || !VersionMatchesConstraint(node.Atom, constraint, vi) {
			continue
		}
		if match != nil {
			return nil
		}
		match = vi
	}
	return match
}

func (r *resolver) conflictsWithWorldPin(node *PkgNode, vi *VersionInfo) bool {
	if len(r.pinnedWorld) == 0 {
		return false
	}
	// Bound lookahead even in strongly connected graphs. Only follow an
	// unconditional edge with one possible version through a single bridge.
	return r.runtimePinConflict(node, vi, true)
}

func (r *resolver) runtimePinConflict(node *PkgNode, vi *VersionInfo, follow bool) bool {
	if vi == nil || vi.Installed || vi.Rdepend == "" {
		return false
	}
	compiled, err := r.parseDependencyField(vi.Rdepend, vi.EAPI, node, DepTypeRuntime, depstring.SourceDependencies)
	if err != nil {
		return false
	}
	for _, dep := range compiled.deps {
		a := dep.Atom
		if dep.Block || dep.UseCond != "" || a == nil || len(a.UseFlags) > 0 || a.Repo != "" {
			continue
		}
		child := r.graph.Packages[a.CP()]
		if child == nil {
			continue
		}
		if a.Version != nil && r.contradictsPin(child, a) {
			return true
		}
		if follow && child != node && r.runtimePinConflict(child, uniqueRuntimeChoice(child, a), false) {
			return true
		}
	}
	return false
}

func (r *resolver) contradictsPin(node *PkgNode, a *atom.Atom) bool {
	slot := a.Slot
	if slot == "" {
		for _, vi := range node.Versions {
			if vi.Slot == "" || slot != "" && slot != vi.Slot {
				return false
			}
			slot = vi.Slot
		}
	}
	pin := r.pinnedWorld[a.CP()+":"+slot]
	return pin != nil && !VersionMatchesConstraint(node.Atom, a, pin)
}
