package resolve

import (
	"fmt"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/depstring"
)

// A replacement that clears !! must commit before its requester runs.
// An explicit unmerge instead runs at the boundary for the dependency
// class (PMS 8.1, 8.3.2). Final-state verification alone proves neither.
func (r *resolver) prepareBlockOrder(actions []PkgAction) {
	removed := make(map[string]bool, len(r.toUninstall))
	for key := range r.toUninstall {
		removed[key] = true
	}
	for i := range actions {
		a := &actions[i]
		vi, node := r.versionForAction(a)
		if vi == nil {
			continue
		}
		r.orderDepartingBlocks(a, removed)
		if !hasStrongBlock(vi, node) && len(a.BeforeBuildRemovals) == 0 {
			continue
		}
		var early []string
		edges, err := r.dependenciesForVersion(node, vi)
		if err != nil {
			// Metadata errors are reported during verification.
			continue
		}
		for _, edge := range edges {
			if !edge.StrongBlock && !slices.ContainsFunc(edge.AnyOf, func(d *DepAtom) bool { return d != nil && d.StrongBlock }) {
				continue
			}
			flags := edge.UseFlags
			if flags == nil {
				flags = a.UseFlags
			}
			if edge.UseCond != "" && !conditionsEnabled(flags, edge.UseCond) {
				continue
			}
			var blocks []*atom.Atom
			if edge.StrongBlock && edge.DepAtom != nil {
				blocks = []*atom.Atom{resolveUseDependencies(edge.DepAtom, flags)}
			} else {
				blocks = r.choiceBlocks(edgeAnyOfGroups(edge), flags, removed, edge)
			}
			for _, dep := range blocks {
				r.orderBlockedInstances(*a, edge, dep, &early)
			}
		}
		slices.Sort(early)
		early = slices.Compact(early)
		a.BeforeBuildRemovals = early
	}
}

func hasStrongBlock(vi *VersionInfo, node *PkgNode) bool {
	for _, raw := range vi.recipeDependencyFields() {
		if strings.Contains(raw, "!!") {
			return true
		}
	}
	return !vi.DependencyMetadataKnown && slices.ContainsFunc(node.Deps, func(edge *DepEdge) bool { return edge.StrongBlock || len(edge.AnyOf) > 0 })
}

// A satisfied alternative without an active strong blocker needs no
// removal barrier. Keep nested choices grouped while finding that witness.
func (r *resolver) choiceBlocks(choices [][]*DepAtom, flags, removed map[string]bool, edge *DepEdge) []*atom.Atom {
	var best []*atom.Atom
	for _, option := range choices {
		if !r.finalChoiceSatisfied([][]*DepAtom{option}, flags, removed, edge) {
			continue
		}
		var blocks []*atom.Atom
		active := false
		for _, member := range option {
			if member.UseCond != "" && !conditionsEnabled(flags, member.UseCond) {
				continue
			}
			active = true
			if len(member.choices) > 0 {
				blocks = append(blocks, r.choiceBlocks(member.choices, flags, removed, edge)...)
			} else if member.StrongBlock {
				dep := resolveUseDependencies(member.Atom, flags)
				if r.matchingInstalledVersionInDomain(r.graph.Packages[dep.CP()], dep, edge.Domain) != nil {
					blocks = append(blocks, dep)
				}
			}
		}
		if !active && !matchesWithoutActiveLeaves(option, flags) {
			continue
		}
		if len(blocks) == 0 {
			return nil
		}
		if best == nil || len(blocks) < len(best) {
			best = blocks
		}
	}
	return best
}

func (r *resolver) orderBlockedInstances(parent PkgAction, edge *DepEdge, dep *atom.Atom, early *[]string) {
	domain := r.effectiveDomain(edge.Domain)
	graph := r.config.InstalledByDomain[domain]
	if graph == nil {
		graph = r.graph
	}
	node := graph.Packages[dep.CP()]
	if node == nil {
		return
	}
	for _, old := range node.Versions {
		if !old.Installed || !versionAtomMatches(node.Atom, dep, old, installedFlags(old)) {
			continue
		}
		key := domainActionKey(versionActionKey(dep.CP(), old), domain)
		if removal := r.toUninstall[key]; removal != nil {
			if !slices.Contains(removal.RemovalBefore, parent.Atom.CP()) {
				r.conflicts = append(r.conflicts, fmt.Sprintf("strong blocker: %s must be removed before %s", dep, parent.Atom.CPV()))
			}
			if parent.MergeType != "binary" && (edge.Type == DepTypeDepend || edge.Type == DepTypeBuild) {
				*early = append(*early, ActionIdentity(*removal))
			}
			continue
		}
		replacement, ok := r.scheduledReplacement(r.graph.Packages[dep.CP()], old, domain)
		if !ok {
			// An uncleared blocker fails the final-state check.
			continue
		}
		target := r.toInstall[domainActionKey(versionActionKey(dep.CP(), replacement), domain)]
		r.requireReplacement(*target, parent, old)
	}
}

