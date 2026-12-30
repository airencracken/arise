package main

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/planadapter"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/vdb"
)

type slotRecord struct {
	CPV        string              `json:"cpv"`
	Repository string              `json:"repository"`
	Slot       string              `json:"slot"`
	Subslot    string              `json:"subslot"`
	Bindings   []planvalidate.Edge `json:"bindings"`
}
type slotRecipe struct {
	CPV        string   `json:"cpv"`
	Repository string   `json:"repository"`
	Slot       string   `json:"slot"`
	Subslot    string   `json:"subslot"`
	Effect     string   `json:"effect"`
	Replaces   []string `json:"replaces,omitempty"`
}

func indexedVersions(cp string) ([]*metadata.PackageMetadata, error) {
	db, err := ingest.OpenReadOnlyDB(*dbPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	return ingest.QueryVersions(db, cp)
}

func browseSlots(ctx context.Context, query string) (browseList, error) {
	p := browseList{title: "SLOTS", column: "Installed", summary: "Different slots can coexist. A new subslot can require rebuilding packages bound to the old one."}
	pkgs, err := checkedRescueInventory(ctx, *vdbDir)
	if err != nil {
		return p, err
	}
	cp := query
	if query != "" && !strings.Contains(query, "/") {
		names := map[string]bool{}
		for _, pkg := range pkgs {
			if pkg.Package == query {
				names[pkg.CP()] = true
			}
		}
		if len(names) != 1 {
			return p, fmt.Errorf("use category/package for %q. Installed matches %v", query, slices.Sorted(maps.Keys(names)))
		}
		for name := range names {
			cp = name
		}
	}
	if cp != "" {
		if a, err := atom.ParsePackageAtom(cp); err != nil || a.CP() != cp {
			return p, fmt.Errorf("expected category/package, got %q", cp)
		}
	}
	groups, err := slotGroups(pkgs, cp)
	if err != nil {
		return p, err
	}
	var recipes []slotRecipe
	if cp != "" {
		versions, err := indexedVersions(cp)
		if err != nil {
			if len(groups[cp]) == 0 {
				return p, err
			}
			p.incomplete = true
			p.summary += " Index unavailable. Showing installed records only."
		}
		for _, v := range versions {
			if v.Complete() {
				recipes = append(recipes, describeSlotRecipe(v, groups[cp]))
			}
		}
		if len(recipes) > 0 {
			p.summary += " Indexed recipes may be masked. Preview to check availability."
		} else if len(groups[cp]) == 0 {
			return p, fmt.Errorf("no installed or indexed versions of %s", cp)
		}
		if groups[cp] == nil {
			groups[cp] = []slotRecord{}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(groups)) {
		records := groups[name]
		text, count, consumers := describeSlots(records, recipes)
		data := map[string]any{"installed": records, "slots": count, "bound_consumers": consumers}
		if cp != "" {
			data["recipes"] = recipes
		}
		p.add(name, reportCount(count, "slot")+"   "+reportCount(consumers, "bound consumer"), text, data)
	}
	if cp == "" {
		slices.SortStableFunc(p.rows, func(a, b browseRow) int { return b.Data["slots"].(int) - a.Data["slots"].(int) })
	}
	return p, ctx.Err()
}

// Use the installed graph's USE evaluation and satisfied alternatives.
// Keep each original dependency class and atom for inspection.
func slotGroups(pkgs []vdb.Package, cp string) (map[string][]slotRecord, error) {
	groups := map[string][]slotRecord{}
	var ids []string
	byID := map[string]vdb.Package{}
	for _, pkg := range pkgs {
		if cp == "" || pkg.CP() == cp {
			ids = append(ids, pkg.CPV())
			byID[pkg.CPV()] = pkg
		}
	}
	if len(ids) == 0 {
		return groups, nil
	}
	matches, err := planvalidate.ExplainInstalled(planadapter.InstalledState(pkgs), nil, nil, ids)
	if err != nil {
		return nil, err
	}
	for _, x := range matches {
		pkg := byID[x.CPV]
		r := slotRecord{pkg.CPV(), pkg.Repository, pkg.Slot, atom.EffectiveSubslot(pkg.Slot, pkg.Subslot), []planvalidate.Edge{}}
		for _, edge := range slices.Concat(x.Runtime, x.Build) {
			a, err := atom.ParsePackageAtom(edge.Requirement)
			if err == nil && a.SlotOp == atom.SlotOpEq && a.Subslot != "" {
				r.Bindings = append(r.Bindings, edge)
			}
		}
		groups[pkg.CP()] = append(groups[pkg.CP()], r)
	}
	return groups, nil
}

func describeSlotRecipe(v *metadata.PackageMetadata, records []slotRecord) slotRecipe {
	r := slotRecipe{CPV: v.CPV(), Repository: v.Repository, Slot: v.SLOT, Subslot: atom.EffectiveSubslot(v.SLOT, v.Subslot), Effect: "new slot"}
	for _, old := range records {
		if old.Slot != r.Slot {
			continue
		}
		r.Replaces = append(r.Replaces, old.CPV)
		switch {
		case old.Subslot != r.Subslot:
			r.Effect = "subslot change"
		case old.CPV == r.CPV && old.Repository == r.Repository:
			r.Effect = "installed"
		default:
			r.Effect = "same slot"
		}
	}
	return r
}

func describeSlots(records []slotRecord, recipes []slotRecipe) (string, int, int) {
	var b strings.Builder
	slots, users := map[string]bool{}, map[string]bool{}
	for _, r := range records {
		slots[r.Slot] = true
		fmt.Fprintf(&b, "# Slot %s   Subslot %s\n%s::%s\n", r.Slot, r.Subslot, r.CPV, r.Repository)
		if len(r.Bindings) == 0 {
			b.WriteString("No matching recorded subslot bindings.\n")
		}
		for _, e := range r.Bindings {
			users[e.From] = true
			alt := ""
			if e.Alternative {
				alt = " (alternative available)"
			}
			fmt.Fprintf(&b, "  %s   %s %s%s\n", e.From, e.Class, e.Requirement, alt)
		}
		b.WriteString("\n")
	}
	if len(recipes) > 0 {
		b.WriteString("# Indexed recipes   slot/subslot\n")
	}
	for _, r := range recipes {
		effect := r.Effect
		if len(r.Replaces) > 0 && effect != "installed" {
			effect += "   replaces " + strings.Join(r.Replaces, ", ")
		}
		fmt.Fprintf(&b, "%s/%s   %s::%s   %s\n", r.Slot, r.Subslot, r.CPV, r.Repository, effect)
	}
	return b.String(), len(slots), len(users)
}
