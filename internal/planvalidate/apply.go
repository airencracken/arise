package planvalidate

import (
	"fmt"
	"slices"
)

const (
	ActionInstall = "install"
	ActionRemove  = "remove"
)

// ApplyPlan is a pure transformation. It never mutates installed or plan.
func ApplyPlan(installed []Package, plan Plan) ApplicationResult {
	current := newPlanState(len(installed))
	var violations []Violation
	for _, pkg := range installed {
		identity := packageIdentity(pkg)
		if _, exists := current.packages[identity]; exists {
			violations = append(violations, violation("duplicate-installed-package", pkg.CPV, "", "", "installed state contains duplicate "+identity))
			continue
		}
		current.add(identity, pkg)
	}

	seenActions := make(map[string]bool, len(plan.Actions))
	for _, action := range plan.Actions {
		key := action.Kind + "\x00" + packageIdentity(action.Package) + "\x00" + action.Replaces
		if seenActions[key] {
			violations = append(violations, violation("duplicate-action", action.Package.CPV, "", "", "plan contains duplicate action"))
			continue
		}
		seenActions[key] = true
		switch action.Kind {
		case ActionRemove:
			identity := packageIdentity(action.Package)
			if _, exists := current.packages[identity]; !exists {
				violations = append(violations, violation("missing-removal-target", action.Package.CPV, "", "", "remove target is not installed"))
				continue
			}
			current.remove(identity)
		case ActionInstall:
			if issue := applyInstallAction(current, action); issue != nil {
				violations = append(violations, *issue)
			}
		default:
			violations = append(violations, violation("unknown-action", action.Package.CPV, action.Kind, "", "plan contains an unknown action kind"))
		}
	}

	packages := make([]Package, 0, len(current.packages))
	for _, pkg := range current.packages {
		packages = append(packages, pkg)
	}
	result := ApplicationResult{State: canonicalState(packages), Violations: violations}
	sortViolations(result.Violations)
	result.Violations, result.Truncated, result.OmittedViolations = boundViolations(result.Violations, 0)
	if result.Violations == nil {
		result.Violations = []Violation{}
	}
	return result
}

// Keep the identities of all occupants, including ambiguous or conflicting
// inputs. Each successful action updates both indexes for subsequent actions.
type planState struct {
	packages      map[string]Package
	byCPV, bySlot map[string][]string
}

func newPlanState(size int) *planState {
	return &planState{
		packages: make(map[string]Package, size),
		byCPV:    make(map[string][]string, size),
		bySlot:   make(map[string][]string, size),
	}
}

func slotKey(pkg Package) string {
	a, err := parseCPV(pkg.CPV)
	if err != nil {
		return ""
	}
	return a.CP() + ":" + pkg.Slot
}

func (s *planState) add(id string, pkg Package) {
	s.packages[id] = clonePackage(pkg)
	s.byCPV[pkg.CPV] = append(s.byCPV[pkg.CPV], id)
	if key := slotKey(pkg); key != "" {
		s.bySlot[key] = append(s.bySlot[key], id)
	}
}

func (s *planState) remove(id string) {
	pkg := s.packages[id]
	delete(s.packages, id)
	match := func(key string) bool { return key == id }
	s.byCPV[pkg.CPV] = slices.DeleteFunc(s.byCPV[pkg.CPV], match)
	if key := slotKey(pkg); key != "" {
		s.bySlot[key] = slices.DeleteFunc(s.bySlot[key], match)
	}
}

func applyInstallAction(current *planState, action Action) *Violation {
	var replaced string
	reject := func(code, atom, cause, message string) *Violation {
		issue := violation(code, action.Package.CPV, atom, cause, message)
		return &issue
	}
	if action.Replaces != "" {
		matches := current.byCPV[action.Replaces]
		if len(matches) != 1 {
			return reject("invalid-replacement-target", action.Replaces, "", fmt.Sprintf("replacement target matched %d installed packages", len(matches)))
		}
		replaced = matches[0]
		old, oldErr := parseCPV(action.Replaces)
		next, nextErr := parseCPV(action.Package.CPV)
		if action.Replaces != action.Package.CPV && current.packages[replaced].Slot != action.Package.Slot {
			return reject("invalid-replacement-target", action.Replaces, "", "replacement must occupy the destination slot or the exact incoming CPV")
		}
		if oldErr != nil || nextErr != nil || old.CP() != next.CP() {
			return reject("invalid-replacement-target", action.Replaces, "", "replacement target must be the same package")
		}
	}
	// Replacing the destination slot may also overwrite this CPV's
	// VDB directory. Both departures must be reviewed before either
	// old instance is removed.
	var extra string
	exact := current.byCPV[action.Package.CPV]
	if action.AlsoReplacesSlot != "" {
		if replaced == "" || action.Replaces == action.Package.CPV || current.packages[replaced].Slot != action.Package.Slot ||
			action.AlsoReplacesSlot == action.Package.Slot || len(exact) != 1 || current.packages[exact[0]].Slot != action.AlsoReplacesSlot {
			return reject("invalid-replacement-target", action.Package.CPV, "", "additional slot does not identify the installed incoming version")
		}
		extra = exact[0]
	} else if len(exact) > 0 && action.Replaces != action.Package.CPV && current.packages[exact[0]].Slot != action.Package.Slot {
		return reject("invalid-replacement-target", action.Package.CPV, "", "install would overwrite another slot without a reviewed replacement")
	}
	identity := packageIdentity(action.Package)
	if _, exists := current.packages[identity]; exists && identity != replaced {
		return reject("already-installed", "", "", "install target already exists")
	}
	for _, conflict := range current.bySlot[slotKey(action.Package)] {
		if conflict == replaced {
			continue
		}
		return reject("slot-collision", action.Package.Slot, conflict, "plan leaves two package instances in the same slot")
	}
	// No state changes occur until every condition for this action has passed.
	if replaced != "" {
		current.remove(replaced)
	}
	if extra != "" {
		current.remove(extra)
	}
	current.add(identity, action.Package)
	return nil
}
