package planvalidate

import (
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/depstring"
	eapis "github.com/airencracken/arise/internal/eapi"
)

var supportedDependencyClasses = map[string]bool{
	"DEPEND": true, "RDEPEND": true, "BDEPEND": true,
	"IDEPEND": true, "PDEPEND": true,
}

func ValidateFinalState(fixture Fixture, plan Plan) ValidationResult {
	if fixture.Request.BuildOnly {
		return validateBuildOnly(fixture, plan)
	}
	applied := ApplyPlan(fixture.Installed, plan)
	finalRoot := newValidationState(fixture, applied.State.Packages)
	finalRoot.transitions = indexBlockerTransitions(plan.Actions)
	finalRoot.order = indexPhaseTransitions(&fixture, plan.Actions)
	violations := append([]Violation(nil), applied.Violations...)
	if fixture.Schema != SchemaVersion {
		violations = append(violations, violation("unsupported-fixture-schema", "", fmt.Sprint(fixture.Schema), "", "fixture schema is unsupported"))
	}
	if plan.Schema != SchemaVersion {
		violations = append(violations, violation("unsupported-plan-schema", "", fmt.Sprint(plan.Schema), "", "plan schema is unsupported"))
	}
	if fixture.Request.PartialMode != "" && fixture.Request.PartialMode != "nodeps" &&
		fixture.Request.PartialMode != "onlydeps" {
		violations = append(violations, violation("unsupported-partial-mode", "", fixture.Request.PartialMode, "", "request partial-plan mode is unsupported"))
	}
	switch fixture.Request.Strictness {
	case "", "pms", "portage":
	default:
		violations = append(violations, violation("unsupported-strictness", "", fixture.Request.Strictness, "", "request strictness is unsupported"))
	}
	validateActionAuthority(fixture.Available, plan.Actions, &violations)
	validateActionPolicy(fixture.Policy, plan.Actions, &violations)
	validateActionOrder(plan.Actions, &violations)
	finalRoot.order.checkDepartures(finalRoot, &violations)
	finalRoot.order.findDeferred(finalRoot)
	validateDecisionLedger(plan, &violations)
	installing := make(map[string]bool, len(plan.Actions))
	for _, action := range plan.Actions {
		if action.Kind == ActionInstall {
			installing[packageIdentity(action.Package)] = true
		}
	}

	for _, pkg := range applied.State.Packages {
		if _, err := parseCPV(pkg.CPV); err != nil {
			violations = append(violations, violation("invalid-package-identity", pkg.CPV, "", "", err.Error()))
			continue
		}
		validatePackageDependencies(fixture, pkg, installing[packageIdentity(pkg)], finalRoot, &violations)
		validatePackageRequiredUse(pkg, &violations)
	}
	if fixture.Request.PartialMode != "onlydeps" {
		validateTargets(fixture.Request, finalRoot, &violations)
	}
	if fixture.Request.PartialMode != "onlydeps" {
		validateActionJustification(fixture, plan, applied.State.Packages, &violations)
	}
	sortViolations(violations)
	violations, truncated, omitted := boundViolations(violations, applied.OmittedViolations)
	if violations == nil {
		violations = []Violation{}
	}
	return ValidationResult{
		Valid:      len(violations) == 0 && omitted == 0,
		Violations: violations, Truncated: truncated, OmittedViolations: omitted,
	}
}

