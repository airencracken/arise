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
	position map[string]int // non-nil when auditing the actual waits
	current  *VersionInfo
	owner    int
	flags    map[string]bool
}

func hasRemovalDependencies(old *VersionInfo) bool {
	return old.InstalledRdepend != "" && !old.InstalledNoRemovalHooks && eapi.Lookup(old.InstalledEAPI).Executable
}

func (r *resolver) removalDependencies(actions []PkgAction, positions map[string]int) {
	if r.config.NoDeps || r.config.BuildPkgOnly || len(actions)+len(r.toUninstall) < 2 {
		return
	}
	d := departureCheck{r: r, actions: actions, replaced: make(map[*VersionInfo]int), position: positions}
	for _, p := range d.predecessors() {
		d.check(p)
	}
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
	if len(r.toUninstall) > 0 {
		d.removed = map[*VersionInfo][]int{}
		for _, removal := range mapToSlice(r.toUninstall) {
			if removal.Atom == nil || normalizedActionDomain(removal.Domain) != DomainROOT {
				continue
			}
			node := r.installedNode(removal.Atom.CP(), DomainROOT)
			if node == nil {
				continue
			}
			old := node.GetInstalledVersionForSlot(removal.Slot)
			if old == nil || old.Version.Raw != removal.Atom.Version.Raw {
				continue
			}
			for i, action := range actions {
				if action.Atom != nil && normalizedActionDomain(action.Domain) == DomainROOT && slices.Contains(removal.RemovalBefore, action.Atom.CP()) {
					d.removed[old] = append(d.removed[old], i)
				}
			}
			if requesters := d.removed[old]; len(requesters) > 0 && hasRemovalDependencies(old) {
				owners = append(owners, departingPackage{node, old, requesters[0]})
			}
		}
	}
	return owners
}

func (d *departureCheck) check(p departingPackage) {
	r, actions, positions := d.r, d.actions, d.position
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
		for _, provider := range waits {
			if positions != nil {
				r.conflicts = append(r.conflicts, fmt.Sprintf("phase order: %s-%s needs RDEPEND %s through pkg_prerm and pkg_postrm before %s can retire its provider", p.node.Atom.CP(), p.old.Version.Raw, dep.choiceLabel(), actions[provider].Atom.CPV()))
				continue
			}
			// A blocker unmerge can run at the provider's own commit
			// boundary even if the blocker itself needs the new version.
			if len(d.removed[p.old]) > 0 {
				key := versionActionKey(p.node.Atom.CP(), p.old)
				if removal := r.toUninstall[key]; removal != nil {
					cp := actions[provider].Atom.CP()
					if !slices.Contains(removal.RemovalBefore, cp) {
						removal.RemovalBefore = append(slices.Clone(removal.RemovalBefore), cp)
						slices.Sort(removal.RemovalBefore)
					}
					continue
				}
			}
			if r.departureOrder == nil {
				r.departureOrder = map[string][]string{}
			}
			id, before := ActionIdentity(actions[provider]), ActionIdentity(actions[d.owner])
			if !slices.Contains(r.departureOrder[id], before) {
				r.departureOrder[id] = append(r.departureOrder[id], before)
			}
		}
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
		if requesters := d.removed[old]; len(requesters) > 0 {
			var required []int
			for _, i := range requesters {
				if !d.protected(i) {
					required = append(required, i)
				}
			}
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
	return d.position != nil && i > d.owner && dependsOnAction(d.actions, d.position, i, d.owner)
}
