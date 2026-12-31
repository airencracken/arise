package resolve

import (
	"fmt"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/eapi"
)

// PMS 8.1. Evaluate an action against providers usable when its phases run.
// PDEPEND is a batch requirement. Its preferred order must never force a
// missing build or merge dependency through a cycle.
type phaseOrder struct {
	r          *resolver
	actions    []PkgAction
	index      map[string][]int
	removed    map[string]bool
	edges      map[int][]*DepEdge
	cycles     []int
	components [][]int
	blocked    map[int]bool
	fullRules  bool // look for an order that needs no relaxation
	// queued reports whether an upgrade that is not usable yet might not
	// have started, leaving its old version in place. Nil means it has.
	queued func(int) bool
}

func (r *resolver) newPhaseOrder(actions []PkgAction) *phaseOrder {
	p := &phaseOrder{r: r, actions: actions, index: make(map[string][]int), removed: make(map[string]bool), edges: make(map[int][]*DepEdge)}
	for i, a := range actions {
		if a.Atom != nil {
			p.index[a.Atom.CP()] = append(p.index[a.Atom.CP()], i)
		}
	}
	for k := range r.toUninstall {
		p.removed[k] = true
	}
	return p
}

func (p *phaseOrder) needs(i int) []*DepEdge {
	if edges, ok := p.edges[i]; ok {
		return edges
	}
	action := &p.actions[i]
	vi, node := p.r.versionForAction(action)
	if vi == nil || !eapi.Lookup(vi.EAPI).Executable {
		return nil
	}
	edges, err := p.r.dependenciesForVersion(node, vi)
	if err != nil {
		return nil // reported by the final-state verifier
	}
	var active []*DepEdge
	for _, e := range edges {
		if e.UseFlags == nil && action.UseFlags != nil || e.EAPI == "" {
			copy := *e
			if copy.UseFlags == nil {
				copy.UseFlags = action.UseFlags
			}
			if copy.EAPI == "" {
				copy.EAPI = vi.EAPI
			}
			e = &copy
		}
		if e.Block || e.Type == DepTypePost || e.UseCond != "" && !conditionsEnabled(e.UseFlags, e.UseCond) {
			continue
		}
		if action.MergeType == "binary" && (e.Type == DepTypeBuild || e.Type == DepTypeDepend) {
			continue
		}
		if p.r.effectiveDomain(e.Domain) != DomainROOT {
			continue
		}
		active = append(active, e)
	}
	p.edges[i] = active
	return active
}

// Table 8.1 of PMS 7 alone permits deferring circular runtime requirements.
// A PDEPEND preference does not make a runtime requirement circular.
func (p *phaseOrder) circular(owner, provider int) bool {
	if p.cycles == nil {
		out := map[int][]int{}
		for i := range p.actions {
			for _, e := range p.needs(i) {
				add := func(a *atom.Atom) {
					if a != nil {
						out[i] = append(out[i], plannedDependencyIndices(p.actions, p.index, resolveUseDependencies(a, e.UseFlags), DomainROOT)...)
					}
				}
				if len(e.AnyOf) == 0 {
					add(e.DepAtom)
				} else {
					p.cycleChoices(e, edgeAnyOfGroups(e), add)
				}
			}
		}
		p.cycles, p.components = stronglyConnectedPlanComponents(out, len(p.actions))
	}
	return p.cycles[owner] == p.cycles[provider]
}

// A back edge counts only inside a complete, viable alternative.
func (p *phaseOrder) cycleChoices(e *DepEdge, choices [][]*DepAtom, add func(*atom.Atom)) {
	for _, group := range choices {
		if !p.r.finalChoiceSatisfied([][]*DepAtom{group}, e.UseFlags, p.removed, e) {
			continue
		}
		for _, member := range group {
			if member.Block || member.UseCond != "" && !conditionsEnabled(e.UseFlags, member.UseCond) {
				continue
			}
			if len(member.choices) > 0 {
				p.cycleChoices(e, member.choices, add)
			} else {
				add(member.Atom)
			}
		}
	}
}

