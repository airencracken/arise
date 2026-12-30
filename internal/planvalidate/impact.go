package planvalidate

import (
	"fmt"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/depstring"
)

// Edge describes a currently satisfied atom. Alternative means another
// installed provider or branch can satisfy the same choice.
type Edge struct {
	From        string   `json:"from"`
	To          string   `json:"to"`
	Class       string   `json:"class"`
	Requirement string   `json:"requirement"`
	Guards      []string `json:"guards,omitempty"`
	Alternative bool     `json:"alternative,omitempty"`
}

type Explanation struct {
	Trace     *Trace `json:"trace,omitempty"`
	ELF       []Edge `json:"elf,omitempty"`
	WorldPath []Edge `json:"world_path,omitempty"`
	CPV       string `json:"cpv"`
	Roots     []Edge `json:"selections"`
	Path      []Edge `json:"path"`
	Runtime   []Edge `json:"runtime"`
	Build     []Edge `json:"build"`
}

type installedGraph struct {
	state packageState
	ids   map[string]*atom.Atom
	edges map[string][]Edge
}

func (g installedGraph) providers(a *atom.Atom, owner *Package) []string {
	var ids []string
	for _, pkg := range g.state.byCP[a.CP()] {
		if matches(g.ids[pkg.CPV], pkg, a) && useDependenciesMatch(pkg, a.UseFlags, owner) {
			ids = append(ids, pkg.CPV)
		}
	}
	slices.Sort(ids)
	return ids
}

func (g installedGraph) visit(owner Package, node depstring.DepNode, e Edge) error {
	var children []depstring.DepNode
	switch n := node.(type) {
	case *depstring.AtomDep:
		a, err := atom.ParsePackageAtom(n.Atom)
		if err != nil {
			return err
		}
		ids := g.providers(a, &owner)
		e.Requirement = n.Atom
		e.Alternative = e.Alternative || len(ids) > 1
		for _, id := range ids {
			if id != owner.CPV {
				e.To = id
				g.edges[e.From] = append(g.edges[e.From], e)
			}
		}
	case *depstring.UseConditional:
		if depstring.InactiveChoice(n, owner.Use) {
			return nil
		}
		e.Guards = append(slices.Clone(e.Guards), n.Flag)
		children = n.Children
	case *depstring.AllOfGroup:
		children = n.Children
	case *depstring.AnyOfGroup:
		for _, branch := range n.Children {
			var violations []Violation
			if !depstring.InactiveChoice(branch, owner.Use) && validateNode(branch, owner, g.state, &violations) {
				children = append(children, branch)
			}
		}
		e.Alternative = e.Alternative || len(children) > 1
	case *depstring.Block, *depstring.WeakBlock:
		return nil
	default:
		return fmt.Errorf("unsupported dependency %q", node.String())
	}
	for _, child := range children {
		if err := g.visit(owner, child, e); err != nil {
			return err
		}
	}
	return nil
}

func (g installedGraph) add(p Package) error {
	for _, class := range []string{"RDEPEND", "PDEPEND", "DEPEND", "BDEPEND", "IDEPEND"} {
		raw := strings.TrimSpace(p.Dependencies[class])
		if raw == "" {
			continue
		}
		node, err := depstring.Parse(raw)
		if err != nil {
			return err
		}
		if err := g.visit(p, node, Edge{From: p.CPV, Class: class}); err != nil {
			return err
		}
	}
	return nil
}

func (g installedGraph) roots(name string, entries []string) ([]Edge, error) {
	var roots []Edge
	for _, raw := range entries {
		a, err := atom.ParsePackageAtom(raw)
		if err != nil || a.Category == "" || len(a.UseFlags) != 0 {
			return nil, fmt.Errorf("unsupported %s selection %q", name, raw)
		}
		ids := g.providers(a, nil)
		for _, id := range ids {
			roots = append(roots, Edge{From: name, Class: "selection", To: id, Requirement: raw, Alternative: len(ids) > 1})
		}
	}
	return roots, nil
}

// Prefer a runtime-only path over a shorter path through build tools.
func (g installedGraph) paths(roots []Edge, build bool) map[string]Edge {
	queue := slices.Clone(roots)
	previous := map[string]Edge{}
	for i := 0; i < len(queue); i++ {
		edge := queue[i]
		if _, ok := previous[edge.To]; ok || !build && mergeTimeDependency(edge.Class) {
			continue
		}
		previous[edge.To] = edge
		queue = append(queue, g.edges[edge.To]...)
	}
	return previous
}

func ExplainInstalled(installed []Package, world, system, targets []string) ([]Explanation, error) {
	return ExplainLinked(installed, world, system, targets, nil)
}

// ExplainLinked incorporates recorded library users in the same traversal.
// Keep the runtime-first path and also show the shortest world-only path.
func ExplainLinked(installed []Package, world, system, targets []string, elf map[string][]string) ([]Explanation, error) {
	return explainLinked(installed, world, system, targets, elf, false)
}

