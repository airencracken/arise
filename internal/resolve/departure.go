package resolve

import (
	"fmt"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/eapi"
)

// RemovalWarningPrefix identifies provider losses in reviewed rescue plans.
const RemovalWarningPrefix = "The removal hooks of "

// PMS 8.1 and 9.2: removal hooks belong to the installed instance. Keep
// its runtime providers until both hooks finish, even if the new recipe
// drops the dependency or changes USE. The same slot may be replaced in
// place, or the installed CPV may move to a different slot.
type departureCheck struct {
	r           *resolver
	actions     []PkgAction
	replaced    map[*VersionInfo]int
	removed     map[*VersionInfo][]int
	removals    []PkgAction
	rank        map[*VersionInfo]int
	upgrades    []departingPackage
	needs       map[int][]removalNeed
	missing     []int          // candidates that could satisfy the current dependency
	placed      []bool         // later unmerges already chosen while building the order backwards
	position    map[string]int // non-nil when auditing the actual waits
	current     *VersionInfo
	owner       int
	flags       map[string]bool
	incoming    map[string][]int
	out         map[int][]int
	prior       map[int][]int // removal prerequisites chosen while planning
	barriers    *planPrecedence
	phases      *phaseOrder
	forced      map[int][]bool
	strict      map[int][]bool // forced, without counting unusable deferrals
	owners      []departingPackage
	keep        func(int) bool // hypothetical availability during an ordering probe
	retirements map[int][]int
	choices     []removalNeed // choose providers after fixed requirements
}

func (d *departureCheck) commits() *planPrecedence {
	if d.barriers == nil {
		d.barriers = newPlanPrecedence(d.actions, d.position)
	}
	return d.barriers
}

func hasRemovalDependencies(old *VersionInfo) bool {
	return old.InstalledRdepend != "" && eapi.Lookup(old.InstalledEAPI).Executable &&
		(!old.InstalledNoRemovalHooks || strings.Contains(old.InstalledRdepend, "!!"))
}

func (r *resolver) departures(actions, removals []PkgAction, positions map[string]int) *departureCheck {
	d := &departureCheck{r: r, actions: actions, removals: removals, replaced: make(map[*VersionInfo]int), position: positions}
	if r.config.NoDeps || r.config.BuildPkgOnly || len(actions) == 0 && len(removals) < 2 {
		return d
	}
	d.owners = d.predecessors()
	for _, p := range d.owners {
		if positions == nil && p.index >= 0 {
			d.upgrades = append(d.upgrades, p)
			continue
		}
		d.check(p)
	}
	return d
}

type departingPackage struct {
	node  *PkgNode
	old   *VersionInfo
	index int
}

func (d *departureCheck) predecessors() []departingPackage {
	r, actions := d.r, d.actions
	var owners []departingPackage
	for i, a := range actions {
		if a.Atom == nil || normalizedActionDomain(a.Domain) != DomainROOT {
			continue
		}
		node := r.occupantNode(a.Atom.CP(), DomainROOT)
		if node == nil {
			continue
		}
		for _, old := range node.Versions {
			if !old.Installed || old.Slot != a.Slot && old.Version.Raw != a.Atom.Version.Raw {
				continue
			}
			d.replaced[old] = i
			// Even a single in-place replacement can violate an old
			// strong blocker. No other providers can leave in that case.
			if hasRemovalDependencies(old) && (len(actions)+len(d.removals) > 1 || strings.Contains(old.InstalledRdepend, "!!")) {
				owners = append(owners, departingPackage{node, old, i})
			}
		}
	}
	// A blocker unmerge runs before the first requester. Protect an
	// installed provider from every requester that could retire it.
	if len(d.removals) > 0 {
		d.rank = map[*VersionInfo]int{}
		d.needs = map[int][]removalNeed{}
		d.removed = map[*VersionInfo][]int{}
		for rank, removal := range d.removals {
			if removal.Atom == nil || normalizedActionDomain(removal.Domain) != DomainROOT {
				continue
			}
			node := r.occupantNode(removal.Atom.CP(), DomainROOT)
			if node == nil {
				continue
			}
			old := exactDeparture(node, removal)
			if old == nil {
				continue
			}
			d.rank[old] = rank
			d.removed[old] = d.requesters(removal)
			if hasRemovalDependencies(old) {
				owners = append(owners, departingPackage{node, old, -1})
			}
		}
	}
	return owners
}