func validatePackageDependencies(fixture Fixture, pkg Package, installing bool, finalRoot packageState, violations *[]Violation) {
	if fixture.Request.PartialMode != "nodeps" {
		classes := make([]string, 0, len(pkg.Dependencies))
		for class := range pkg.Dependencies {
			classes = append(classes, class)
		}
		sort.Strings(classes)
		features := eapis.Lookup(pkg.EAPI)
		for _, class := range classes {
			if !installing && mergeTimeDependency(class) {
				continue
			}
			expression := strings.TrimSpace(pkg.Dependencies[class])
			if expression == "" || features.IgnoresDependency(class) {
				continue
			}
			if !supportedDependencyClasses[class] {
				*violations = append(*violations, violation("unsupported-dependency-class", pkg.CPV, class, pkg.CPV, "validator does not yet implement this dependency class"))
				continue
			}
			// Incoming binaries must carry valid dependency text even
			// when their build providers and build root are absent.
			binaryBuild := pkg.MergeType == "binary" && (class == "DEPEND" || class == "BDEPEND")
			if binaryBuild && !features.Executable {
				continue
			}
			node, err := parseDependencyField(expression, class, pkg, installing)
			if err != nil {
				*violations = append(*violations, violation("invalid-dependency-expression", pkg.CPV, expression, pkg.CPV, err.Error()))
				continue
			}
			if binaryBuild {
				continue
			}
			domainPackages, ok := dependencyDomainState(fixture, class, pkg.EAPI, finalRoot)
			if !ok {
				*violations = append(*violations, violation(
					"missing-dependency-domain", pkg.CPV, class, pkg.CPV,
					"fixture does not provide the required independent dependency domain",
				))
				continue
			}
			// A prebuilt archive already carries its recorded bindings. For
			// source RDEPEND, require the build ABI in the runtime root.
			if installing && pkg.MergeType != "binary" && class == "RDEPEND" && features.Executable && mayBindSlot(expression) {
				if err := bindField(fixture, finalRoot, class, node, pkg); err != nil {
					issue := violation("unresolved-slot-binding", pkg.CPV, expression, pkg.CPV, err.Error())
					issue.DependencyClass = class
					*violations = append(*violations, issue)
					continue
				}
			}
			if installing && domainPackages.transitions != nil && strings.Contains(expression, "!!") {
				previous := domainPackages.transitions.pending(fixture.Installed, pkg, class)
				domainPackages.before = &previous
			}
			if installing && class != "PDEPEND" && features.Executable {
				domainPackages.phaseClass = class
			}
			start := len(*violations)
			validateNode(node, pkg, domainPackages, violations)
			for index := start; index < len(*violations); index++ {
				(*violations)[index].DependencyClass = class
			}
		}
	}
}

func parseDependencyField(raw, class string, pkg Package, installing bool) (depstring.DepNode, error) {
	origin := depstring.InstalledDependencies
	if installing {
		if pkg.MergeType == "binary" {
			origin = depstring.BinaryDependencies
		} else if pkg.Authority == AuthorityEvaluated || pkg.Authority == AuthorityMD5Cache {
			origin = depstring.SourceDependencies
		}
	}
	node, refs, err := depstring.ParseDependencies(raw, pkg.EAPI, origin, class == "PDEPEND")
	if err != nil || len(refs) == 0 || !eapis.Lookup(pkg.EAPI).Executable {
		return node, err
	}
	// Older VDB and binary records can omit disabled implicit flags.
	// Never let a selected flag extend a known set of declarations.
	if pkg.IUseEffectiveKnown {
		return node, depstring.CheckDependencyFlags(refs, nil, pkg.IUse)
	}
	if origin == depstring.SourceDependencies {
		return node, depstring.CheckDependencyFlags(refs, pkg.Use, pkg.IUse)
	}
	return node, nil
}

// Build and merge tools are required when a package is installed, not for
// retaining an already-built package after its compiler or tools change.
func mergeTimeDependency(class string) bool {
	return class == "DEPEND" || class == "BDEPEND" || class == "IDEPEND"
}

func validateActionJustification(fixture Fixture, plan Plan, finalRoot []Package, violations *[]Violation) {
	byID := make(map[string]Action, len(plan.Actions))
	required := make(map[string]bool, len(plan.Actions))
	decisionRequirements := make(map[string][]string, len(plan.Decisions.Records))
	for _, decision := range plan.Decisions.Records {
		if decision.Outcome == "selected" {
			decisionRequirements[decision.ActionID] = decision.Requirements
		}
	}
	requested := requestAtoms(fixture.Request)
	for _, action := range plan.Actions {
		if action.ID != "" {
			byID[action.ID] = action
		}
		if action.Kind == ActionInstall &&
			(actionMatchesRequest(action, requested) ||
				requirementsJustifyAction(action, decisionRequirements[action.ID]) ||
				actionRepairsRuntimeDependency(fixture.Installed, finalRoot, action)) {
			required[action.ID] = true
		}
	}
	var visit func(string)
	visit = func(id string) {
		action, ok := byID[id]
		if !ok {
			return
		}
		for _, prerequisite := range action.Prerequisites {
			if !required[prerequisite] {
				required[prerequisite] = true
				visit(prerequisite)
			}
		}
	}
	for id := range required {
		visit(id)
	}
	for _, action := range plan.Actions {
		if action.Kind == ActionInstall && action.ID != "" && !required[action.ID] {
			*violations = append(*violations, violation(
				"unjustified-action", action.Package.CPV, "", "",
				"install action is not justified by a request or a dependency requirement",
			))
		}
	}
}

