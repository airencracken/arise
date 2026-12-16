package planvalidate

import (
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/depstring"
	eapis "github.com/airencracken/arise/internal/eapi"
)

// PredictCommittedState applies deterministic merge-time metadata
// transformations to a pure planned state. In particular, built := operators
// are bound to the selected provider subslot recorded in VDB.
func PredictCommittedState(planned State) (State, error) {
	return PredictCommittedStateFor(Fixture{DomainsAliasToRoot: true}, planned)
}

// PredictCommittedStateFor uses the same provider roots as a source merge.
// A runtime binding comes from SYSROOT, even when it differs from ROOT.
func PredictCommittedStateFor(f Fixture, planned State) (State, error) {
	result := canonicalState(planned.Packages)
	var root packageState
	for index := range result.Packages {
		pkg := &result.Packages[index]
		if pkg.Authority == AuthorityVDB || pkg.MergeType == "binary" {
			continue
		}
		for _, class := range []string{"DEPEND", "RDEPEND", "BDEPEND", "IDEPEND", "PDEPEND"} {
			raw := strings.TrimSpace(pkg.Dependencies[class])
			if raw == "" || eapis.Lookup(pkg.EAPI).IgnoresDependency(class) {
				continue
			}
			tree, err := parseDependencyField(raw, class, *pkg, true)
			if err != nil {
				return State{}, fmt.Errorf("%s %s: %w", pkg.CPV, class, err)
			}
			if root.byCP == nil && mayBindSlot(raw) {
				root = newValidationState(f, result.Packages)
			}
			if err := bindField(f, root, class, tree, *pkg); err != nil {
				return State{}, fmt.Errorf("%s %s: %w", pkg.CPV, class, err)
			}
			pkg.Dependencies[class] = tree.String()
		}
	}
	return result, nil
}

// The scheduler and the committed state must agree on the provider.
// A different installed slot satisfying the atom is insufficient for :=.
func (state packageState) bestBinding(constraint *atom.Atom, owner *Package) (Package, bool) {
	var best Package
	var version *atom.Version
	tied := false
	for _, candidate := range state.byCP[constraint.CP()] {
		parsed, err := parseCPV(candidate.CPV)
		if err != nil || parsed.Version == nil || !matches(parsed, candidate, constraint) || !useDependenciesMatch(candidate, constraint.UseFlags, owner) {
			continue
		}
		switch cmp := parsed.Version.Compare(version); {
		case cmp > 0:
			best, version, tied = candidate, parsed.Version, false
		case cmp == 0:
			tied = true
		}
	}
	return best, version != nil && !tied
}

// This cheap filter only avoids needless provider indexes. The parsed atom
// and its enclosing conditionals decide whether a binding is needed.
func mayBindSlot(raw string) bool {
	return strings.Contains(raw, ":") && strings.Contains(raw, "=")
}

func bindField(f Fixture, root packageState, class string, node depstring.DepNode, owner Package) error {
	if class == "RDEPEND" {
		class = "DEPEND"
	}
	var providers packageState
	if root.byCP != nil {
		if state, ok := dependencyDomainState(f, class, owner.EAPI, root); ok {
			providers = state
		}
	}
	return bindBuiltSlotOperators(node, owner, providers)
}

func bindBuiltSlotOperators(node depstring.DepNode, owner Package, providers packageState) error {
	switch item := node.(type) {
	case *depstring.AtomDep:
		constraint, err := atom.ParsePackageAtom(item.Atom)
		if err != nil {
			if owner.Authority == AuthorityVDB {
				return nil
			}
			return err
		}
		if constraint.SlotOp != atom.SlotOpEq || constraint.Subslot != "" {
			return nil
		}
		best, ok := providers.bestBinding(constraint, &owner)
		if !ok {
			return fmt.Errorf("built slot operator %s has no unique best final provider", item.Atom)
		}
		constraint.Slot = best.Slot
		constraint.Subslot = atom.EffectiveSubslot(best.Slot, best.Subslot)
		if err := atom.ValidateSlot(constraint.Slot + "/" + constraint.Subslot); err != nil {
			return fmt.Errorf("cannot bind %s: %s has invalid SLOT: %w", item.Atom, best.CPV, err)
		}
		item.Atom = constraint.String()
	case *depstring.AllOfGroup:
		for _, child := range item.Children {
			if err := bindBuiltSlotOperators(child, owner, providers); err != nil {
				return err
			}
		}
	case *depstring.AnyOfGroup:
		for _, child := range item.Children {
			if err := bindBuiltSlotOperators(child, owner, providers); err != nil {
				return err
			}
		}
	case *depstring.UseConditional:
		flag, negated := strings.CutPrefix(item.Flag, "!")
		if owner.Use[flag] == negated {
			return nil
		}
		for _, child := range item.Children {
			if err := bindBuiltSlotOperators(child, owner, providers); err != nil {
				return err
			}
		}
	}
	return nil
}

