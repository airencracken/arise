package planvalidate

import (
	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/eapi"
)

// Check positive dependencies against scheduler barriers independently of
// the resolver. A provider in the final ROOT might still be queued when
// another worker enters pkg_setup or pkg_preinst (PMS 8.1).
type phaseTransitions struct {
	fixture   *Fixture
	actions   []Action
	positions map[string]int
	incoming  map[string]int
	old       map[string]Package
	cycles    map[string][]Edge
	deferred  map[int]depstring.DepNode
	consumer  *int
	probing   map[string]bool
	blocked   map[int]bool
	ancestors []uint64
	withheld  []bool // hypothetical phase availability, independent of supplied waits
	queued    func(provider, consumer int) bool
}

func indexPhaseTransitions(f *Fixture, actions []Action) *phaseTransitions {
	if len(actions) == 0 {
		return nil
	}
	t := &phaseTransitions{fixture: f, actions: actions, positions: make(map[string]int), incoming: make(map[string]int)}
	for i, a := range actions {
		if a.Kind != ActionInstall {
			continue
		}
		t.incoming[packageIdentity(a.Package)] = i
		if a.ID != "" {
			t.positions[a.ID] = i
		}
	}
	return t
}

// precedes accepts only an explicit prerequisite chain. Each action's
// ancestors are collected once because every dependency edge asks.
func (t *phaseTransitions) precedes(provider, owner int) bool {
	if t.withheld != nil {
		return !t.withheld[provider]
	}
	if provider >= owner || t.actions[provider].ID == "" {
		return false
	}
	words := (len(t.actions) + 63) / 64
	if t.ancestors == nil {
		t.ancestors = make([]uint64, words*len(t.actions))
		for i, a := range t.actions {
			row := t.ancestors[i*words : (i+1)*words]
			for _, id := range a.Prerequisites {
				j, ok := t.positions[id]
				if !ok || j >= i {
					continue
				}
				row[j/64] |= 1 << (j % 64)
				for w, bits := range t.ancestors[j*words : (j+1)*words] {
					row[w] |= bits
				}
			}
		}
	}
	return t.ancestors[owner*words+provider/64]&(1<<(provider%64)) != 0
}

func (t *phaseTransitions) previous(cpv string) (Package, bool) {
	if t.old == nil {
		t.old = make(map[string]Package)
		for _, p := range t.fixture.Installed {
			t.old[p.CPV] = p
		}
	}
	p, ok := t.old[cpv]
	return p, ok
}

// If both versions in a slot satisfy the same requirement, an upgrade
// need not finish first. Use the installed flags, not the proposed flags.
func (t *phaseTransitions) priorMatches(provider int, need *atom.Atom, owner *Package) bool {
	a := t.actions[provider]
	if a.Replaces == "" {
		return false
	}
	old, ok := t.previous(a.Replaces)
	if !ok || old.Slot != a.Package.Slot {
		return false
	}
	if need.SlotOp == atom.SlotOpEq && atom.EffectiveSubslot(old.Slot, old.Subslot) != atom.EffectiveSubslot(a.Package.Slot, a.Package.Subslot) {
		return false
	}
	v, err := parseCPV(old.CPV)
	return err == nil && matches(v, old, need) && useDependenciesMatch(old, need.UseFlags, owner)
}

// PMS 8.1 defers a circular RDEPEND in EAPI 7 only. Portage does so in any.
func (t *phaseTransitions) deferrable(p Package) bool {
	return p.EAPI == "7" || t.fixture.Request.portageOrder()
}