func (r *resolver) requireReplacement(first, second PkgAction, old *VersionInfo) {
	if ActionIdentity(first) == ActionIdentity(second) {
		// PMS 9.2 puts the old prerm after the incoming preinst. Do not
		// silently turn a same-slot update into a standalone removal.
		message := fmt.Sprintf("strong blocker: cannot replace %s-%s with %s in place because the installed version remains through pkg_preinst", first.Atom.CP(), old.Version.Raw, first.Atom.CPV())
		if !slices.Contains(r.conflicts, message) {
			r.conflicts = append(r.conflicts, message)
		}
		return
	}
	if r.blockOrder == nil {
		r.blockOrder = make(map[string][]string)
	}
	id := ActionIdentity(second)
	before := ActionIdentity(first)
	if !slices.Contains(r.blockOrder[id], before) {
		r.blockOrder[id] = append(r.blockOrder[id], before)
	}
}

// An installed version's runtime blockers are still in force until it
// leaves. Use its recorded USE and dependencies even if the new recipe
// drops that blocker or changes the default flags.
func (r *resolver) orderDepartingBlocks(a *PkgAction, removed map[string]bool) {
	domain := normalizedActionDomain(a.Domain)
	graph := r.config.InstalledByDomain[domain]
	if graph == nil {
		graph = r.graph
	}
	node := graph.Packages[a.Atom.CP()]
	if node == nil {
		return
	}
	for _, old := range node.Slots[a.Slot] {
		if !old.Installed || !installedDependenciesContain(old, "!!") {
			continue
		}
		fields := old.installedDependencyFields()
		eapi := old.InstalledEAPI
		if eapi == "" {
			eapi = old.EAPI
		}
		for _, field := range []struct {
			raw  string
			kind DepType
		}{{fields[1], DepTypeRuntime}, {fields[4], DepTypePost}} {
			if !strings.Contains(field.raw, "!!") {
				continue
			}
			compiled, err := r.parseDependencyField(field.raw, eapi, node, field.kind, depstring.InstalledDependencies)
			if err != nil {
				r.conflicts = append(r.conflicts, fmt.Sprintf("strong blocker: checking %s: %v", versionActionKey(node.Atom.CP(), old), err))
				continue
			}
			edge := &DepEdge{From: node, owner: old, EAPI: eapi, Domain: domain, UseFlags: installedFlags(old)}
			for _, dep := range compiled.deps {
				// The departure check evaluates the entire alternative at
				// cleanup. Final state alone would enforce a blocker even
				// if the old provider was still available at that point.
				if len(dep.choices) > 0 && field.kind == DepTypeRuntime && domain == DomainROOT && hasRemovalDependencies(old) {
					continue
				}
				r.departingConflicts(dep, edge, removed, func(block *atom.Atom) {
					target := r.graph.Packages[block.CP()]
					if target == nil {
						return
					}
					for _, v := range target.Versions {
						k := domainActionKey(versionActionKey(block.CP(), v), domain)
						if next := r.toInstall[k]; next != nil && versionAtomMatches(target.Atom, block, v, next.UseFlags) {
							r.requireReplacement(*a, *next, old)
						}
					}
				})
			}
		}
	}
}

func (r *resolver) departingConflicts(dep *DepAtom, edge *DepEdge, removed map[string]bool, visit func(*atom.Atom)) {
	if dep.UseCond != "" && !conditionsEnabled(edge.UseFlags, dep.UseCond) {
		return
	}
	if dep.StrongBlock {
		visit(resolveUseDependencies(dep.Atom, edge.UseFlags))
		return
	}
	if len(dep.choices) == 0 || r.finalChoiceSatisfied(dep.choices, edge.UseFlags, removed, edge) {
		return
	}
	for _, option := range dep.choices {
		for _, child := range option {
			r.departingConflicts(child, edge, removed, visit)
		}
	}
}

func (r *resolver) validateBlockOrder(actions []PkgAction) {
	if len(r.blockOrder) == 0 {
		return
	}
	pos := map[string]int{}
	for i, a := range actions {
		pos[ActionIdentity(a)] = i
	}
	// A cycle cannot be resolved by violating a required build prerequisite
	// instead of the blocker. Check both regardless of lexical action order.
	builds := &buildOrder{required: make(map[[2]int]bool)}
	r.plannedOrderGraphFiltered(actions, builds)
	hard := make(map[int][]int)
	for pair := range builds.required {
		hard[pair[0]] = append(hard[pair[0]], pair[1])
	}
	component, _ := stronglyConnectedPlanComponents(hard, len(actions))
	for i, a := range actions {
		for _, before := range r.blockOrder[ActionIdentity(a)] {
			j, found := pos[before]
			if !found {
				r.conflicts = append(r.conflicts, fmt.Sprintf("strong blocker: missing replacement for %s", a.Atom.CPV()))
			} else if component[i] == component[j] {
				r.conflicts = append(r.conflicts, fmt.Sprintf("strong blocker: unsatisfiable ordering cycle between %s and %s", actions[j].Atom.CPV(), a.Atom.CPV()))
			} else if j >= i || !dependsOnAction(actions, pos, i, j) {
				r.conflicts = append(r.conflicts, fmt.Sprintf("strong blocker: %s must commit before %s", actions[j].Atom.CPV(), a.Atom.CPV()))
			}
		}
	}
}