func (d *departureCheck) requesters(removal PkgAction) []int {
	var result []int
	for i, a := range d.actions {
		if a.Atom != nil && normalizedActionDomain(a.Domain) == DomainROOT && slices.Contains(removal.RemovalBefore, a.Atom.CP()) {
			result = append(result, i)
		}
	}
	return result
}

// A damaged VDB can have more than one installed version in the
// same slot. Only the exact instance named by the action is departing.
func exactDeparture(node *PkgNode, a PkgAction) *VersionInfo {
	for _, v := range node.Versions {
		if v.Installed && v.Slot == a.Slot && v.Version.Raw == a.Atom.Version.Raw && (a.Repository == "" || v.Repository == a.Repository) {
			return v
		}
	}
	return nil
}

func (d *departureCheck) check(p departingPackage) {
	r, positions := d.r, d.position
	if _, unmerged := d.rank[p.old]; unmerged && p.index >= 0 {
		return // it leaves by its own unmerge, which is checked separately
	}
	d.current, d.owner, d.flags = p.old, p.index, installedFlags(p.old)
	field, err := r.parseDependencyField(p.old.InstalledRdepend, p.old.InstalledEAPI, p.node, DepTypeRuntime, depstring.InstalledDependencies)
	if err != nil {
		if positions != nil {
			r.conflicts = append(r.conflicts, fmt.Sprintf("removal RDEPEND: %v", err))
		}
		return
	}
	var requirements, replacements []string
	for _, dep := range field.deps {
		// A strong blocker forbids overlap even without removal hooks.
		// Preserve the entire choice containing it, including alternatives.
		if p.old.InstalledNoRemovalHooks && !strings.Contains(dep.choiceLabel(), "!!") {
			continue
		}
		if positions == nil && p.index >= 0 && len(dep.choices) > 0 {
			d.choices = append(d.choices, removalNeed{p, dep})
			continue
		}
		waits, ok := d.option([]*DepAtom{dep}, d.provider)
		if !ok {
			continue // no usable installed branch to preserve
		}
		if p.index >= 0 && len(waits) > 0 && len(dep.choices) > 0 && d.switchProvider(dep, waits) {
			continue
		}
		if positions == nil && p.index < 0 && len(waits) > 0 {
			rank := d.rank[p.old]
			d.needs[rank] = append(d.needs[rank], removalNeed{p, dep})
			continue
		}
		if d.mayLoseProvider(dep, waits) {
			requirements = append(requirements, dep.choiceLabel())
			replacements = append(replacements, d.lostProviders(waits)...)
			continue
		}
		for _, provider := range waits {
			d.require(p, dep, provider)
		}
	}
	if len(replacements) > 0 {
		slices.Sort(requirements)
		slices.Sort(replacements)
		r.warnings = append(r.warnings, fmt.Sprintf(RemovalWarningPrefix+"%s-%s may need %s. This plan installs %s first.",
			p.node.Atom.CP(), p.old.Version.Raw, strings.Join(slices.Compact(requirements), ", "), strings.Join(slices.Compact(replacements), ", ")))
	}
}

// A supplied prerequisite is evidence of order, never of necessity.
// Try every installed and incoming alternative before accepting the loss.
func (d *departureCheck) mayLoseProvider(dep *DepAtom, waits []int) bool {
	if len(waits) == 0 || d.position == nil || d.owner < 0 || !d.r.config.portageOrder() || strings.Contains(dep.choiceLabel(), "!!") {
		return false
	}
	for _, i := range waits {
		if i >= len(d.actions) || !d.commits().precedes(i, d.owner) || d.unmergesFor(i) || !d.requires(i, d.owner) {
			return false
		}
	}
	d.keep = func(i int) bool { return !d.requires(i, d.owner) }
	defer func() { d.keep = nil }()
	_, possible := d.option([]*DepAtom{dep}, func(need *atom.Atom, leaf *DepAtom) ([]int, bool) {
		if w, ok := d.provider(need, leaf); ok && len(w) == 0 {
			return nil, true
		}
		if !leaf.Block {
			for _, i := range d.candidates(need) {
				if i != d.owner && !d.requires(d.owner, i) {
					return nil, true
				}
			}
		}
		return nil, false
	})
	return !possible
}