// Even an upgrade listed after its consumer can run first. Discover
// possible runtime-cycle deferrals before checking consumers in canonical order.
func (t *phaseTransitions) findDeferred(state packageState) {
	if t == nil || t.fixture.Request.PartialMode == "nodeps" {
		return
	}
	state.phaseClass = "RDEPEND"
	t.probing = map[string]bool{}
	for _, i := range t.incoming {
		p := t.actions[i].Package
		if raw := p.Dependencies["RDEPEND"]; t.deferrable(p) && raw != "" {
			if node, err := parseDependencyField(raw, "RDEPEND", p, true); err == nil {
				var ignored []Violation
				validateNode(node, p, state, &ignored)
			}
		}
	}
	members := t.probing
	t.probing = nil
	if len(members) == 0 {
		return
	}
	// Propagate only along runtime edges within a bootstrap cycle.
	// Outside users have their own phase checks. Build tools needed
	// by the provider need not remain installed for its consumers.
	for changed := true; changed; {
		changed = false
		for _, i := range t.incoming {
			p := t.actions[i].Package
			if members[p.CPV] || p.Dependencies["RDEPEND"] == "" {
				continue
			}
			for _, e := range t.cycles[p.CPV] {
				if e.Class != "RDEPEND" {
					continue
				}
				if members[e.To] && t.reaches(e.To, p.CPV) {
					members[p.CPV] = true
					changed = true
					break
				}
			}
		}
	}
	t.deferred = make(map[int]depstring.DepNode, len(members))
	for _, i := range t.incoming {
		p := t.actions[i].Package
		if members[p.CPV] {
			if node, err := parseDependencyField(p.Dependencies["RDEPEND"], "RDEPEND", p, true); err == nil {
				t.deferred[i] = node
			}
		}
	}
}

// Derive the EAPI 7 runtime-cycle exception from dependency expressions,
// never from the very prerequisite list being audited. Ignore PDEPEND,
// inactive branches, binary build tools and separate build roots.
func (t *phaseTransitions) runtimeCycle(state packageState, from, to string) bool {
	if t.cycles == nil {
		edges := map[string][]Edge{}
		state.order = nil
		state.phaseClass = ""
		state.before = nil
		graph := installedGraph{state: state, ids: map[string]*atom.Atom{}, edges: edges}
		for _, group := range state.byCP {
			for _, pkg := range group {
				id, err := parseCPV(pkg.CPV)
				if err != nil {
					return false
				}
				graph.ids[pkg.CPV] = id
			}
		}
		for _, i := range t.incoming {
			p := t.actions[i].Package
			fields := map[string]string{"RDEPEND": p.Dependencies["RDEPEND"]}
			for _, class := range []string{"DEPEND", "BDEPEND", "IDEPEND"} {
				if eapi.Lookup(p.EAPI).IgnoresDependency(class) || p.MergeType == "binary" && class != "IDEPEND" {
					continue
				}
				if root, ok := dependencyDomainState(*t.fixture, class, p.EAPI, state); ok && !root.separateRoot {
					fields[class] = p.Dependencies[class]
				}
			}
			p.Dependencies = fields
			if err := graph.add(p); err != nil {
				return false
			}
		}
		t.cycles = edges
	}
	return t.reaches(from, to)
}

func (t *phaseTransitions) reaches(from, to string) bool {
	seen := map[string]bool{}
	stack := []string{from}
	for len(stack) > 0 {
		cpv := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if cpv == to {
			return true
		}
		if seen[cpv] {
			continue
		}
		seen[cpv] = true
		for _, edge := range t.cycles[cpv] {
			stack = append(stack, edge.To)
		}
	}
	return false
}

func (t *phaseTransitions) pendingAfter(i, consumer int) bool {
	if t.withheld != nil {
		return t.withheld[i]
	}
	return t.precedes(consumer, i)
}

