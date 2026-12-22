package resolve

import (
	"fmt"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/eapi"
)

// PMS 8.1 and 9.2: removal hooks belong to the installed instance. Keep
// its runtime providers until both hooks finish, even if the new recipe
// drops the dependency or changes USE. The same slot may be replaced in
// place, or the installed CPV may move to a different slot.
type departureCheck struct {
	r        *resolver
	actions  []PkgAction
	replaced map[*VersionInfo]int
	removed  map[*VersionInfo][]int
	removals []PkgAction
	rank     map[*VersionInfo]int
	upgrades []departingPackage
	needs    map[int][]removalNeed
	missing  []int          // candidates that could satisfy the current dependency
	placed   []bool         // later unmerges already chosen while building the order backwards
	position map[string]int // non-nil when auditing the actual waits
	current  *VersionInfo
	owner    int
	flags    map[string]bool
	incoming map[string][]int
	out      map[int][]int
	barriers *planPrecedence
	relaxed  bool // accept a provider that the plan must replace first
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
	for _, p := range d.predecessors() {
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
	var lost []string
	for _, dep := range field.deps {
		// A strong blocker forbids overlap even without removal hooks.
		// Preserve the entire choice containing it, including alternatives.
		if p.old.InstalledNoRemovalHooks && !strings.Contains(dep.choiceLabel(), "!!") {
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
		if len(waits) > 0 && d.mayLoseProvider(p, dep) {
			lost = append(lost, d.lostProviders(waits)...)
			continue
		}
		for _, provider := range waits {
			d.require(p, dep, provider)
		}
	}
	if len(lost) > 0 {
		slices.Sort(lost)
		r.warnings = append(r.warnings, fmt.Sprintf("The removal hooks of %s-%s may need packages that are replaced first: %s", p.node.Atom.CP(), p.old.Version.Raw, strings.Join(slices.Compact(lost), ", ")))
	}
}

// Portage replaces a provider before the old consumer when the new consumer
// needs the new provider. Accept that only between two replacements that the
// plan puts in that order. An unordered worker, an unmerge, and a strong
// blocker never qualify.
func (d *departureCheck) mayLoseProvider(p departingPackage, dep *DepAtom) bool {
	if d.position == nil || p.index < 0 || !d.r.config.portageOrder() {
		return false
	}
	d.relaxed = true
	waits, ok := d.option([]*DepAtom{dep}, d.provider)
	d.relaxed = false
	return ok && len(waits) == 0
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
		if d.protected(i) || d.relaxed && d.commits().precedes(i, d.owner) {
			return nil, true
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
	stack := []int{from}
	seen := map[int]bool{}
	for len(stack) > 0 {
		i := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if i == to {
			return true
		}
		if !seen[i] {
			seen[i] = true
			stack = append(stack, d.out[i]...)
		}
	}
	return false
}
