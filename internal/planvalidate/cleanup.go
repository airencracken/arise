package planvalidate

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/depstring"
)

// CleanupGraph contains installed identities only. Never use a repository
// version to satisfy a requirement of a package that will stay installed.
type CleanupGraph struct {
	installed     []Package
	full, outside packageState
	atoms         map[string]*atom.Atom
	providers     map[string][]string
	recipeGuards  map[string][]string
	allProviders  bool
}

type CleanupResult struct {
	Remove        []string
	Kept          map[string]string
	Before, After int
}

// Prefer already installed providers outside the candidate pool. A later
// selection may narrow that pool, but must never expand it implicitly.
func NewCleanupGraph(installed []Package, pool []string) (*CleanupGraph, error) {
	return newCleanupGraph(installed, pool, false)
}

func newCleanupGraph(installed []Package, pool []string, allProviders bool) (*CleanupGraph, error) {
	g := &CleanupGraph{installed: installed, full: newPackageState(installed), atoms: map[string]*atom.Atom{}, providers: map[string][]string{}, allProviders: allProviders}
	candidates := map[string]bool{}
	for _, id := range pool {
		candidates[id] = true
	}
	var outside []Package
	for _, p := range installed {
		a, err := parseCPV(p.CPV)
		if err != nil {
			return nil, err
		}
		if g.atoms[p.CPV] != nil {
			return nil, fmt.Errorf("duplicate installed identity %q", p.CPV)
		}
		g.atoms[p.CPV] = a
		if !candidates[p.CPV] {
			outside = append(outside, p)
		}
	}
	g.outside = newPackageState(outside)
	for _, p := range installed {
		for _, class := range []string{"RDEPEND", "PDEPEND", "DEPEND", "BDEPEND", "IDEPEND"} {
			raw := strings.TrimSpace(p.Dependencies[class])
			if raw == "" {
				continue
			}
			node, err := depstring.Parse(raw)
			if err != nil {
				return nil, fmt.Errorf("%s %s: %w", p.CPV, class, err)
			}
			if err := g.track(p, node); err != nil {
				return nil, fmt.Errorf("%s %s: %w", p.CPV, class, err)
			}
		}
		slices.Sort(g.providers[p.CPV])
		g.providers[p.CPV] = slices.Compact(g.providers[p.CPV])
	}
	return g, nil
}

// On already damaged roots preserve matching identities even if their
// current USE metadata cannot satisfy the whole requirement.
func (g *CleanupGraph) best(state packageState, a *atom.Atom, owner *Package, checkUse bool) string {
	best := ""
	for _, p := range state.byCP[a.CP()] {
		candidate := g.atoms[p.CPV]
		if !matches(candidate, p, a) || checkUse && !useDependenciesMatch(p, a.UseFlags, owner) {
			continue
		}
		if best == "" || candidate.Version.Compare(g.atoms[best].Version) > 0 {
			best = p.CPV
		}
	}
	return best
}

func (g *CleanupGraph) allMatches(a *atom.Atom, visit func(string)) {
	for _, p := range g.full.byCP[a.CP()] {
		if matches(g.atoms[p.CPV], p, a) {
			visit(p.CPV)
		}
	}
}

func (g *CleanupGraph) track(p Package, node depstring.DepNode) error {
	var children []depstring.DepNode
	switch n := node.(type) {
	case *depstring.AtomDep:
		a, err := atom.ParsePackageAtom(n.Atom)
		if err != nil {
			return err
		}
		if g.allProviders {
			g.allMatches(a, func(id string) {
				if id != p.CPV {
					g.providers[p.CPV] = append(g.providers[p.CPV], id)
				}
			})
			return nil
		}
		id := g.best(g.outside, a, &p, true)
		if id == "" {
			id = g.best(g.full, a, &p, true)
		}
		if id == "" {
			id = g.best(g.full, a, &p, false)
		}
		if id != "" && id != p.CPV {
			g.providers[p.CPV] = append(g.providers[p.CPV], id)
		}
	case *depstring.UseConditional:
		if depstring.InactiveChoice(n, p.Use) {
			return nil
		}
		children = n.Children
	case *depstring.AllOfGroup:
		children = n.Children
	case *depstring.AnyOfGroup:
		if g.allProviders {
			children = n.Children
			break
		}
		for _, state := range []packageState{g.outside, g.full} {
			for _, child := range n.Children {
				if depstring.InactiveChoice(child, p.Use) {
					continue
				}
				var issues []Violation
				if validateNode(child, p, state, &issues) {
					return g.track(p, child)
				}
			}
		}
		children = n.Children
	case *depstring.Block, *depstring.WeakBlock:
		return nil
	default:
		return fmt.Errorf("unsupported dependency %q", node.String())
	}
	for _, child := range children {
		if err := g.track(p, child); err != nil {
			return err
		}
	}
	return nil
}