// Check the runtime closure at the external consumer's guaranteed start
// time. A provider's own earlier start time may have used the EAPI 7
// exception. Keep alternative branches intact when a candidate falls out.
func (t *phaseTransitions) usable(state packageState, provider, consumer int) bool {
	if t.deferred[provider] == nil || t.pendingAfter(provider, consumer) {
		return true
	}
	start := t.actions[provider].Package.CPV
	if t.reaches(start, t.actions[consumer].Package.CPV) && t.reaches(t.actions[consumer].Package.CPV, start) {
		return true // bootstrap within this cycle
	}
	probe := *t
	probe.consumer = &consumer
	probe.blocked = map[int]bool{}
	state.order, state.before, state.phaseClass = &probe, nil, "RDEPEND"
	for changed := true; changed; {
		changed = false
		for i, node := range t.deferred {
			if probe.blocked[i] || t.pendingAfter(i, consumer) {
				continue
			}
			var issues []Violation
			if !validateNode(node, t.actions[i].Package, state, &issues) {
				probe.blocked[i], changed = true, true
			}
		}
	}
	return !probe.blocked[provider]
}

func (state packageState) available(need *atom.Atom, owner *Package, provider Package) bool {
	if state.departure != nil {
		return state.departure.survives(provider, need, owner)
	}
	if state.phaseClass == "" || state.order == nil {
		return true
	}
	t := state.order
	i, changes := t.incoming[packageIdentity(provider)]
	if !changes {
		return true
	}
	j, installing := t.incoming[packageIdentity(*owner)]
	// Only a deferred or blocked provider can need the old version
	// instead of the incoming one. Testing whether it can stay queued
	// walks the whole plan for each distinct provider.
	if t.queued != nil && (t.blocked[i] || t.deferred[i] != nil) && t.priorMatches(i, need, owner) {
		at := j
		if t.consumer != nil {
			at = *t.consumer
		}
		if at == i || t.queued(i, at) {
			return true
		}
	}
	if t.consumer != nil {
		return !t.blocked[i] && (i == j || t.precedes(i, j) || t.precedes(i, *t.consumer) || t.priorMatches(i, need, owner))
	}
	if !installing {
		return true
	}
	if t.precedes(i, j) || t.priorMatches(i, need, owner) {
		return t.usable(state, i, j)
	}
	cycle := need.SlotOp != atom.SlotOpEq && t.deferrable(*owner) && state.phaseClass == "RDEPEND" && t.runtimeCycle(state, provider.CPV, owner.CPV)
	if cycle && t.probing != nil {
		t.probing[owner.CPV] = true
	}
	return cycle
}

// For :=, checking that the final provider is usable is insufficient.
// Before it commits, its predecessor may rank below a competing slot.
// Conversely, an outgoing version of a different slot may still outrank
// the predicted provider until its own replacement has committed.
func (state packageState) bindingAvailable(need *atom.Atom, owner *Package, best Package) bool {
	if !state.available(need, owner, best) {
		return false
	}
	t := state.order
	if t == nil || t.consumer != nil || need.Slot != "" {
		return true
	}
	j, installing := t.incoming[packageIdentity(*owner)]
	if !installing {
		return true
	}
	id, err := parseCPV(best.CPV)
	if err != nil {
		return false
	}
	floor := id.Version
	if i, changes := t.incoming[packageIdentity(best)]; changes && !t.precedes(i, j) {
		// available already checked that the previous build matches and
		// supplies the same slot and sub-slot.
		old, err := parseCPV(t.actions[i].Replaces)
		if err != nil {
			return false
		}
		if old.Version.Compare(floor) < 0 {
			floor = old.Version
		}
	}
	rival := func(p Package) bool {
		if p.Slot == best.Slot {
			return false
		}
		v, err := parseCPV(p.CPV)
		return err == nil && v.Version.Compare(floor) >= 0 && matches(v, p, need) && useDependenciesMatch(p, need.UseFlags, owner)
	}
	for _, pkg := range state.byCP[need.CP()] {
		if rival(pkg) {
			return false
		}
		i, changes := t.incoming[packageIdentity(pkg)]
		if !changes || t.precedes(i, j) {
			continue
		}
		a := t.actions[i]
		if a.Replaces != "" {
			if old, ok := t.previous(a.Replaces); ok && rival(old) {
				return false
			}
		}
		if a.AlsoReplacesSlot != "" {
			if old, ok := t.previous(pkg.CPV); ok && rival(old) {
				return false
			}
		}
	}
	return true
}
