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
	for {
		count := len(remove)
		for _, p := range g.installed {
			if remove[p.CPV] {
				continue
			}
			for _, dep := range g.providers[p.CPV] {
				keep(dep, "required by "+p.CPV)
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
