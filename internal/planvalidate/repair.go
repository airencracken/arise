package planvalidate

import (
	"fmt"
	"sync"
)

// ValidateRepairOrder checks bootstrap prerequisites just before each
// installation. A final graph alone can incorrectly satisfy a build-only
// cycle with the very package that still needs to be compiled.
func ValidateRepairOrder(f Fixture, p Plan) error {
	state := newValidationState(f, f.Installed)
	// PMS 8.3.2 permits a weak blocker to overlap a package that will
	// leave later. Only a structurally valid plan can prove its departure.
	// Distinct build roots do not inherit replacements in ROOT.
	state.repairFinal = sync.OnceValue(func() *packageState {
		result := ApplyPlan(f.Installed, p)
		if len(result.Violations) != 0 {
			return nil
		}
		final := newPackageState(result.State.Packages)
		return &final
	})
	for _, step := range p.Actions {
		if step.Kind != ActionInstall {
			return fmt.Errorf("unexpected repair action %s", step.Kind)
		}
		pkg := step.Package
		deps := pkg.Dependencies
		pkg.Dependencies = map[string]string{"DEPEND": deps["DEPEND"], "BDEPEND": deps["BDEPEND"], "IDEPEND": deps["IDEPEND"]}
		var issues []Violation
		validatePackageDependencies(f, pkg, true, state, &issues)
		if len(issues) > 0 {
			return fmt.Errorf("%s needs %s before installation (%s): %s", pkg.CPV, issues[0].Requirement, issues[0].DependencyClass, issues[0].Message)
		}
		cp := cpFromPackage(pkg.CPV)
		remaining := state.byCP[cp][:0]
		for _, other := range state.byCP[cp] {
			if other.Slot != pkg.Slot {
				remaining = append(remaining, other)
			}
		}
		state.byCP[cp] = append(remaining, step.Package)
	}
	return nil
}
