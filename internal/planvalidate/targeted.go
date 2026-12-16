package planvalidate

import (
	"fmt"
	"slices"

	"github.com/airencracken/arise/internal/atom"
)

// DeferredRepairFindings authorizes only unchanged runtime findings outside
// the repair. The caller must also verify installation order. No result here
// changes the validation rules used for normal transactions.
func DeferredRepairFindings(f Fixture, p Plan, final ValidationResult) ([]Violation, error) {
	if len(p.Actions) == 0 || len(f.Request.Targets) == 0 || f.Request.PartialMode != "" || f.Request.BuildOnly || final.Truncated || final.OmittedViolations != 0 || len(final.Violations) == 0 {
		return nil, fmt.Errorf("targeted recovery requires a complete source repair")
	}
	if impact := ValidatePlanImpact(f, p); !impact.Valid || impact.PreExisting != len(final.Violations) {
		return nil, fmt.Errorf("targeted repair introduces or changes a validation failure")
	}
	after := ApplyPlan(f.Installed, p).State.Packages
	deferred := InstalledFindings(after)
	if !slices.Equal(deferred, final.Violations) {
		return nil, fmt.Errorf("remaining issues are not solely installed dependency findings")
	}
	scope, err := repairScope(f, p, after)
	if err != nil {
		return nil, err
	}
	for _, v := range deferred {
		switch v.Kind {
		case "required-use-violation", "unsatisfied-dependency", "unsatisfied-any-of":
		default:
			return nil, fmt.Errorf("%s has a non-deferrable %s", v.Package, v.Kind)
		}
		if scope[v.Package] {
			return nil, fmt.Errorf("%s is involved in the repair and still has %s", v.Package, v.Kind)
		}
	}
	return deferred, nil
}

// Follow satisfied build and runtime edges in both snapshots. An installed
// compiler used before its replacement can disappear from the final graph.
func repairScope(f Fixture, p Plan, after []Package) (map[string]bool, error) {
	selected := map[string]bool{}
	for _, target := range f.Request.Targets {
		a, err := atom.ParsePackageAtom(target)
		if err != nil || a.Category == "" {
			return nil, fmt.Errorf("targeted repair requires explicit package atoms")
		}
		selected[a.CP()] = true
	}
	for _, a := range p.Actions {
		if a.Kind != ActionInstall || a.Package.MergeType == "binary" {
			return nil, fmt.Errorf("targeted repair requires source installs")
		}
		selected[cpFromPackage(a.Package.CPV)] = true
	}
	scope := map[string]bool{}
	for i, state := range [][]Package{f.Installed, after} {
		g := installedGraph{newPackageState(state), map[string]*atom.Atom{}, map[string][]Edge{}}
		var roots []Edge
		for _, pkg := range state {
			id, err := parseCPV(pkg.CPV)
			if err != nil {
				return nil, err
			}
			g.ids[pkg.CPV] = id
			if selected[id.CP()] {
				roots = append(roots, Edge{To: pkg.CPV})
			}
		}
		for _, pkg := range state {
			if err := g.add(pkg); err != nil {
				return nil, err
			}
		}
		// The final graph already contains the incoming packages.
		if i == 0 {
			for _, a := range p.Actions {
				roots = append(roots, Edge{To: a.Package.CPV})
				if err := g.add(a.Package); err != nil {
					return nil, err
				}
			}
		}
		for cpv := range g.paths(roots, true) {
			scope[cpv] = true
		}
	}
	return scope, nil
}
