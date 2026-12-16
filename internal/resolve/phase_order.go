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
	r       *resolver
	actions []PkgAction
	index   map[string][]int
	removed map[string]bool
	edges   map[int][]*DepEdge
	cycles  []int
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
		p.cycles, _ = stronglyConnectedPlanComponents(out, len(p.actions))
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
	// An unbound equals operator will record the best matching provider.
	// A lower installed slot must not hide a pending ABI transition.
	bind := need.SlotOp == atom.SlotOpEq && need.Subslot == ""
	var best *atom.Version
	supplied := false
	for _, i := range plannedDependencyIndices(p.actions, p.index, need, DomainROOT) {
		action := p.actions[i]
		if bind && action.Atom.Version.Compare(best) <= 0 {
			continue
		}
		best = action.Atom.Version
		supplied = ready(i) || p.r.installedBuildProvider(action, need)
		if supplied && !bind {
			return true
		}
	}
	// A different installed slot can also supply an unqualified dependency.
	node := p.r.installedNode(need.CP(), DomainROOT)
	if node == nil {
		return supplied
	}
	for _, v := range node.Versions {
		if !v.Installed || p.removed[versionActionKey(need.CP(), v)] || !versionAtomMatches(node.Atom, need, v, installedFlags(v)) {
			continue
		}
		if bind && v.Version.Compare(best) <= 0 {
			continue
		}
		if _, replaced := p.r.scheduledReplacement(p.r.graph.Packages[need.CP()], v, DomainROOT); !replaced {
			return true
		}
	}
	return supplied
}

func (p *phaseOrder) satisfied(e *DepEdge, ready func(int) bool) bool {
	match := func(a *atom.Atom) bool {
		if p.supplied(a, ready) {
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

// Prefer an immediately runnable action. Use the EAPI 7 exception only if
// every remaining action in the component needs a deferred provider.
func (p *phaseOrder) readiness(i int, ready func(int) bool) (int, *DepEdge) {
	score := 0
	for _, e := range p.needs(i) {
		if p.satisfied(e, ready) {
			continue
		}
		if e.Type == DepTypeRuntime && e.EAPI == "7" && (e.DepAtom == nil || e.DepAtom.SlotOp != atom.SlotOpEq) && p.satisfied(e, func(j int) bool { return ready(j) || p.circular(i, j) }) {
			score = 1
			continue
		}
		return 2, e
	}
	return score, nil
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
	for i, a := range actions {
		_, missing := p.readiness(i, func(j int) bool {
			return j < i && dependsOnAction(actions, pos, i, j)
		})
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
		r.conflicts = append(r.conflicts, fmt.Sprintf("phase order: %s needs %s %s before %s", a.Atom.CPV(), missing.Type.fieldName(), requirement, phase))
	}
}