func actionRepairsRuntimeDependency(installed, finalRoot []Package, action Action) bool {
	if action.Replaces == "" {
		return false
	}
	var replaced *Package
	for index := range installed {
		if installed[index].CPV == action.Replaces && installed[index].Slot == action.Package.Slot {
			replaced = &installed[index]
			break
		}
	}
	if replaced == nil || cpFromPackage(replaced.CPV) != cpFromPackage(action.Package.CPV) {
		return false
	}
	// A provider update can invalidate the installed package's slot-operator
	// dependency even though it was satisfied before the plan. Compare the old
	// package with the planned final state so that the provider transition can
	// justify the dependent rebuild.
	return !runtimeDependenciesSatisfied(*replaced, finalRoot) &&
		runtimeDependenciesSatisfied(action.Package, finalRoot)
}

func runtimeDependenciesSatisfied(pkg Package, root []Package) bool {
	state := newPackageState(root)
	for _, class := range []string{"RDEPEND", "PDEPEND"} {
		expression := strings.TrimSpace(pkg.Dependencies[class])
		if expression == "" {
			continue
		}
		node, err := parseDependencyField(expression, class, pkg, false)
		if err != nil {
			return false
		}
		var violations []Violation
		if !validateNode(node, pkg, state, &violations) {
			return false
		}
	}
	return true
}

func cpFromPackage(cpv string) string {
	parsed, err := parseCPV(cpv)
	if err != nil {
		return ""
	}
	return parsed.CP()
}

func requirementsJustifyAction(action Action, requirements []string) bool {
	for _, raw := range requirements {
		constraint, err := atom.ParsePackageAtom(raw)
		if err == nil && stateMatches([]Package{action.Package}, constraint, nil) {
			return true
		}
	}
	return false
}

// requestAtoms parses the targets once, grouped by package.
func requestAtoms(request Request) map[string][]*atom.Atom {
	result := make(map[string][]*atom.Atom, len(request.Targets))
	for _, target := range request.Targets {
		if constraint, err := atom.ParsePackageAtom(target); err == nil {
			result[constraint.CP()] = append(result[constraint.CP()], constraint)
		}
	}
	return result
}

func actionMatchesRequest(action Action, requested map[string][]*atom.Atom) bool {
	for _, constraint := range requested[cpFromPackage(action.Package.CPV)] {
		if stateMatches([]Package{action.Package}, constraint, nil) {
			return true
		}
	}
	return false
}

func validateActionOrder(actions []Action, violations *[]Violation) {
	positions := make(map[string]int, len(actions))
	for index, action := range actions {
		if action.ID == "" {
			if len(action.Prerequisites) != 0 {
				*violations = append(*violations, violation("missing-action-id", action.Package.CPV, "", "", "action with prerequisites has no stable identity"))
			}
			continue
		}
		if _, exists := positions[action.ID]; exists {
			*violations = append(*violations, violation("duplicate-action-id", action.Package.CPV, action.ID, "", "plan contains duplicate action identity"))
			continue
		}
		positions[action.ID] = index
	}
	for index, action := range actions {
		for _, id := range action.BeforeBuildRemovals {
			position, ok := positions[id]
			if !ok || id == "" || action.Kind != ActionInstall || action.Package.MergeType == "binary" || actions[position].Kind != ActionRemove || !slices.Contains(actions[position].RemovalBefore, cpFromPackage(action.Package.CPV)) {
				*violations = append(*violations, violation("invalid-build-removal", action.Package.CPV, id, action.ID, "invalid blocker removal before build"))
			}
		}
		for _, prerequisite := range action.Prerequisites {
			position, exists := positions[prerequisite]
			switch {
			case !exists:
				*violations = append(*violations, violation("missing-prerequisite-action", action.Package.CPV, prerequisite, action.ID, "prerequisite is absent from plan"))
			case position >= index:
				*violations = append(*violations, violation("transaction-order-violation", action.Package.CPV, prerequisite, action.ID, "prerequisite does not precede dependent action"))
			}
		}
	}
}

