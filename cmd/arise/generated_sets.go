package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/repositoryquery"
	"github.com/airencracken/arise/internal/vdb"
	"github.com/airencracken/arise/internal/world"
)

func (c *setCatalog) generated(name string) ([]string, error) {
	if c.installed == nil {
		pkgs, err := vdb.ScanResolverState(*vdbDir)
		if err != nil {
			return nil, err
		}
		c.installed = pkgs
	}
	switch name {
	case "@installed":
		var result []string
		for _, p := range c.installed {
			result = append(result, p.CP()+":"+p.Slot)
		}
		return result, nil
	case "@live-rebuild", "@module-rebuild", "@x11-module-rebuild":
		entries, err := world.ExpandSet(name, commandEnv("ROOT", "/"), *vdbDir)
		if err != nil {
			return nil, err
		}
		slots := make(map[string]string, len(c.installed))
		for _, p := range c.installed {
			slots[p.CPV()] = p.CP() + ":" + p.Slot
		}
		for i, cpv := range entries {
			if slots[cpv] == "" {
				return nil, fmt.Errorf("no installed slot for %s", cpv)
			}
			entries[i] = slots[cpv]
		}
		return entries, nil
	case "@golang-rebuild":
		return toolchainConsumers(c.installed, []string{"dev-lang/go"}, []string{"dev-lang/go", "dev-lang/go-bootstrap"})
	case "@rust-rebuild":
		rust := []string{"dev-lang/rust", "dev-lang/rust-bin"}
		return toolchainConsumers(c.installed, rust, rust)
	default:
		return c.repositorySet(name)
	}
}

func toolchainConsumers(pkgs []vdb.Package, tools, exclude []string) ([]string, error) {
	var result []string
	for _, p := range pkgs {
		if slices.Contains(exclude, p.CP()) || !strings.Contains(p.BDepend, tools[0]) {
			continue
		}
		node, err := depstring.Parse(p.BDepend)
		if err != nil {
			return nil, fmt.Errorf("%s BDEPEND: %w", p.CPV(), err)
		}
		// Portage VariableSet reduces BDEPEND without enabling optional flags.
		flat, err := reducedDependency(node, nil, false)
		if err != nil {
			return nil, fmt.Errorf("%s BDEPEND: %w", p.CPV(), err)
		}
		for _, raw := range strings.Fields(flat) {
			if !strings.Contains(raw, tools[0]) || strings.HasPrefix(raw, "!") {
				continue
			}
			a, err := atom.ParsePackageAtom(raw)
			if err != nil {
				return nil, fmt.Errorf("%s BDEPEND: %w", p.CPV(), err)
			}
			if slices.Contains(tools, a.CP()) {
				result = append(result, p.CP()+":"+p.Slot)
				break
			}
		}
	}
	return result, nil
}

// Share one installed-key lookup pass across the four repository sets.
// Keep visibility separate from exact-version metadata comparison.
type setIndex struct {
	best, exact map[string]*metadata.PackageMetadata
}