func (p *phaseOrder) supplied(need *atom.Atom, ready func(int) bool) bool {
	if need.SlotOp == atom.SlotOpEq && need.Subslot == "" {
		return p.bindingReady(need, ready)
	}
	for _, i := range plannedDependencyIndices(p.actions, p.index, need, DomainROOT) {
		if !p.blocked[i] && ready(i) || p.keepsOld(i) && p.r.installedBuildProvider(p.actions[i], need) != nil {
			return true
		}
	}
	// A different installed slot can also supply an unqualified dependency.
	node := p.r.occupantNode(need.CP(), DomainROOT)
	if node == nil {
		return false
	}
	for _, v := range node.Versions {
		if !v.Installed || p.removed[versionActionKey(need.CP(), v)] || !versionAtomMatches(node.Atom, need, v, installedFlags(v)) {
			continue
		}
		if _, replaced := p.r.scheduledReplacement(p.r.graph.Packages[need.CP()], v, DomainROOT); !replaced {
			return true
		}
	}
	return false
}

func (p *phaseOrder) keepsOld(i int) bool {
	return !p.blocked[i] || p.queued != nil && p.queued(i)
}

// An unbound := records the best matching provider at build time. An
// upgrade or downgrade can change the winning slot even when both builds
// of the replaced package have the same sub-slot. For each slot, compare
// its lowest guaranteed version with every possible rival, including the
// old version of a replacement that has not had to commit yet.
func (p *phaseOrder) bindingReady(need *atom.Atom, ready func(int) bool) bool {
	type provider struct {
		slot    string
		version *atom.Version
	}
	var possible []provider
	var best provider
	consider := func(slot string, version *atom.Version, floor *atom.Version) {
		possible = append(possible, provider{slot, version})
		if floor != nil && floor.Compare(best.version) > 0 {
			best = provider{slot, floor}
		}
	}
	node := p.r.occupantNode(need.CP(), DomainROOT)
	for _, i := range plannedDependencyIndices(p.actions, p.index, need, DomainROOT) {
		action := p.actions[i]
		floor := action.Atom.Version
		if !p.keepsOld(i) {
			floor = nil
		} else if p.blocked[i] || !ready(i) {
			if old := p.r.installedBuildProvider(action, need); old == nil {
				floor = nil
			} else if old.Version.Compare(floor) < 0 {
				floor = old.Version
			}
		}
		consider(action.Slot, action.Atom.Version, floor)
	}
	if node != nil {
		for _, v := range node.Versions {
			if !v.Installed || v.Version == nil || p.removed[versionActionKey(need.CP(), v)] || !versionAtomMatches(node.Atom, need, v, installedFlags(v)) {
				continue
			}
			i := replacementIndex(p.actions, p.index[need.CP()], v)
			if i < 0 {
				consider(v.Slot, v.Version, v.Version)
			} else if !ready(i) {
				consider(v.Slot, v.Version, nil)
			}
		}
	}
	if best.version == nil {
		return false
	}
	for _, rival := range possible {
		if rival.slot != best.slot && rival.version.Compare(best.version) >= 0 {
			return false
		}
	}
	return true
}

// An incoming package can leave the dependency's range, so the usual
// edges to matching new versions do not cover every departing contender.
// Wait for every such replacement that could beat an unchanged slot.
func (r *resolver) orderRetiringSlots(actions []PkgAction, indices []int, need *atom.Atom, owner int, add func(int, int)) {
	if len(indices) == 0 || need.Subslot != "" || need.Slot != "" {
		return
	}
	node := r.occupantNode(need.CP(), DomainROOT)
	if node == nil {
		return
	}
	var retained *atom.Version
	type departure struct {
		index   int
		version *atom.Version
	}
	var leaving []departure
	for _, old := range node.Versions {
		if !old.Installed || old.Version == nil || r.toUninstall[versionActionKey(need.CP(), old)] != nil || !versionAtomMatches(node.Atom, need, old, installedFlags(old)) {
			continue
		}
		i := replacementIndex(actions, indices, old)
		if i < 0 {
			if old.Version.Compare(retained) > 0 {
				retained = old.Version
			}
			continue
		}
		leaving = append(leaving, departure{i, old.Version})
	}
	for _, old := range leaving {
		if old.version.Compare(retained) >= 0 {
			add(old.index, owner)
		}
	}
}

func replacementIndex(actions []PkgAction, indices []int, old *VersionInfo) int {
	for _, i := range indices {
		a := actions[i]
		if normalizedActionDomain(a.Domain) == DomainROOT && (a.Slot == old.Slot || a.Atom.Version != nil && a.Atom.Version.Raw == old.Version.Raw) {
			return i
		}
	}
	return -1
}