// ValidatePlanImpact rejects violations introduced by a plan while classifying
// identical defects already present in the frozen installed state as
// pre-existing. Request and application violations are never waived.
func ValidatePlanImpact(fixture Fixture, plan Plan) ValidationResult {
	baselineFixture := fixture
	baselineFixture.Request = Request{
		Operation: "install", Targets: []string{},
		PartialMode: fixture.Request.PartialMode, Strictness: fixture.Request.Strictness,
	}
	baseline := ValidateFinalState(baselineFixture, Plan{Schema: plan.Schema})
	if len(plan.Actions) == 0 {
		return validateNoActionImpact(fixture, plan, baseline)
	}
	planned := ValidateFinalState(fixture, plan)

	// A full record set is required to prove absence of introduced violations.
	// Exact duplicate omission is safe because membership is unchanged; reaching
	// the record cap is not.
	if len(baseline.Violations) == MaxViolationRecords || len(planned.Violations) == MaxViolationRecords {
		inconclusive := violation(
			"comparison-inconclusive", "", "", "",
			"validation impact exceeds the bounded unique diagnostic comparison",
		)
		return ValidationResult{Valid: false, Violations: []Violation{inconclusive}, Truncated: true}
	}

	preExisting := make(map[Violation]bool, len(baseline.Violations))
	for _, item := range baseline.Violations {
		preExisting[item] = true
	}
	installing := make(map[string]bool, len(plan.Actions))
	for _, action := range plan.Actions {
		if action.Kind == ActionInstall {
			installing[action.Package.CPV] = true
		}
	}
	introduced := make([]Violation, 0, len(planned.Violations))
	preExistingCount := 0
	for _, item := range planned.Violations {
		if (fixture.Request.BuildOnly || !installing[item.Package]) && !nonWaivableViolation(item.Kind) && preExisting[item] {
			preExistingCount++
			continue
		}
		introduced = append(introduced, item)
	}
	sortViolations(introduced)
	introduced, truncated, omitted := boundViolations(introduced, 0)
	if introduced == nil {
		introduced = []Violation{}
	}
	return ValidationResult{
		Valid: len(introduced) == 0, Violations: introduced,
		Truncated: truncated, OmittedViolations: omitted, PreExisting: preExistingCount,
	}
}

func validateNoActionImpact(fixture Fixture, plan Plan, baseline ValidationResult) ValidationResult {
	// With no state transition, every package-state violation is necessarily
	// pre-existing. Revalidating the identical installed state solely to add
	// request and ledger diagnostics doubles the dominant dependency walk.
	if len(baseline.Violations) == MaxViolationRecords {
		inconclusive := violation(
			"comparison-inconclusive", "", "", "",
			"validation impact exceeds the bounded unique diagnostic comparison",
		)
		return ValidationResult{Valid: false, Violations: []Violation{inconclusive}, Truncated: true}
	}
	var introduced []Violation
	for _, item := range baseline.Violations {
		if nonWaivableViolation(item.Kind) {
			introduced = append(introduced, item)
		}
	}
	validateDecisionLedger(plan, &introduced)
	if fixture.Request.PartialMode != "onlydeps" {
		validateTargets(fixture.Request, newPackageState(baselineStatePackages(fixture)), &introduced)
	}
	sortViolations(introduced)
	introduced, truncated, omitted := boundViolations(introduced, 0)
	if introduced == nil {
		introduced = []Violation{}
	}
	return ValidationResult{
		Valid: len(introduced) == 0, Violations: introduced,
		Truncated: truncated, OmittedViolations: omitted,
		PreExisting: len(baseline.Violations),
	}
}

func baselineStatePackages(fixture Fixture) []Package {
	return canonicalState(fixture.Installed).Packages
}

func nonWaivableViolation(kind string) bool {
	switch kind {
	case "unsupported-fixture-schema", "unsupported-plan-schema", "unsupported-strictness",
		"invalid-request-target", "unsupported-atom-semantics",
		"unsatisfied-request-target", "retained-removal-target",
		"unsupported-operation":
		return true
	}
	return strings.HasPrefix(kind, "duplicate-") ||
		strings.HasPrefix(kind, "missing-removal") ||
		strings.HasPrefix(kind, "invalid-replacement") ||
		kind == "already-installed" || kind == "slot-collision" || kind == "unknown-action"
}