// Withhold one replacement and propagate the resulting phase failures.
// Other actions are optimistically available, even if the supplied plan
// scheduled them late. Independent removal obligations also constrain
// the order (two old packages can pin one another).
func (d *departureCheck) requires(first, last int) bool {
	if d.phases == nil {
		d.phases = d.r.newPhaseOrder(d.actions)
		d.forced, d.strict = make(map[int][]bool), make(map[int][]bool)
	}
	if blocked := d.forced[first]; blocked != nil {
		return blocked[last]
	}
	// The usual case is a direct ABI or version pin. Avoid walking
	// the entire world for each such warning.
	if score, _ := d.phases.readiness(last, func(i int) bool { return i != first }); score == 2 {
		return true
	}
	if d.retirements == nil {
		d.indexRetirements()
	}
	return d.withhold(first, true)[last]
}

func (d *departureCheck) withhold(first int, deferrals bool) []bool {
	cache := d.strict
	if deferrals {
		cache = d.forced
	}
	if blocked := cache[first]; blocked != nil {
		return blocked
	}
	outer, queued := d.phases.blocked, d.phases.queued
	defer func() { d.phases.blocked, d.phases.queued = outer, queued }()
	d.phases.blocked, d.phases.queued = nil, nil
	blocked := make([]bool, len(d.actions))
	blocked[first] = true
	ready := func(i int) bool { return !blocked[i] }
	pending := map[int][]int{}
	for changed := true; changed; {
		changed = false
		for i, after := range d.retirements {
			if blocked[i] {
				for _, j := range after {
					if !blocked[j] {
						blocked[j], changed = true, true
					}
				}
			}
		}
		if changed {
			continue
		}
		for i := range d.actions {
			if !blocked[i] {
				// Withheld actions have not committed. Their installed
				// versions can still bootstrap an outside consumer. So
				// can those of a cycle that need not start before it.
				if deferrals {
					d.phases.queued = func(j int) bool { return !d.withhold(j, false)[i] }
				}
				d.phases.checkBootstrap(i, pending, func(j, k int) bool {
					if j == i {
						return blocked[k]
					}
					return ready(j) && k == i
				})
				switch score, _ := d.phases.readiness(i, ready); score {
				case 1:
					group := d.phases.cycles[i]
					if deferrals && pending[group] == nil {
						pending[group] = d.phases.components[group]
						changed = true
					}
				case 2:
					blocked[i], changed = true, true
				}
			}
		}
	}
	cache[first] = blocked
	return blocked
}

// Only a unique old provider creates a mandatory retirement edge.
// Other slots and alternatives must not manufacture a replacement cycle.
func (d *departureCheck) indexRetirements() {
	d.retirements = map[int][]int{}
	old := *d
	old.position = nil
	for _, p := range d.owners {
		if p.index < 0 || p.old.InstalledNoRemovalHooks {
			continue
		}
		field, err := d.r.parseDependencyField(p.old.InstalledRdepend, p.old.InstalledEAPI, p.node, DepTypeRuntime, depstring.InstalledDependencies)
		if err != nil {
			continue
		}
		old.owner, old.current, old.flags = p.index, p.old, installedFlags(p.old)
		for _, dep := range field.deps {
			if dep.Block || len(dep.choices) > 0 {
				continue
			}
			old.keep = nil
			waits, ok := old.option([]*DepAtom{dep}, old.provider)
			if !ok || len(waits) != 1 || d.unmergesFor(waits[0]) {
				continue
			}
			old.keep = func(i int) bool { return i != waits[0] }
			if remaining, _ := old.option([]*DepAtom{dep}, old.provider); len(remaining) > 0 {
				d.retirements[p.index] = append(d.retirements[p.index], waits[0])
			}
		}
	}
}

func (d *departureCheck) lostProviders(waits []int) []string {
	var lost []string
	for _, i := range waits {
		if i < len(d.actions) {
			lost = append(lost, d.actions[i].Atom.CPV())
		}
	}
	return lost
}

