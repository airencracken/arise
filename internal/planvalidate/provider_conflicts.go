package planvalidate

import (
	"cmp"
	"slices"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/depstring"
)

// ProviderConflict counts unmet requirements, not candidate versions.
// Each finding contributes to at most one group. The full expression in
// the original finding remains authoritative, especially for alternatives.
type ProviderConflict struct {
	Provider  string         `json:"provider"`
	Installed []string       `json:"installed"`
	Consumers []string       `json:"consumers"`
	Findings  int            `json:"findings"`
	Reasons   map[string]int `json:"reasons"`
	Subslots  []string       `json:"subslots,omitempty"`
	Flags     []string       `json:"flags,omitempty"`
}

// ExplainProviders uses only the supplied installed records. It cannot
// authorize rebuilds, relax constraints or change the input findings.
func ExplainProviders(installed []Package, findings []Violation) ([]ProviderFlagGap, []ProviderConflict) {
	if len(findings) == 0 {
		return nil, nil
	}
	state := newPackageState(installed)
	owners := make(map[string]*Package, len(installed))
	for i := range installed {
		owners[installed[i].CPV] = &installed[i]
	}
	groups := map[string]*ProviderConflict{}
	for _, f := range findings {
		owner := owners[f.Package]
		if owner == nil {
			continue
		}
		needs := state.providerRequirements(f)
		if len(needs) == 0 {
			continue
		}
		cp := needs[0].CP()
		candidates := state.byCP[cp]
		reason, detail := commonMismatch(needs, candidates, owner)
		if reason == "" {
			continue
		}
		g := groups[cp]
		if g == nil {
			g = &ProviderConflict{Provider: cp, Reasons: map[string]int{}}
			for _, pkg := range candidates {
				g.Installed = append(g.Installed, pkg.CPV+":"+pkg.Slot+"/"+atom.EffectiveSubslot(pkg.Slot, pkg.Subslot))
			}
			slices.Sort(g.Installed)
			groups[cp] = g
		}
		g.Consumers = append(g.Consumers, f.Package)
		g.Findings++
		g.Reasons[reason]++
		if reason == "subslot" {
			g.Subslots = append(g.Subslots, detail...)
		} else {
			g.Flags = append(g.Flags, detail...)
		}
	}
	var result []ProviderConflict
	for _, g := range groups {
		g.Consumers = sortedUnique(g.Consumers)
		g.Flags = sortedUnique(g.Flags)
		g.Subslots = sortedUnique(g.Subslots)
		result = append(result, *g)
	}
	slices.SortFunc(result, func(a, b ProviderConflict) int {
		return cmp.Or(cmp.Compare(b.Findings, a.Findings), cmp.Compare(a.Provider, b.Provider))
	})
	return providerFlagGaps(state, owners, findings), result
}

func sortedUnique(values []string) []string {
	slices.Sort(values)
	return slices.Compact(values)
}

// Attribute a flat any-of only when every installed alternative refers to
// the same package. Avoid implying a preference among viable providers or
// treating a blocker or a nested or inactive branch as a positive atom.
func (state packageState) providerRequirements(f Violation) []*atom.Atom {
	if f.Kind == "unsatisfied-dependency" {
		need, err := atom.ParsePackageAtom(f.Requirement)
		if err != nil || len(state.byCP[need.CP()]) == 0 {
			return nil
		}
		return []*atom.Atom{need}
	}
	if f.Kind != "unsatisfied-any-of" {
		return nil
	}
	node, err := depstring.Parse(f.Requirement)
	root, ok := node.(*depstring.AllOfGroup)
	if err != nil || !ok || len(root.Children) != 1 {
		return nil
	}
	options, ok := root.Children[0].(*depstring.AnyOfGroup)
	if !ok {
		return nil
	}
	var result []*atom.Atom
	for _, option := range options.Children {
		item, ok := option.(*depstring.AtomDep)
		if !ok {
			return nil
		}
		need, err := atom.ParsePackageAtom(item.Atom)
		if err != nil {
			return nil
		}
		if len(state.byCP[need.CP()]) == 0 {
			continue
		}
		if len(result) > 0 && result[0].CP() != need.CP() {
			return nil
		}
		result = append(result, need)
	}
	return result
}

func commonMismatch(needs []*atom.Atom, candidates []Package, owner *Package) (string, []string) {
	var reason string
	var details []string
	for _, need := range needs {
		kind, detail := providerMismatch(need, candidates, owner)
		if kind == "" || reason != "" && kind != reason {
			return "", nil
		}
		reason = kind
		if detail != "" {
			details = append(details, detail)
		}
	}
	return reason, details
}

func providerMismatch(need *atom.Atom, candidates []Package, owner *Package) (string, string) {
	// Filter in constraint order. A different installed slot cannot be
	// evidence about flags on the requested slot.
	reason, detail := "", ""
	var eligible []Package
	for _, pkg := range candidates {
		if need.Repo != "" && pkg.Repository != need.Repo || need.Slot != "" && pkg.Slot != need.Slot {
			continue
		}
		candidate, err := parseCPV(pkg.CPV)
		if err != nil {
			return "", ""
		}
		if !need.MatchesVersion(candidate.Version) {
			if reason == "" {
				reason = "version"
			}
			continue
		}
		if need.Subslot != "" && atom.EffectiveSubslot(pkg.Slot, pkg.Subslot) != need.Subslot {
			reason, detail = "subslot", pkg.Slot+"/"+need.Subslot
			continue
		}
		eligible = append(eligible, pkg)
	}
	if len(eligible) == 0 {
		return reason, detail
	}
	// Only label a single, unconditional flag. Complex combinations still
	// appear in the original report and in the declaration gap analysis.
	if len(need.UseFlags) != 1 {
		return "", ""
	}
	req := need.UseFlags[0]
	if req.Conditional || req.Equal || !req.Enabled {
		return "", ""
	}
	reason = ""
	for _, pkg := range eligible {
		if useDependenciesMatch(pkg, need.UseFlags, owner) || pkg.Use[req.Name] {
			return "", ""
		}
		kind := "disabled"
		if _, ok := pkg.IUse[req.Name]; !ok {
			if !pkg.IUseEffectiveKnown && pkg.IUse == nil {
				return "", ""
			}
			kind = "undeclared"
		}
		if reason != "" && reason != kind {
			return "", ""
		}
		reason = kind
	}
	return reason, req.Name
}