func dependencyDomainState(fixture Fixture, class, rawEAPI string, finalRoot packageState) (packageState, bool) {
	var domain string
	switch class {
	case "RDEPEND", "PDEPEND":
		return finalRoot, true
	case "DEPEND":
		domain = DomainSysroot
		if _, override := fixture.Domains[DomainSysroot7]; rawEAPI == "7" && override {
			domain = DomainSysroot7
		}
		if f := eapis.Lookup(rawEAPI); f.Known && !f.BDepend {
			domain = DomainBroot
		}
	case "BDEPEND", "IDEPEND":
		domain = DomainBroot
	default:
		return packageState{}, false
	}
	packages, separate := fixture.Domains[domain]
	if fixture.DomainsAliasToRoot || slices.Contains(fixture.RootAliases, domain) {
		return finalRoot, !separate
	}
	if state, found := finalRoot.domains[domain]; found {
		return state, true
	}
	state := newPackageState(packages)
	state.separateRoot = true
	if separate && finalRoot.domains != nil {
		finalRoot.domains[domain] = state
	}
	return state, separate
}

func validateActionAuthority(available []Package, actions []Action, violations *[]Violation) {
	first := make(map[string]int, len(available)) // package identity -> index
	for i, candidate := range available {
		id := packageIdentity(candidate)
		if _, seen := first[id]; !seen {
			first[id] = i
		}
	}
	for _, action := range actions {
		if action.Kind != ActionInstall {
			continue
		}
		if action.Package.MergeType != "" && action.Package.MergeType != "source" && action.Package.MergeType != "binary" {
			*violations = append(*violations, violation("unsupported-merge-type", action.Package.CPV, action.Package.MergeType, "", "install action has an unsupported merge type"))
		}
		index, foundIdentity := first[packageIdentity(action.Package)]
		if foundIdentity {
			candidate := available[index]
			if !reflect.DeepEqual(candidate, action.Package) {
				*violations = append(*violations, violation("non-authoritative-package-metadata", action.Package.CPV, packageIdentity(action.Package), "", "plan package metadata differs from frozen available metadata"))
			}
			if candidate.Authority != AuthorityMD5Cache && candidate.Authority != AuthorityEvaluated {
				*violations = append(*violations, violation("non-authoritative-package-source", action.Package.CPV, string(candidate.Authority), "", "install target lacks authoritative evaluated repository metadata"))
			}
		}
		if !foundIdentity {
			*violations = append(*violations, violation("unavailable-package", action.Package.CPV, packageIdentity(action.Package), "", "install target is absent from frozen available state"))
		}
	}
}

func boundViolations(violations []Violation, alreadyOmitted int) ([]Violation, bool, int) {
	omitted := alreadyOmitted
	if len(violations) > 1 {
		unique := make([]Violation, 0, len(violations))
		seen := make(map[Violation]bool, len(violations))
		for _, item := range violations {
			if seen[item] {
				omitted++
				continue
			}
			seen[item] = true
			unique = append(unique, item)
		}
		violations = unique
	}
	if len(violations) > MaxViolationRecords {
		omitted += len(violations) - MaxViolationRecords
		violations = violations[:MaxViolationRecords]
	}
	return violations, omitted != 0, omitted
}

func validateTargets(request Request, packages packageState, violations *[]Violation) {
	switch request.Operation {
	case "install", "update":
		for _, target := range request.Targets {
			constraint, err := atom.ParsePackageAtom(target)
			if err != nil {
				*violations = append(*violations, violation("invalid-request-target", "", target, "", err.Error()))
				continue
			}
			if unsupported := unsupportedAtomSemantics(constraint); unsupported != "" {
				*violations = append(*violations, violation("unsupported-atom-semantics", "", target, "", unsupported))
				continue
			}
			if !packages.matches(constraint, nil) {
				*violations = append(*violations, violation("unsatisfied-request-target", "", target, "", "requested target is absent from final state"))
			}
		}
	case "remove":
		for _, target := range request.Targets {
			constraint, err := atom.ParsePackageAtom(target)
			if err != nil {
				*violations = append(*violations, violation("invalid-request-target", "", target, "", err.Error()))
				continue
			}
			if unsupported := unsupportedAtomSemantics(constraint); unsupported != "" {
				*violations = append(*violations, violation("unsupported-atom-semantics", "", target, "", unsupported))
				continue
			}
			if packages.matches(constraint, nil) {
				*violations = append(*violations, violation("retained-removal-target", "", target, "", "removed target remains in final state"))
			}
		}
	default:
		*violations = append(*violations, violation("unsupported-operation", "", request.Operation, "", "request operation is unsupported"))
	}
}

