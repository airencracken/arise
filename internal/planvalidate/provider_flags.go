package planvalidate

import (
	"maps"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
)

// ProviderFlagGap is evidence about the recorded declarations, not a repair.
// A requirement can have more than one potential provider.
type ProviderFlagGap struct {
	Provider    string   `json:"provider"`
	Declaration string   `json:"declaration"`
	Flags       []string `json:"flags"`
	Consumers   []string `json:"consumers"`
	Findings    int      `json:"findings"`
}

// ProviderFlagGaps explains direct requirements that would match if the
// provider declared enabled flags already recorded in USE. Keep the original
// findings intact and never feed these hypothetical declarations to a plan.
func ProviderFlagGaps(installed []Package, findings []Violation) []ProviderFlagGap {
	var state packageState
	var owners map[string]*Package
	groups := map[string]*ProviderFlagGap{}
	for _, f := range findings {
		if f.Kind != "unsatisfied-dependency" || !strings.Contains(f.Requirement, "[") {
			continue
		}
		need, err := atom.ParsePackageAtom(f.Requirement)
		if err != nil || len(need.UseFlags) == 0 {
			continue
		}
		if owners == nil {
			state = newPackageState(installed)
			owners = make(map[string]*Package, len(installed))
			for i := range installed {
				owners[installed[i].CPV] = &installed[i]
			}
		}
		owner := owners[f.Package]
		if owner == nil {
			continue
		}
		for _, provider := range state.byCP[need.CP()] {
			flags := missingDeclarations(provider, need, owner)
			if len(flags) == 0 {
				continue
			}
			g := groups[provider.CPV]
			if g == nil {
				g = &ProviderFlagGap{Provider: provider.CPV, Declaration: "IUSE"}
				if provider.IUseEffectiveKnown {
					g.Declaration = "IUSE_EFFECTIVE"
				}
				groups[provider.CPV] = g
			}
			g.Flags = append(g.Flags, flags...)
			g.Consumers = append(g.Consumers, f.Package)
			g.Findings++
		}
	}
	var result []ProviderFlagGap
	for _, cpv := range slices.Sorted(maps.Keys(groups)) {
		g := groups[cpv]
		slices.Sort(g.Flags)
		g.Flags = slices.Compact(g.Flags)
		slices.Sort(g.Consumers)
		g.Consumers = slices.Compact(g.Consumers)
		result = append(result, *g)
	}
	return result
}

func missingDeclarations(provider Package, need *atom.Atom, owner *Package) []string {
	candidate, err := parseCPV(provider.CPV)
	if err != nil || !matches(candidate, provider, need) {
		return nil
	}
	var flags []string
	for _, req := range need.UseFlags {
		// Ignore inactive conditionals and defaults that already match.
		if useDependenciesMatch(provider, []atom.UseFlag{req}, owner) {
			continue
		}
		if _, declared := provider.IUse[req.Name]; declared || !provider.Use[req.Name] {
			return nil
		}
		flags = append(flags, req.Name)
	}
	if len(flags) == 0 {
		return nil
	}
	provider.IUse = maps.Clone(provider.IUse)
	if provider.IUse == nil {
		provider.IUse = map[string]bool{}
	}
	for _, name := range flags {
		provider.IUse[name] = true
	}
	if !useDependenciesMatch(provider, need.UseFlags, owner) {
		return nil
	}
	return flags
}