// ValidateCommittedState compares the package-manager state predicted before
// execution with state independently observed from the committed VDB.
func ValidateCommittedState(predicted, actual State) ValidationResult {
	left, leftErr := committedStateIndex(predicted)
	right, rightErr := committedStateIndex(actual)
	var violations []Violation
	if leftErr != nil {
		violations = append(violations, violation("invalid-predicted-state", "", "", "", leftErr.Error()))
	}
	if rightErr != nil {
		violations = append(violations, violation("invalid-actual-state", "", "", "", rightErr.Error()))
	}
	keys := make(map[string]bool, len(left)+len(right))
	for key := range left {
		keys[key] = true
	}
	for key := range right {
		keys[key] = true
	}
	ordered := make([]string, 0, len(keys))
	for key := range keys {
		ordered = append(ordered, key)
	}
	sort.Strings(ordered)
	for _, key := range ordered {
		expected, expectedOK := left[key]
		observed, observedOK := right[key]
		switch {
		case !expectedOK:
			violations = append(violations, violation("unexpected-actual-package", observed.CPV, key, "", "package was not predicted"))
		case !observedOK:
			violations = append(violations, violation("missing-actual-package", expected.CPV, key, "", "predicted package was not committed"))
		case expected.CPV != observed.CPV || atom.EffectiveSubslot(expected.Slot, expected.Subslot) != atom.EffectiveSubslot(observed.Slot, observed.Subslot) || expected.Repository != observed.Repository:
			violations = append(violations, violation("actual-package-identity-mismatch", observed.CPV, key, expected.CPV, "committed identity differs from prediction"))
		case !reflect.DeepEqual(normalizedEffectiveUse(expected), normalizedEffectiveUse(observed)):
			violations = append(violations, violation("actual-use-mismatch", observed.CPV, key, expected.CPV, "committed USE differs from prediction"))
		case !reflect.DeepEqual(normalizedDependencies(expected.Dependencies), normalizedDependencies(observed.Dependencies)):
			violations = append(violations, violation("actual-dependency-mismatch", observed.CPV, key, expected.CPV, "committed dependency bindings differ from prediction"))
		}
	}
	sortViolations(violations)
	violations, truncated, omitted := boundViolations(violations, 0)
	if violations == nil {
		violations = []Violation{}
	}
	return ValidationResult{Valid: len(violations) == 0, Violations: violations, Truncated: truncated, OmittedViolations: omitted}
}

func normalizedDependencies(source map[string]string) map[string]string {
	result := make(map[string]string, len(source))
	for class, expression := range source {
		if trimmed := strings.TrimSpace(expression); trimmed != "" {
			result[class] = trimmed
		}
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

func committedStateIndex(state State) (map[string]Package, error) {
	result := make(map[string]Package, len(state.Packages))
	for _, pkg := range state.Packages {
		key := cpFromPackage(pkg.CPV) + ":" + pkg.Slot
		if key == ":"+pkg.Slot {
			return nil, fmt.Errorf("invalid CPV %q", pkg.CPV)
		}
		if _, exists := result[key]; exists {
			return nil, fmt.Errorf("duplicate package identity %s", key)
		}
		result[key] = pkg
	}
	return result, nil
}

func normalizedEffectiveUse(pkg Package) map[string]bool {
	result := make(map[string]bool, len(pkg.IUse))
	for flag := range pkg.IUse {
		result[flag] = pkg.Use[flag]
	}
	if len(result) == 0 {
		return nil
	}
	return result
}