func validateNode(node depstring.DepNode, owner Package, packages packageState, violations *[]Violation) bool {
	switch item := node.(type) {
	case *depstring.AtomDep:
		constraint, err := atom.ParsePackageAtom(item.Atom)
		if err != nil {
			*violations = append(*violations, violation("invalid-dependency-atom", owner.CPV, item.Atom, owner.CPV, err.Error()))
			return false
		}
		if unsupported := unsupportedAtomSemantics(constraint); unsupported != "" {
			*violations = append(*violations, violation("unsupported-atom-semantics", owner.CPV, item.Atom, owner.CPV, unsupported))
			return false
		}
		if available, late := packages.matchProvider(constraint, &owner, false, true); available {
			return true
		} else if late {
			*violations = append(*violations, violation("phase-order", owner.CPV, item.Atom, owner.CPV, "a matching provider exists in the final state but is not guaranteed before the package phase"))
			return false
		}
		*violations = append(*violations, violation("unsatisfied-dependency", owner.CPV, item.Atom, owner.CPV, "final state does not satisfy dependency"))
		return false
	case *depstring.Block:
		return validateBlock(item.String(), owner, packages, violations)
	case *depstring.WeakBlock:
		return validateBlock(item.String(), owner, packages, violations)
	case *depstring.AllOfGroup:
		valid := true
		for _, child := range item.Children {
			if !validateNode(child, owner, packages, violations) {
				valid = false
			}
		}
		return valid
	case *depstring.AnyOfGroup:
		active, late := false, false
		for _, child := range item.Children {
			if depstring.InactiveChoice(child, owner.Use) {
				continue
			}
			active = true
			var candidate []Violation
			if validateNode(child, owner, packages, &candidate) {
				return true
			}
			if len(candidate) > 0 && !slices.ContainsFunc(candidate, func(v Violation) bool { return v.Kind != "phase-order" }) {
				late = true
			}
		}
		if late {
			*violations = append(*violations, violation("phase-order", owner.CPV, item.String(), owner.CPV, "no complete alternative is guaranteed before the package phase"))
			return false
		}
		if !active && len(item.Children) > 0 {
			if f := eapis.Lookup(owner.EAPI); f.Known && !f.BDepend {
				return true
			}
		}
		*violations = append(*violations, violation("unsatisfied-any-of", owner.CPV, item.String(), owner.CPV, "no dependency alternative is satisfied"))
		return false
	case *depstring.UseConditional:
		flag := strings.TrimPrefix(item.Flag, "!")
		enabled := owner.Use[flag]
		if strings.HasPrefix(item.Flag, "!") {
			enabled = !enabled
		}
		if !enabled {
			return true
		}
		valid := true
		for _, child := range item.Children {
			if !validateNode(child, owner, packages, violations) {
				valid = false
			}
		}
		return valid
	default:
		*violations = append(*violations, violation("unsupported-dependency-expression", owner.CPV, node.String(), owner.CPV, "validator does not yet implement this dependency expression"))
		return false
	}
}

func validateBlock(raw string, owner Package, packages packageState, violations *[]Violation) bool {
	constraint, err := atom.ParsePackageAtom(strings.TrimLeft(raw, "!"))
	if err != nil {
		*violations = append(*violations, violation("invalid-blocker-atom", owner.CPV, raw, owner.CPV, err.Error()))
		return false
	}
	if unsupported := unsupportedAtomSemantics(constraint); unsupported != "" {
		*violations = append(*violations, violation("unsupported-atom-semantics", owner.CPV, raw, owner.CPV, unsupported))
		return false
	}
	if issue := packages.uncertain[constraint.CP()]; issue != nil {
		*violations = append(*violations, violation("unverified-blocker", owner.CPV, raw, owner.CPV, issue.Error()))
		return false
	}
	weak := !strings.HasPrefix(raw, "!!")
	if !weak && packages.departure != nil && packages.departure.incomingMatch(constraint, &owner, true) {
		*violations = append(*violations, violation("strong-block-order", owner.CPV, raw, owner.CPV, "blocked package can arrive before removal finishes"))
		return false
	}
	if !weak && packages.before != nil && packages.before.matches(constraint, &owner) {
		*violations = append(*violations, violation("strong-block-order", owner.CPV, raw, owner.CPV, "blocked package can still be installed when the phase starts"))
		return false
	}
	if weak && packages.repairFinal != nil {
		if final := packages.repairFinal(); final != nil {
			packages = *final
		}
	}
	if !packages.matchesExceptSelf(constraint, &owner, weak) {
		return true
	}
	*violations = append(*violations, violation("blocker-violation", owner.CPV, raw, owner.CPV, "blocked package remains in final state"))
	return false
}

