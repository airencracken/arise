package resolve

import "github.com/airencracken/arise/internal/atom"

// A version pin later in @world can contradict a backend's runtime
// dependency. Use only single-slot packages, where the two versions
// cannot coexist. Treat this as a preference, never a hard exclusion.
func (r *resolver) worldPins(targets []*atom.Atom) map[string]*VersionInfo {
	if !r.setScoped || r.config.OnlyDeps {
		return nil
	}
	var pins map[string]*VersionInfo
	for _, target := range targets {
		if target.Op != atom.OpEq || target.Version == nil || !r.worldTargets[target.CP()] || len(target.UseFlags) > 0 {
			continue
		}
		node := r.graph.Packages[target.CP()]
		if node == nil {
			continue
		}
		var pin *VersionInfo
		slot := ""
		for _, vi := range node.Versions {
			if vi.Slot == "" || slot != "" && vi.Slot != slot {
				pin = nil
				break
			}
			slot = vi.Slot
			if VersionMatchesConstraint(node.Atom, target, vi) {
				pin = vi
			}
		}
		if pin != nil {
			if pins == nil {
				pins = make(map[string]*VersionInfo)
			}
			pins[target.CP()] = pin
		}
	}
	return pins
}

func (r *resolver) conflictsWithWorldPin(node *PkgNode, vi *VersionInfo) bool {
	if len(r.pinnedWorld) == 0 || vi == nil || vi.Installed || vi.Rdepend == "" {
		return false
	}
	deps, err := r.parseDependencyField(vi.Rdepend, vi.EAPI, node, DepTypeRuntime)
	if err != nil {
		return false
	}
	for _, dep := range deps {
		if dep.Block || dep.WeakBlock || dep.AnyOfGroup || dep.Condition != "" || dep.parsed.Version == nil {
			continue
		}
		a := dep.parsed
		if pin := r.pinnedWorld[a.CP()]; pin != nil && len(a.UseFlags) == 0 && a.Repo == "" && !VersionMatchesConstraint(r.graph.Packages[a.CP()].Atom, a, pin) {
			return true
		}
	}
	return false
}