func (c *setCatalog) loadIndex() (*setIndex, error) {
	if c.policy == nil || c.policy.MakeConf["ARCH"] == "" {
		return nil, fmt.Errorf("missing profile ARCH")
	}
	db, err := ingest.OpenReadOnlyDB(*dbPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	idx := &setIndex{best: map[string]*metadata.PackageMetadata{}, exact: map[string]*metadata.PackageMetadata{}}
	seen := map[string]bool{}
	for _, p := range c.installed {
		cp := p.CP()
		if seen[cp] {
			continue
		}
		seen[cp] = true
		versions, err := ingest.QueryVersions(db, cp)
		if err != nil {
			return nil, err
		}
		for _, m := range versions {
			if !m.Complete() {
				continue
			}
			if old := idx.exact[m.CPV()]; old == nil || ingest.PreferMetadata(m, old) {
				idx.exact[m.CPV()] = m
			}
			key := cp + ":" + m.SLOT
			if old := idx.best[key]; old != nil && !ingest.PreferMetadata(m, old) {
				continue
			}
			if repositoryquery.SourceVisible(m, c.policy, c.policy.MakeConf["ARCH"]) {
				idx.best[key] = m
			}
		}
	}
	if len(c.installed) > 0 && len(idx.best) == 0 {
		return nil, fmt.Errorf("no visible matches in the index. Check the profile and run arise index")
	}
	return idx, nil
}

func (c *setCatalog) repositorySet(name string) ([]string, error) {
	if c.index == nil {
		idx, err := c.loadIndex()
		if err != nil {
			return nil, err
		}
		c.index = idx
	}
	var result []string
	for _, p := range c.installed {
		key := p.CP() + ":" + p.Slot
		best := c.index.best[key]
		switch name {
		case "@unavailable":
			if best == nil {
				result = append(result, key)
			}
		case "@downgrade":
			if best != nil && compareSearchVersions(p.Version, best.Version) > 0 {
				result = append(result, key)
			}
		case "@changed-subslot":
			if best != nil && atom.EffectiveSubslot(p.Slot, p.Subslot) != atom.EffectiveSubslot(best.SLOT, best.Subslot) {
				result = append(result, key)
			}
		case "@changed-deps":
			if m := c.index.exact[p.CPV()]; m != nil {
				changed, err := changedRuntime(p, m)
				if err != nil {
					return nil, fmt.Errorf("%s: %w", p.CPV(), err)
				}
				if changed {
					result = append(result, "="+p.CPV())
				}
			}
		}
	}
	return result, nil
}

func changedRuntime(p vdb.Package, m *metadata.PackageMetadata) (bool, error) {
	use := map[string]bool{}
	for _, flag := range p.Use {
		use[flag] = true
	}
	for _, pair := range [][2]string{{p.RDepend, m.RDEPEND}, {p.PDepend, m.PDEPEND}} {
		if pair[0] == pair[1] {
			continue
		}
		var normalized [2]string
		for i, raw := range pair {
			node, err := depstring.Parse(raw)
			if err != nil {
				return false, err
			}
			normalized[i], err = reducedDependency(node, use, false)
			if err != nil {
				return false, err
			}
		}
		if normalized[0] != normalized[1] {
			return true, nil
		}
	}
	return false, nil
}

// Evaluate both sides with installed USE. A := binding records the provider
// at build time. Ignore that binding but retain literal slot restrictions,
// blockers, alternative order, and conjunctions within alternatives.
func reducedDependency(node depstring.DepNode, use map[string]bool, inChoice bool) (string, error) {
	if node == nil || depstring.InactiveChoice(node, use) {
		return "", nil
	}
	var children []depstring.DepNode
	choice := false
	switch n := node.(type) {
	case *depstring.UseConditional:
		children = n.Children
	case *depstring.AllOfGroup:
		children = n.Children
	case *depstring.AnyOfGroup:
		children = n.Children
		choice = true
	default:
		raw := node.String()
		if !strings.ContainsAny(raw, ":[") {
			return raw, nil
		}
		body := strings.TrimLeft(raw, "!")
		a, err := atom.ParsePackageAtom(body)
		if err != nil {
			return "", err
		}
		if a.SlotOp == atom.SlotOpEq && a.Slot != "" {
			a.Slot, a.Subslot = "", ""
		}
		return strings.TrimSuffix(raw, body) + atom.ResolveUseDependencies(a, use).String(), nil
	}
	var parts []string
	for _, child := range children {
		part, err := reducedDependency(child, use, choice || (inChoice && len(children) == 1))
		if err != nil {
			return "", err
		}
		if part != "" {
			parts = append(parts, part)
		}
	}
	result := strings.Join(parts, " ")
	if len(parts) > 1 {
		if choice && inChoice {
			return result, nil
		}
		if choice {
			return "|| ( " + result + " )", nil
		}
		if inChoice {
			return "( " + result + " )", nil
		}
	}
	return result, nil
}