func unsupportedAtomSemantics(constraint *atom.Atom) string {
	return ""
}

func stateMatches(packages []Package, constraint *atom.Atom, owner *Package) bool {
	return newPackageState(packages).matches(constraint, owner)
}

// Keep a lazy index per external root for the lifetime of this validation.
// Rebuilding it per dependency field scales with plan size times host size.
func newValidationState(fixture Fixture, packages []Package) packageState {
	root := newPackageState(packages)
	if len(fixture.Domains) != 0 {
		root.domains = make(map[string]packageState)
	}
	return root
}

type packageState struct {
	repairFinal func() *packageState
	// In a partial installed inventory, missing evidence cannot prove
	// the absence of a blocked package.
	uncertain    map[string]error
	departure    *departureState
	order        *phaseTransitions
	phaseClass   string
	domains      map[string]packageState
	transitions  *blockerTransitions
	before       *packageState
	separateRoot bool
	byCP         map[string][]Package
}

func newPackageState(packages []Package) packageState {
	state := packageState{byCP: make(map[string][]Package)}
	for _, pkg := range packages {
		cp := cpFromPackage(pkg.CPV)
		if cp != "" {
			state.byCP[cp] = append(state.byCP[cp], pkg)
		}
	}
	return state
}

func (state packageState) matches(constraint *atom.Atom, owner *Package) bool {
	return state.matchesExceptSelf(constraint, owner, false)
}

func (state packageState) matchesExceptSelf(constraint *atom.Atom, owner *Package, weakBlock bool) bool {
	found, _ := state.matchProvider(constraint, owner, weakBlock, false)
	return found
}

func (state packageState) matchProvider(constraint *atom.Atom, owner *Package, weakBlock, checkOrder bool) (found, late bool) {
	if checkOrder && state.phaseClass != "" && constraint.SlotOp == atom.SlotOpEq && constraint.Subslot == "" {
		best, ok := state.bestBinding(constraint, owner)
		if !ok {
			return false, false
		}
		available := state.bindingAvailable(constraint, owner, best)
		return available, !available
	}
	for _, pkg := range state.byCP[constraint.CP()] {
		if weakBlock && !state.separateRoot && owner != nil && pkg.CPV == owner.CPV && pkg.Slot == owner.Slot {
			continue
		}
		candidate, err := parseCPV(pkg.CPV)
		if err == nil && matches(candidate, pkg, constraint) && useDependenciesMatch(pkg, constraint.UseFlags, owner) {
			if !checkOrder || state.available(constraint, owner, pkg) {
				return true, false
			}
			late = true
		}
	}
	// The outgoing package is still installed during its own successor's
	// build. Require the exact replacement recorded by this transaction.
	if checkOrder && !state.separateRoot && state.order != nil && owner != nil &&
		(state.phaseClass == "BDEPEND" || state.phaseClass == "DEPEND") && constraint.SlotOp != atom.SlotOpEq {
		if i, ok := state.order.incoming[packageIdentity(*owner)]; ok && state.order.priorMatches(i, constraint, owner) {
			return true, false
		}
	}
	if checkOrder && state.departure != nil && state.departure.incomingMatch(constraint, owner, false) {
		return true, false
	}
	return false, late
}