// Waits use install indices followed by unmerge indices. The latter are
// serial inside a mutation boundary, even with parallel package builds.
func (d *departureCheck) require(p departingPackage, dep *DepAtom, provider int) {
	r, actions := d.r, d.actions
	if d.position != nil {
		r.phaseFailures = append(r.phaseFailures, p.index)
		if provider == p.index {
			r.conflicts = append(r.conflicts, fmt.Sprintf("phase order: %s-%s still requires %s when %s enters pkg_preinst", p.node.Atom.CP(), p.old.Version.Raw, dep.choiceLabel(), actions[provider].Atom.CPV()))
			return
		}
		var target PkgAction
		if provider < len(actions) {
			target = actions[provider]
		} else {
			target = d.removals[provider-len(actions)]
		}
		r.conflicts = append(r.conflicts, fmt.Sprintf("phase order: %s-%s needs RDEPEND %s through pkg_prerm and pkg_postrm before %s can retire its provider", p.node.Atom.CP(), p.old.Version.Raw, dep.choiceLabel(), target.Atom.CPV()))
		return
	}
	if provider != d.owner {
		d.order(d.owner, provider)
		if strings.Contains(dep.choiceLabel(), "!!") || d.unmergesFor(provider) {
			if r.firmDepartures == nil {
				r.firmDepartures = map[[2]string]bool{}
			}
			r.firmDepartures[[2]string{ActionIdentity(actions[d.owner]), ActionIdentity(actions[provider])}] = true
		}
	}
}

func (d *departureCheck) unmergesFor(i int) bool {
	for _, requesters := range d.removed {
		if slices.Contains(requesters, i) {
			return true
		}
	}
	return false
}

func (d *departureCheck) order(first, last int) {
	r := d.r
	if r.departureOrder == nil {
		r.departureOrder = map[string][]string{}
	}
	id, before := ActionIdentity(d.actions[last]), ActionIdentity(d.actions[first])
	if !slices.Contains(r.departureOrder[id], before) {
		r.departureOrder[id] = append(r.departureOrder[id], before)
		if d.prior == nil {
			d.prior = map[int][]int{}
		}
		d.prior[last] = append(d.prior[last], first)
		if d.out != nil {
			d.out[first] = append(d.out[first], last)
		}
	}
}

// Choose a complete alternative, preferring one that survives
// without imposing any order. Never take half of a conjunction.
func (d *departureCheck) option(group []*DepAtom, match func(*atom.Atom, *DepAtom) ([]int, bool)) ([]int, bool) {
	var waits []int
	active := false
	for _, dep := range group {
		if dep.UseCond != "" && !conditionsEnabled(d.flags, dep.UseCond) {
			continue
		}
		active = true
		var required []int
		var ok bool
		if len(dep.choices) > 0 {
			for _, branch := range dep.choices {
				if w, valid := d.option(branch, match); valid && (!ok || len(w) < len(required)) {
					required, ok = w, true
					if len(w) == 0 {
						break
					}
				}
			}
		} else {
			required, ok = match(resolveUseDependencies(dep.Atom, d.flags), dep)
		}
		if !ok {
			return nil, false
		}
		waits = append(waits, required...)
	}
	return waits, active || matchesWithoutActiveLeaves(group, d.flags)
}

func (d *departureCheck) provider(need *atom.Atom, dep *DepAtom) ([]int, bool) {
	waits, ok := d.installedProvider(need, dep.Block)
	if !ok || !dep.StrongBlock {
		return waits, ok
	}
	for _, i := range d.candidates(need) {
		if !slices.Contains(d.removed[d.current], i) && !d.protected(i) {
			waits = append(waits, i)
		}
	}
	return waits, true
}

func (d *departureCheck) installedProvider(need *atom.Atom, block bool) ([]int, bool) {
	node := d.r.occupantNode(need.CP(), DomainROOT)
	if node == nil {
		return nil, block
	}
	var waits []int
	for _, old := range node.Versions {
		if !old.Installed || !versionAtomMatches(node.Atom, need, old, installedFlags(old)) {
			continue
		}
		if block {
			return nil, false
		}
		if rank, removed := d.rank[old]; removed {
			if d.placed != nil && !d.placed[rank] && old != d.current {
				d.missing = append(d.missing, rank)
				continue
			}
			required := d.removalWaits(old, rank)
			if len(required) == 0 {
				return nil, true
			}
			if waits == nil || len(required) < len(waits) || len(required) == len(waits) && slices.Compare(required, waits) < 0 {
				waits = required
			}
			continue
		}
		i, changes := d.replaced[old]
		if !changes || i == d.owner || slices.Contains(d.removed[d.current], i) {
			return nil, true
		}
		next := d.actions[i]
		if (need.Repo == "" || need.Repo == next.Repository) && atomMatches(next.Atom, need, next.Slot, next.Subslot, next.UseFlags, next.Atom.Version) {
			return nil, true
		}
		if d.protected(i) {
			return nil, true
		}
		// An unqualified atom can match several installed slots.
		// Prefer a slot whose upgrade can wait for the owner.
		if len(waits) == 1 && d.position == nil && d.owner >= 0 && i != waits[0] {
			if d.out == nil {
				d.out = d.r.plannedOrderGraph(d.actions)
			}
			first, second := d.reaches(waits[0], d.owner), d.reaches(i, d.owner)
			if first != second {
				if first {
					waits[0] = i
				}
				continue
			}
		}
		if len(waits) != 1 || i < waits[0] {
			waits = []int{i}
		}
	}
	if len(waits) == 0 {
		return nil, block
	}
	return waits, true
}