func (p *phaseOrder) satisfied(e *DepEdge, ready func(int) bool) bool {
	match := func(a *atom.Atom) bool {
		if p.supplied(a, ready) || p.r.previousBuildInput(e, a, p.removed) {
			return true
		}
		for _, cp := range p.r.graph.ProvidersOf[a.CP()] {
			if node := p.r.graph.Packages[cp]; node != nil && p.supplied(providerConstraint(a, node), ready) {
				return true
			}
		}
		return false
	}
	if len(e.AnyOf) > 0 {
		return p.r.choiceSatisfiedBy(edgeAnyOfGroups(e), e.UseFlags, p.removed, e, match)
	}
	return e.DepAtom == nil || match(resolveUseDependencies(e.DepAtom, e.UseFlags))
}

// deferrable reports whether a cycle may leave this requirement for later.
// PMS allows that for EAPI 7 RDEPEND only. Portage does not check the EAPI.
func (p *phaseOrder) deferrable(e *DepEdge) bool {
	return e.Type == DepTypeRuntime && (e.EAPI == "7" || p.r.config.portageOrder() && !p.fullRules)
}

// Prefer an immediately runnable action. Use the runtime-cycle exception only
// if every remaining action in the component needs a deferred provider.
func (p *phaseOrder) readiness(i int, ready func(int) bool) (int, *DepEdge) {
	score := 0
	for _, e := range p.needs(i) {
		if p.satisfied(e, ready) {
			continue
		}
		if p.deferrable(e) && (e.DepAtom == nil || e.DepAtom.SlotOp != atom.SlotOpEq) && p.satisfied(e, func(j int) bool { return ready(j) || p.circular(i, j) }) {
			score = 1
			continue
		}
		return 2, e
	}
	return score, nil
}

// Only a permitted runtime cycle can leave a committed action waiting for a
// runtime provider. Within that component retain the normal bootstrap
// rules. Outside it, repeatedly drop packages with unmet RDEPEND until
// all remaining packages can be used together. This also handles a chain
// of deferred requirements and allows a complete alternative to win.
func (p *phaseOrder) checkBootstrap(owner int, pending map[int][]int, precedes func(int, int) bool) {
	if len(pending) == 0 {
		return
	}
	p.blocked = make(map[int]bool)

	for changed := true; changed; {
		changed = false
		for group, members := range pending {
			if group == p.cycles[owner] {
				continue
			}
			for _, i := range members {
				if p.blocked[i] || precedes(owner, i) {
					continue
				}
				// An unordered upgrade can have committed even if its old
				// version matches. Its own prerequisites then hold too.
				available := func(j int) bool { return j == i || precedes(j, owner) || precedes(j, i) }
				for _, e := range p.needs(i) {
					if e.Type == DepTypeRuntime && !p.satisfied(e, available) {
						p.blocked[i], changed = true, true
						break
					}
				}
			}
		}
	}
}

// Validate generated and supplied schedules identically. A display order
// alone does not tell a parallel worker to wait for a provider to commit.
func (r *resolver) validatePlanOrder(actions []PkgAction, removals ...PkgAction) {
	if r.config.NoDeps || r.config.BuildPkgOnly {
		return
	}
	pos := make(map[string]int, len(actions))
	for i, a := range actions {
		pos[ActionIdentity(a)] = i
	}
	r.departures(actions, removals, pos)
	if len(actions) == 0 {
		return
	}
	p := r.newPhaseOrder(actions)
	precedes := newPlanPrecedence(actions, pos).precedes
	// Discover deferred edges first. An unrelated worker can run ahead
	// of an upgrade even when listed after it, or vice versa.
	pending := map[int][]int{}
	for i := range actions {
		for _, e := range p.needs(i) {
			if !p.deferrable(e) {
				continue
			}
			if score, _ := p.readiness(i, func(j int) bool { return precedes(j, i) }); score == 1 {
				group := p.cycles[i]
				pending[group] = p.components[group]
			}
			break
		}
	}
	for i, a := range actions {
		p.checkBootstrap(i, pending, precedes)
		_, missing := p.readiness(i, func(j int) bool { return precedes(j, i) })
		if missing == nil {
			continue
		}
		var requirement string
		if len(missing.AnyOf) > 0 {
			requirement = "|| ( " + choiceLabels(edgeAnyOfGroups(missing)) + " )"
		} else {
			requirement = missing.DepAtom.String()
		}
		phase := "pkg_preinst"
		if missing.Type == DepTypeBuild || missing.Type == DepTypeDepend {
			phase = "pkg_setup"
		}
		r.phaseFailures = append(r.phaseFailures, i)
		r.conflicts = append(r.conflicts, fmt.Sprintf("phase order: %s needs %s %s before %s", a.Atom.CPV(), missing.Type.fieldName(), requirement, phase))
	}
}
