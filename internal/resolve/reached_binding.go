package resolve

import (
	"strings"

	"github.com/airencracken/arise/internal/atom"
)

// A shallow traversal normally stops at a satisfied installed dependency.
// It still needs a rebuild if an active runtime binding points to the old
// ABI of an installed provider, even when this plan never changes that provider.
func (r *resolver) repairReachedBinding(node *PkgNode, installed *VersionInfo, domain DependencyDomain) bool {
	if r.config.Deep || r.config.CompleteGraph || r.config.IgnoreBuiltSlotOperatorDeps == "y" || r.effectiveDomain(domain) != DomainROOT {
		return false
	}
	if !strings.Contains(installed.InstalledRdepend, "=") && !strings.Contains(installed.InstalledPdepend, "=") {
		return false
	}
	edges, err := r.dependenciesForInstalledVersion(node, installed)
	if err != nil {
		return false
	}
	for _, edge := range edges {
		if edge.Type != DepTypeRuntime && edge.Type != DepTypePost || edge.Block || len(edge.AnyOf) > 0 || len(edge.AnyOfGroups) > 0 {
			continue
		}
		dep := edge.DepAtom
		if dep == nil || dep.SlotOp != atom.SlotOpEq || dep.Subslot == "" || dep.Slot == "" {
			continue
		}
		if edge.UseCond != "" && !conditionsEnabled(installedFlags(installed), edge.UseCond) {
			continue
		}
		if provider := r.graph.Packages[dep.CP()]; provider != nil {
			if current := provider.GetInstalledVersionForSlot(dep.Slot); current != nil && atom.EffectiveSubslot(current.Slot, current.Subslot) != dep.Subslot {
				return true
			}
		}
	}
	return false
}