// Related restricts automatic cleanup to connected components of retired
// versions containing an actual finding. Never traverse a healthy provider.
func (g *CleanupGraph) Related(pool []string, seeds map[string]bool) []string {
	adjacent := map[string][]string{}
	for _, id := range pool {
		adjacent[id] = nil
	}
	for _, id := range pool {
		for _, other := range g.providers[id] {
			if _, ok := adjacent[other]; ok {
				adjacent[id] = append(adjacent[id], other)
				adjacent[other] = append(adjacent[other], id)
			}
		}
	}
	var result []string
	seen := map[string]bool{}
	for _, id := range pool {
		if seeds[id] {
			result = append(result, id)
			seen[id] = true
		}
	}
	for i := 0; i < len(result); i++ {
		for _, id := range adjacent[result[i]] {
			if !seen[id] {
				seen[id] = true
				result = append(result, id)
			}
		}
	}
	slices.Sort(result)
	return result
}

func (g *CleanupGraph) protect(roots []string, group string, keep func(string, string)) error {
	for _, raw := range roots {
		a, err := atom.ParsePackageAtom(raw)
		if err != nil || a.Category == "" || len(a.UseFlags) != 0 {
			return fmt.Errorf("invalid or unsupported %s selection %q", group, raw)
		}
		if g.allProviders {
			g.allMatches(a, func(id string) { keep(id, group+" selection "+raw) })
			continue
		}
		// An unslotted world selection follows its newest installed match.
		if id := g.best(g.full, a, nil, true); id != "" {
			keep(id, group+" selection "+raw)
		}
	}
	return nil
}

// GuardRecipe can add reasons to retain a provider. It never changes the
// installed closure, USE state, removal candidates or dependency findings.
func (g *CleanupGraph) GuardRecipe(owner string, expressions ...string) {
	a := g.atoms[owner]
	if a == nil {
		return
	}
	if g.recipeGuards == nil {
		g.recipeGuards = map[string][]string{}
	}
	guard := *g
	guard.providers, guard.allProviders = g.recipeGuards, true
	for _, p := range g.full.byCP[a.CP()] {
		if p.CPV != owner {
			continue
		}
		// Do not turn ordinary recorded alternatives into extra vetoes in
		// targeted mode, which can prefer a provider outside the target set.
		recorded := g.providers[owner]
		if !g.allProviders {
			existing := guard
			existing.providers = map[string][]string{}
			for _, raw := range p.Dependencies {
				if n, err := depstring.Parse(raw); err == nil && n != nil {
					_ = existing.track(p, n)
				}
			}
			recorded = existing.providers[owner]
		}
		for _, raw := range expressions {
			if strings.TrimSpace(raw) == "" {
				continue
			}
			if n, err := depstring.Parse(raw); err == nil {
				// Partial extra evidence can only keep more packages.
				_ = guard.track(p, n)
			}
		}
		g.recipeGuards[owner] = slices.DeleteFunc(g.recipeGuards[owner], func(id string) bool {
			return slices.Contains(recorded, id)
		})
	}
}

// Select takes a fixed point over all retained consumers, including those
// outside world. ELF edges are supplied as provider -> installed consumers.
func (g *CleanupGraph) Select(targets, world, system []string, elf map[string][]string) (CleanupResult, error) {
	r := CleanupResult{Kept: map[string]string{}}
	remove := map[string]bool{}
	for _, id := range targets {
		if g.atoms[id] == nil {
			return r, fmt.Errorf("unknown installed target %q", id)
		}
		remove[id] = true
	}
	keep := func(id, reason string) {
		if remove[id] {
			delete(remove, id)
			r.Kept[id] = reason
		}
	}
	if err := g.protect(world, "world", keep); err != nil {
		return r, err
	}
	if err := g.protect(system, "system", keep); err != nil {
		return r, err
	}
	for _, id := range targets {
		switch g.atoms[id].CP() {
		case "acct-user/root", "acct-group/root":
			keep(id, "root account")
		}
	}
	for {
		count := len(remove)
		for _, p := range g.installed {
			if remove[p.CPV] {
				continue
			}
			for _, dep := range g.providers[p.CPV] {
				keep(dep, "required by "+p.CPV)
			}
			for _, dep := range g.recipeGuards[p.CPV] {
				keep(dep, "matching ebuild for "+p.CPV+" declares this dependency")
			}
		}
		for _, id := range targets {
			for _, consumer := range elf[id] {
				if !remove[consumer] {
					keep(id, "shared library needed by "+consumer)
				}
			}
		}
		if count == len(remove) {
			break
		}
	}
	var retained []Package
	for _, p := range g.installed {
		if !remove[p.CPV] {
			retained = append(retained, p)
		}
	}
	before, after := InstalledFindings(g.installed), InstalledFindings(retained)
	r.Before, r.After = len(before), len(after)
	for _, v := range after {
		if !slices.Contains(before, v) {
			return r, fmt.Errorf("removal breaks %s: %s", v.Package, v.Requirement)
		}
	}
	var err error
	r.Remove, err = g.removalOrder(remove, elf)
	return r, err
}

