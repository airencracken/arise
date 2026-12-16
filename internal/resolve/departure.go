package resolve

import (
	"fmt"
	"slices"

	"github.com/airencracken/arise/internal/atom"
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
}

func hasRemovalDependencies(old *VersionInfo) bool {
	return old.InstalledRdepend != "" && !old.InstalledNoRemovalHooks && eapi.Lookup(old.InstalledEAPI).Executable
}

func (r *resolver) departures(actions, removals []PkgAction, positions map[string]int) *departureCheck {
	d := &departureCheck{r: r, actions: actions, removals: removals, replaced: make(map[*VersionInfo]int), position: positions}
	if r.config.NoDeps || r.config.BuildPkgOnly || len(actions)+len(removals) < 2 {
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
		node := r.installedNode(a.Atom.CP(), DomainROOT)
		if node == nil {
			continue
		}
		for _, old := range node.Versions {
			if !old.Installed || old.Slot != a.Slot && old.Version.Raw != a.Atom.Version.Raw {
				continue
			}
			d.replaced[old] = i
			if hasRemovalDependencies(old) {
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
			node := r.installedNode(removal.Atom.CP(), DomainROOT)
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
	d.current, d.owner, d.flags = p.old, p.index, installedFlags(p.old)
	field, err := r.parseDependencyField(p.old.InstalledRdepend, p.old.InstalledEAPI, p.node, DepTypeRuntime, false)
	if err != nil {
		if positions != nil {
			r.conflicts = append(r.conflicts, fmt.Sprintf("removal RDEPEND: %v", err))
		}
		return
	}
	for _, dep := range field.deps {
		waits, ok := d.option([]*DepAtom{dep})
		if !ok {
			continue // no usable installed branch to preserve
		}
		if positions == nil && p.index < 0 && len(waits) > 0 {
			rank := d.rank[p.old]
			d.needs[rank] = append(d.needs[rank], removalNeed{p, dep})
			continue
		}
		for _, provider := range waits {
			d.require(p, dep, provider)
		}
	}
}

// Waits use install indices followed by unmerge indices. The latter are
// serial inside a mutation boundary, even with parallel package builds.
func (d *departureCheck) require(p departingPackage, dep *DepAtom, provider int) {
	r, actions := d.r, d.actions
	if d.position != nil {
		var target PkgAction
		if provider < len(actions) {
			target = actions[provider]
		} else {
			target = d.removals[provider-len(actions)]
		}
		r.conflicts = append(r.conflicts, fmt.Sprintf("phase order: %s-%s needs RDEPEND %s through pkg_prerm and pkg_postrm before %s can retire its provider", p.node.Atom.CP(), p.old.Version.Raw, dep.choiceLabel(), target.Atom.CPV()))
		return
	}
	if r.departureOrder == nil {
		r.departureOrder = map[string][]string{}
	}
	id, before := ActionIdentity(actions[provider]), ActionIdentity(actions[d.owner])
	if !slices.Contains(r.departureOrder[id], before) {
		r.departureOrder[id] = append(r.departureOrder[id], before)
	}
}

// Choose a complete installed alternative, preferring one that survives
// without imposing any order. Never take half of a conjunction.
func (d *departureCheck) option(group []*DepAtom) ([]int, bool) {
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
				if w, valid := d.option(branch); valid && (!ok || len(w) < len(required)) {
					required, ok = w, true
					if len(w) == 0 {
						break
					}
				}
			}
		} else {
			required, ok = d.provider(resolveUseDependencies(dep.Atom, d.flags), dep.Block)
		}
		if !ok {
			return nil, false
		}
		waits = append(waits, required...)
	}
	return waits, active
}

func (d *departureCheck) provider(need *atom.Atom, block bool) ([]int, bool) {
	node := d.r.installedNode(need.CP(), DomainROOT)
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
		return i > d.owner && dependsOnAction(d.actions, d.position, i, d.owner)
	}
	for _, prior := range d.removed[d.current] {
		if i > prior && dependsOnAction(d.actions, d.position, i, prior) {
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