func (d *departureCheck) protected(i int) bool {
	if d.keep != nil {
		return d.keep(i)
	}
	if d.position == nil {
		return false
	}
	if d.owner >= 0 {
		return d.commits().precedes(d.owner, i)
	}
	for _, prior := range d.removed[d.current] {
		if d.commits().precedes(prior, i) {
			return true
		}
	}
	return false
}

func (d *departureCheck) removalWaits(old *VersionInfo, rank int) []int {
	owner, alsoRemoved := d.rank[d.current]
	if !alsoRemoved {
		var waits []int
		for _, i := range d.removed[old] {
			if !d.protected(i) {
				waits = append(waits, i)
			}
		}
		return waits
	}
	if old == d.current {
		return nil
	}
	if d.position == nil || !d.removedFirst(owner, rank, old) {
		return []int{len(d.actions) + rank}
	}
	return nil
}

func (d *departureCheck) removedFirst(owner, provider int, old *VersionInfo) bool {
	triggers := d.removed[old]
	if len(triggers) == 0 {
		return owner < provider
	}
	for _, i := range triggers {
		if d.protected(i) {
			continue
		}
		if !slices.Contains(d.removed[d.current], i) {
			return false
		}
		early := d.actions[i].BeforeBuildRemovals
		a, b := slices.Contains(early, ActionIdentity(d.removals[owner])), slices.Contains(early, ActionIdentity(d.removals[provider]))
		if a != b {
			if !a {
				return false
			}
		} else if owner >= provider {
			return false
		}
	}
	return true
}

// Settle choices with only one viable branch before deciding which
// providers to keep for the flexible ones. A later build requirement
// can otherwise invalidate a wait that several choices were sharing.
func (d *departureCheck) orderAlternatives() {
	pending := d.choices
	for _, final := range []bool{false, true} {
		next := pending[:0]
		for _, need := range pending {
			p, dep := need.owner, need.dep
			d.current, d.owner, d.flags = p.old, p.index, installedFlags(p.old)
			waits, ok := d.option([]*DepAtom{dep}, d.provider)
			if !ok || len(waits) == 0 {
				continue
			}
			waits, covered := d.preferInstalled(dep, waits)
			if !covered && !final && len(pending) > 1 && d.anotherProvider(dep, waits) {
				next = append(next, need)
				continue
			}
			if !d.switchProvider(dep, waits) {
				for _, i := range waits {
					d.require(p, dep, i)
				}
			}
		}
		pending = next
	}
}

func (d *departureCheck) anotherProvider(dep *DepAtom, waits []int) bool {
	_, ok := d.option([]*DepAtom{dep}, func(need *atom.Atom, leaf *DepAtom) ([]int, bool) {
		w, valid := d.provider(need, leaf)
		for _, i := range w {
			if slices.Contains(waits, i) || d.reaches(i, d.owner) && d.forcedBefore(i, d.owner) {
				return nil, false
			}
		}
		return w, valid
	})
	return ok
}

