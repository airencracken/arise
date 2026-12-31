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
	"github.com/airencracken/arise/internal/resolve"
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
		entries, err := world.ExpandSetForPrefix(name, commandEnv("ROOT", "/"), *vdbDir, targetPrefix())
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
		// Portage VariableSet reduces BDEPEND without enabling optional flags.
		flat, err := depstring.ReducedDependency(p.BDepend, nil)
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
			if c.visibleForSet(m) {
				idx.best[key] = m
			}
		}
	}
	if len(c.installed) > 0 && len(idx.best) == 0 {
		return nil, fmt.Errorf("no visible matches in the index. Check the profile and run arise index")
	}
	return idx, nil
}

// Visibility-based sets need an acceptable license. Keep the exact recipe
// lookup independent so masked recipes can still reveal dependency changes.
func (c *setCatalog) visibleForSet(m *metadata.PackageMetadata) bool {
	if !repositoryquery.SourceVisible(m, c.policy, c.policy.MakeConf["ARCH"]) {
		return false
	}
	if m.LICENSE == "" {
		return true
	}
	slot := m.SLOT
	if m.Subslot != "" {
		slot += "/" + m.Subslot
	}
	accepted := c.policy.AcceptedLicensesFor(m.CPV(), slot, m.Repository)
	var use map[string]bool
	if strings.Contains(m.LICENSE, "?") {
		use, _ = repositoryquery.SourceFlags(m, c.policy)
	}
	return resolve.LicenseExpressionAccepted(m.LICENSE, accepted, use)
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
				changed, err := changedSetDependencies(p, m)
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

func changedSetDependencies(p vdb.Package, m *metadata.PackageMetadata) (bool, error) {
	use := map[string]bool{}
	for _, flag := range p.Use {
		use[flag] = true
	}
	for _, pair := range [][2]string{{p.RDepend, m.RDEPEND}, {p.IDepend, m.IDEPEND}, {p.PDepend, m.PDEPEND}} {
		changed, err := depstring.Changed(pair[0], pair[1], use)
		if err != nil || changed {
			return changed, err
		}
	}
	return false, nil
}