// Prefer consumers first. Runtime and post-install dependencies may form
// cycles. Never break a shared-library edge to resolve such a cycle.
func (g *CleanupGraph) removalOrder(remove map[string]bool, elf map[string][]string) ([]string, error) {
	ids := slices.Sorted(maps.Keys(remove))
	users := map[string]int{}
	for _, id := range ids {
		for _, dep := range g.providers[id] {
			users[dep]++
		}
	}
	var order []string
	for len(remove) > 0 {
		next := ""
		for _, id := range ids {
			if !remove[id] || slices.ContainsFunc(elf[id], func(c string) bool { return remove[c] }) {
				continue
			}
			if next == "" || users[id] < users[next] {
				next = id
			}
			if users[next] == 0 {
				break
			}
		}
		if next == "" {
			return nil, fmt.Errorf("cannot order cyclic shared-library consumers")
		}
		order = append(order, next)
		delete(remove, next)
		for _, dep := range g.providers[next] {
			users[dep]--
		}
	}
	return order, nil
}

// NewInstalledCleanupGraph considers all installed matches for each active dependency,
// including alternatives and older slots. A tree update or an already missing
// dependency must not make another installed provider look disposable.
func NewInstalledCleanupGraph(installed []Package) (*CleanupGraph, error) {
	return newCleanupGraph(installed, nil, true)
}

func (g *CleanupGraph) InstalledCleanup(world, system, deselect []string, elf map[string][]string) (CleanupResult, map[string]string, error) {
	if !g.allProviders {
		return CleanupResult{}, nil, fmt.Errorf("cannot widen a targeted cleanup to all installed packages")
	}
	targets := slices.Sorted(maps.Keys(g.atoms))
	var reasons map[string]string
	if len(deselect) != 0 {
		world = slices.Clone(world)
		for _, raw := range deselect {
			i := slices.Index(world, raw)
			if i < 0 {
				return CleanupResult{}, nil, fmt.Errorf("%q is not an exact world entry. Use the spelling in the world file", raw)
			}
			world = slices.Delete(world, i, i+1)
		}
		var err error
		targets, reasons, err = g.deselectedProviders(deselect, elf)
		if err != nil {
			return CleanupResult{}, nil, err
		}
	}
	result, err := g.Select(targets, world, system, elf)
	return result, reasons, err
}

// Restrict the candidate pool before testing the effect on retained packages.
// An unrelated orphan remains installed and can still need a shared provider.
func (g *CleanupGraph) deselectedProviders(entries []string, elf map[string][]string) ([]string, map[string]string, error) {
	var queue []string
	reasons := map[string]string{}
	visit := func(id, why string) {
		if reasons[id] == "" {
			reasons[id] = why
			queue = append(queue, id)
		}
	}
	for _, raw := range entries {
		matched := false
		err := g.protect([]string{raw}, "world", func(id, _ string) {
			matched = true
			visit(id, "would leave world after deselecting "+raw)
		})
		if err != nil {
			return nil, nil, err
		}
		if !matched {
			return nil, nil, fmt.Errorf("no installed package matches world entry %q", raw)
		}
	}
	libraries := map[string][]string{}
	for provider, consumers := range elf {
		for _, id := range consumers {
			libraries[id] = append(libraries[id], provider)
		}
	}
	slices.Sort(queue)
	for i := 0; i < len(queue); i++ {
		owner := queue[i]
		for _, dep := range g.providers[owner] {
			visit(dep, "dependency of "+owner)
		}
		slices.Sort(libraries[owner])
		for _, dep := range libraries[owner] {
			visit(dep, "library used by "+owner)
		}
	}
	return queue, reasons, nil
}

// VisitCleanupEdges reports consumer-to-provider edges used by Select.
// ELF records are keyed in the opposite direction. Order is unspecified.
func (g *CleanupGraph) VisitCleanupEdges(elf map[string][]string, visit func(string, string, string)) {
	for src, providers := range g.providers {
		for _, dst := range providers {
			visit(src, dst, "installed")
		}
	}
	for src, providers := range g.recipeGuards {
		for _, dst := range providers {
			visit(src, dst, "recipe")
		}
	}
	for dst, consumers := range elf {
		for _, src := range consumers {
			visit(src, dst, "ELF")
		}
	}
}