// A shortest branch can force a cycle even when another installed
// branch can simply wait. Keep the entire alternative together.
func (d *departureCheck) preferInstalled(dep *DepAtom, waits []int) ([]int, bool) {
	if d.out == nil {
		d.out = d.r.plannedOrderGraph(d.actions)
	}
	forced := func(i int) bool {
		return d.forcedBefore(i, d.owner)
	}
	free := func(i int) bool {
		return i < len(d.actions) && reachesAction(d.prior, i, func(j int) bool { return j == d.owner }) && !forced(i)
	}
	if alternative, ok := d.option([]*DepAtom{dep}, func(need *atom.Atom, leaf *DepAtom) ([]int, bool) {
		w, ok := d.provider(need, leaf)
		return w, ok && !slices.ContainsFunc(w, func(i int) bool { return !free(i) })
	}); ok {
		return alternative, true // another requirement already imposes this order
	}
	// The planned graph includes every possible edge. If each branch looks
	// circular there, one that the new owner does not need can still wait.
	for _, circular := range []func(int) bool{
		func(i int) bool { return d.reaches(i, d.owner) },
		forced,
	} {
		if !slices.ContainsFunc(waits, circular) {
			return waits, false
		}
		alternative, ok := d.option([]*DepAtom{dep}, func(need *atom.Atom, leaf *DepAtom) ([]int, bool) {
			w, ok := d.provider(need, leaf)
			return w, ok && !slices.ContainsFunc(w, circular)
		})
		if ok {
			return alternative, false
		}
	}
	return waits, false
}

// A provider needed by any predecessor must also arrive before the
// owner. Use the chosen waits for planning only. Both auditors still
// derive necessity independently of these scheduling decisions.
func (d *departureCheck) forcedBefore(first, last int) bool {
	return first < len(d.actions) && reachesAction(d.prior, last, func(i int) bool {
		// An old package may itself lose a provider. Its requested
		// wait cannot bring its own build dependencies ahead of that
		// provider when the build requires the opposite order.
		return i == first || d.requires(first, i) && (i == last || !d.requires(last, i))
	})
}

// A replacement may need to build against the very upgrade that removes
// its old provider. Before imposing the opposite order, look for a whole
// alternative supplied by surviving packages and earlier commits.
func (d *departureCheck) switchProvider(dep *DepAtom, waits []int) bool {
	if d.position == nil && d.out == nil {
		d.out = d.r.plannedOrderGraph(d.actions)
	}
	first, ok := d.option([]*DepAtom{dep}, func(need *atom.Atom, leaf *DepAtom) ([]int, bool) {
		return d.beforeCleanup(need, leaf, waits)
	})
	if len(first) > 0 && !slices.ContainsFunc(waits, func(i int) bool { return d.reaches(i, d.owner) }) {
		return false // keep the old provider without creating a cycle
	}
	if ok {
		for _, i := range first {
			d.order(i, d.owner)
		}
	}
	return ok
}

func (d *departureCheck) candidates(need *atom.Atom) []int {
	if d.incoming == nil {
		d.incoming = make(map[string][]int)
		for i, a := range d.actions {
			if a.Atom != nil {
				d.incoming[a.Atom.CP()] = append(d.incoming[a.Atom.CP()], i)
			}
		}
	}
	return plannedDependencyIndices(d.actions, d.incoming, need, DomainROOT)
}

func (d *departureCheck) beforeCleanup(need *atom.Atom, dep *DepAtom, retirements []int) ([]int, bool) {
	if waits, ok := d.provider(need, dep); ok && len(waits) == 0 {
		return nil, true
	}
	if dep.Block {
		return nil, false
	}
	var extra []int
	for _, i := range d.candidates(need) {
		if i == d.owner {
			continue
		}
		// Commits cannot interleave. If every way to lose the old
		// branch requires this provider first, cleanup may run on
		// either side of the transition without another barrier.
		if d.earlier(i, d.owner) || !slices.ContainsFunc(retirements, func(j int) bool { return !d.earlier(i, j) }) {
			return nil, true
		}
		if d.position == nil && extra == nil && !d.reaches(d.owner, i) {
			extra = []int{i}
		}
	}
	return extra, extra != nil
}

func (d *departureCheck) earlier(i, j int) bool {
	if d.position != nil {
		return d.commits().precedes(i, j)
	}
	return i != j && d.reaches(i, j) && !d.reaches(j, i)
}

func (d *departureCheck) reaches(from, to int) bool {
	return reachesAction(d.out, from, func(i int) bool { return i == to })
}

func reachesAction(edges map[int][]int, from int, match func(int) bool) bool {
	stack := []int{from}
	seen := map[int]bool{}
	for len(stack) > 0 {
		i := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if seen[i] {
			continue
		}
		if match(i) {
			return true
		}
		seen[i] = true
		stack = append(stack, edges[i]...)
	}
	return false
}