// SCCs are serialized with a chain of prerequisites. Accept a transitive
// path but never infer a parallel scheduler barrier from display order.
func dependsOnAction(actions []PkgAction, pos map[string]int, after, before int) bool {
	stack := []int{after}
	seen := map[int]bool{}
	for len(stack) > 0 {
		i := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[i] {
			continue
		}
		seen[i] = true
		for _, id := range actions[i].Prerequisites {
			j, ok := pos[id]
			if !ok || j >= i {
				continue
			}
			if j == before {
				return true
			}
			if j > before {
				stack = append(stack, j)
			}
		}
	}
	return false
}

// A newer version in a parallel slot leaves the blocked instance installed.
// Search the blocked slot in preference order, keeping existing constraints,
// visibility, USE and REQUIRED_USE checks.
func (r *resolver) blockUpgrade(node *PkgNode, dep *atom.Atom, blocked []*VersionInfo, domain DependencyDomain) *VersionInfo {
	if !r.config.Update || dep == nil || len(blocked) != 1 || blocked[0].Version == nil {
		return nil
	}
	old := blocked[0]
	if r.versionExcluded(node, old) {
		return nil
	}
	constraints := slices.Clone(r.constraints[dep.CP()+"|"+old.Slot])
	constraints = append(constraints, r.blockSelections(node, old, domain)...)
	for _, vi := range r.versionsSatisfyingAll(node, old.Slot, constraints) {
		if vi.Available && vi.Version != nil && vi.Version.Compare(old.Version) > 0 && !versionAtomMatches(node.Atom, dep, vi, r.candidateUseFlags(node, vi)) {
			return vi
		}
	}
	return nil
}

// A blocked alternative can become viable through an upgrade. Never
// speculate about an explicit removal to satisfy a choice.
func (r *resolver) choiceBlockUpgrade(edge *DepEdge, member *DepAtom) *VersionInfo {
	if !r.config.Update || (r.effectiveDomain(edge.Domain) == DomainROOT && r.worldSet != nil && r.worldSet.LoadError != nil) {
		return nil
	}
	cp := member.Atom.CP()
	node := r.graph.Packages[cp]
	installed := r.installedNode(cp, r.effectiveDomain(edge.Domain))
	if node == nil || installed == nil {
		return nil
	}
	block := *edge
	block.DepAtom, block.StrongBlock = member.Atom, member.StrongBlock
	return r.blockUpgrade(node, member.Atom, r.blockedVersions(&block, node, installed), edge.Domain)
}

func (r *resolver) planBlockUpgrade(edge *DepEdge, dep *atom.Atom, next *VersionInfo, depth int) error {
	constraint := &atom.Atom{Category: dep.Category, Package: dep.Package, Slot: next.Slot}
	reason := "blocker replacement required by " + edge.From.Atom.CP()
	selected := versionedConstraintAtom(constraint, next)
	// The solver normally widens a dependency to its original constraint.
	// A newer version in this slot may itself be blocked or outside a pin.
	if r.findMatchingVersion(r.graph.Packages[dep.CP()], constraint) != next {
		selected.Repo = next.Repository
		constraint = selected
	}
	return r.planDependencyInDomain(selected, constraint, reason, depth, edge.Domain)
}

// Match the installed instance, not just its package name. A selection for
// another slot does not protect this one, nor does ROOT govern a separate
// BROOT or SYSROOT.
func (r *resolver) blockSelections(node *PkgNode, old *VersionInfo, domain DependencyDomain) []*atom.Atom {
	if r.effectiveDomain(domain) != DomainROOT {
		return nil
	}
	var selections []*atom.Atom
	cp := node.Atom.CP()
	for _, set := range []*WorldSet{r.worldSet, r.systemSet} {
		if set == nil {
			continue
		}
		for _, entry := range set.Entries {
			if !strings.Contains(entry, cp) {
				continue
			}
			a, err := atom.ParsePackageAtom(strings.TrimSpace(entry))
			if err == nil && a.CP() == cp && versionAtomMatches(node.Atom, a, old, installedFlags(old)) {
				selections = append(selections, a)
			}
		}
	}
	return selections
}