func useDependenciesMatch(target Package, requirements []atom.UseFlag, owner *Package) bool {
	for _, requirement := range requirements {
		if requirement.Conditional {
			if owner == nil {
				return false
			}
			active := owner.Use[requirement.Name]
			if requirement.Negated {
				active = !active
			}
			if !active {
				continue
			}
		}
		targetEnabled, declared := target.Use[requirement.Name]
		if _, inIUse := target.IUse[requirement.Name]; inIUse {
			declared = true
		} else if target.IUse != nil || target.IUseEffectiveKnown {
			declared = false
		}
		if !declared {
			if requirement.Default == nil {
				return false
			}
			targetEnabled = *requirement.Default
		}
		if requirement.Equal {
			if owner == nil {
				return false
			}
			required := owner.Use[requirement.Name]
			if requirement.Negated {
				required = !required
			}
			if targetEnabled != required {
				return false
			}
			continue
		}
		if requirement.Conditional {
			if targetEnabled == requirement.Negated {
				return false
			}
			continue
		}
		if targetEnabled != requirement.Enabled {
			return false
		}
	}
	return true
}

func matches(candidate *atom.Atom, pkg Package, constraint *atom.Atom) bool {
	if candidate.CP() != constraint.CP() || constraint.Repo != "" && pkg.Repository != constraint.Repo {
		return false
	}
	if constraint.Slot != "" && pkg.Slot != constraint.Slot {
		return false
	}
	if constraint.Subslot != "" && atom.EffectiveSubslot(pkg.Slot, pkg.Subslot) != constraint.Subslot {
		return false
	}
	return constraint.MatchesVersion(candidate.Version)
}

func parseCPV(cpv string) (*atom.Atom, error) {
	parsed, err := atom.Parse(cpv)
	if err != nil {
		return nil, fmt.Errorf("invalid CPV %q: %w", cpv, err)
	}
	if parsed.Version == nil {
		return nil, fmt.Errorf("invalid CPV %q: version is required", cpv)
	}
	return parsed, nil
}

func violation(kind, pkg, requirement, requiredBy, message string) Violation {
	return Violation{Kind: kind, Package: pkg, Requirement: requirement, RequiredBy: requiredBy, Message: message}
}

func sortViolations(violations []Violation) {
	sort.SliceStable(violations, func(i, j int) bool {
		left := violations[i].Kind + "\x00" + violations[i].Package + "\x00" + violations[i].Requirement + "\x00" + violations[i].RequiredBy + "\x00" + violations[i].Message
		right := violations[j].Kind + "\x00" + violations[j].Package + "\x00" + violations[j].Requirement + "\x00" + violations[j].RequiredBy + "\x00" + violations[j].Message
		return left < right
	})
}

func validatePackageRequiredUse(pkg Package, violations *[]Violation) {
	if strings.TrimSpace(pkg.RequiredUse) != "" {
		var domain map[string]bool
		if pkg.IUseEffectiveKnown && eapis.Lookup(pkg.EAPI).Executable {
			domain = pkg.IUse
			if domain == nil {
				domain = map[string]bool{}
			}
		}
		node, err := depstring.ParseRequiredUseFor(pkg.RequiredUse, domain)
		if err != nil {
			*violations = append(*violations, violation("invalid-required-use", pkg.CPV, pkg.RequiredUse, pkg.CPV, err.Error()))
		} else if !depstring.RequiredUseSatisfied(node, pkg.Use) {
			*violations = append(*violations, violation("required-use-violation", pkg.CPV, pkg.RequiredUse, pkg.CPV, "selected USE state does not satisfy REQUIRED_USE"))
		}
	}
}

// InstalledFindings audits every retained package using the same runtime
// rules as a plan. A diagnostic scan can show all owners without the bounded
// comparison or state cloning needed for transaction authorization.
func InstalledFindings(installed []Package) []Violation {
	state := newPackageState(installed)
	var findings []Violation
	for _, p := range installed {
		validatePackageDependencies(Fixture{}, p, false, state, &findings)
		validatePackageRequiredUse(p, &findings)
	}
	sortViolations(findings)
	seen := make(map[Violation]bool, len(findings))
	unique := findings[:0]
	for _, f := range findings {
		if !seen[f] {
			unique = append(unique, f)
			seen[f] = true
		}
	}
	return unique
}

// InstalledDependencies checks a single installed package against the
// target root without imposing build-time requirements or a global audit.
func InstalledDependencies(owner Package, installed []Package, uncertain map[string]error) []Violation {
	var findings []Violation
	state := newPackageState(installed)
	state.uncertain = uncertain
	validatePackageDependencies(Fixture{}, owner, false, state, &findings)
	return findings
}