func TraceLinked(installed []Package, world, system, targets []string, elf map[string][]string) ([]Explanation, error) {
	return explainLinked(installed, world, system, targets, elf, true)
}

func explainLinked(installed []Package, world, system, targets []string, elf map[string][]string, trace bool) ([]Explanation, error) {
	g := installedGraph{newPackageState(installed), map[string]*atom.Atom{}, map[string][]Edge{}}
	for _, p := range installed {
		id, err := parseCPV(p.CPV)
		if err != nil {
			return nil, err
		}
		g.ids[p.CPV] = id
	}
	for _, p := range installed {
		if err := g.add(p); err != nil {
			return nil, fmt.Errorf("%s: %w", p.CPV, err)
		}
	}
	roots, err := g.roots("@world", world)
	if err != nil {
		return nil, err
	}
	base, err := g.roots("@system", system)
	if err != nil {
		return nil, err
	}
	for _, p := range installed {
		for _, consumer := range elf[p.CPV] {
			g.edges[consumer] = append(g.edges[consumer], Edge{From: consumer, To: p.CPV, Class: "ELF", Requirement: "NEEDED.ELF.2"})
		}
	}
	incoming := map[string][]Edge{}
	for _, p := range installed {
		for _, e := range g.edges[p.CPV] {
			incoming[e.To] = append(incoming[e.To], e)
		}
	}
	worldPaths := g.paths(roots, true)
	roots = append(roots, base...)
	runtime, all := g.paths(roots, false), g.paths(roots, true)
	var result []Explanation
	for _, id := range targets {
		if g.ids[id] == nil {
			return nil, fmt.Errorf("missing installed package %s", id)
		}
		x := Explanation{CPV: id, Roots: []Edge{}, Path: []Edge{}, Runtime: []Edge{}, Build: []Edge{}}
		for _, e := range roots {
			if e.To == id {
				x.Roots = append(x.Roots, e)
			}
		}
		for _, e := range incoming[id] {
			switch {
			case e.Class == "ELF":
				x.ELF = append(x.ELF, e)
			case mergeTimeDependency(e.Class):
				x.Build = append(x.Build, e)
			default:
				x.Runtime = append(x.Runtime, e)
			}
		}
		if trace {
			x.Trace = g.trace(roots, incoming, id)
		}
		prev := runtime
		if _, ok := runtime[id]; !ok {
			prev = all
		}
		for e := prev[id]; e.To != ""; e = prev[e.From] {
			x.Path = append(x.Path, e)
		}
		slices.Reverse(x.Path)
		for e := worldPaths[id]; e.To != ""; e = worldPaths[e.From] {
			x.WorldPath = append(x.WorldPath, e)
		}
		slices.Reverse(x.WorldPath)
		result = append(result, x)
	}
	return result, nil
}

// BuildFindings checks the recorded build dependencies against this same
// installed root. They are historical evidence, separate from runtime damage.
func BuildFindings(installed []Package) []Violation {
	state := newPackageState(installed)
	var findings []Violation
	for _, p := range installed {
		deps := p.Dependencies
		p.Dependencies = map[string]string{"DEPEND": deps["DEPEND"], "BDEPEND": deps["BDEPEND"], "IDEPEND": deps["IDEPEND"]}
		validatePackageDependencies(Fixture{DomainsAliasToRoot: true}, p, true, state, &findings)
	}
	sortViolations(findings)
	return findings
}

// ChangedBuildBindings identifies previously satisfied build requirements
// pinned to an actual subslot that the transaction would invalidate. These
// are candidates for explicit review, never automatic audit waivers.
func ChangedBuildBindings(installed, final []Package) []Violation {
	before, after := newPackageState(installed), newPackageState(final)
	var result []Violation
	for _, pkg := range installed {
		for _, class := range []string{"DEPEND", "BDEPEND", "IDEPEND"} {
			raw := pkg.Dependencies[class]
			if !strings.Contains(raw, "=") {
				continue
			}
			node, err := depstring.Parse(raw)
			if err != nil {
				continue
			}
			var old, now []Violation
			validateNode(node, pkg, before, &old)
			validateNode(node, pkg, after, &now)
			for _, v := range now {
				if v.Kind != "unsatisfied-dependency" || slices.Contains(old, v) {
					continue
				}
				a, err := atom.ParsePackageAtom(v.Requirement)
				if err != nil || a.SlotOp != atom.SlotOpEq || a.Subslot == "" {
					continue
				}
				v.DependencyClass = class
				result = append(result, v)
			}
		}
	}
	sortViolations(result)
	return result
}

// DependencyProbe checks hypothetical source declarations against one
// installed snapshot. It cannot predict the contents of a rebuilt image.
func DependencyProbe(installed []Package) func(Package) bool {
	state := newPackageState(installed)
	return func(candidate Package) bool {
		var issues []Violation
		validatePackageDependencies(Fixture{DomainsAliasToRoot: true}, candidate, true, state, &issues)
		return len(issues) == 0
	}
}
