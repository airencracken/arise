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
	"github.com/airencracken/gentooling"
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
		installed := slotIdentities(pkgs, cp)
		for _, v := range versions {
			if v.Complete() {
				recipes = append(recipes, describeSlotRecipe(v, installed))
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
			a, err := gentooling.ParseAtom(edge.Requirement)
			if err == nil && a.BindsSubslot() {
				r.Bindings = append(r.Bindings, edge)
			}
		}
		groups[pkg.CP()] = append(groups[pkg.CP()], r)
	}
	return groups, nil
}

func slotIdentities(pkgs []vdb.Package, cp string) []gentooling.PackageID {
	var result []gentooling.PackageID
	for _, p := range pkgs {
		if p.CP() == cp {
			result = append(result, gentooling.PackageID{
				Category: p.Category, Name: p.Package, Version: p.Version,
				Slot: p.Slot, Subslot: p.Subslot, Repository: p.Repository,
			})
		}
	}
	return result
}

func describeSlotRecipe(v *metadata.PackageMetadata, installed []gentooling.PackageID) slotRecipe {
	candidate := gentooling.PackageID{
		Category: v.Category, Name: v.Package, Version: v.Version,
		Slot: v.SLOT, Subslot: v.Subslot, Repository: v.Repository,
	}
	effect, matches := gentooling.CompareSlots(candidate, installed)
	r := slotRecipe{CPV: candidate.CPV(), Repository: candidate.Repository, Slot: candidate.Slot, Subslot: candidate.EffectiveSubslot(), Effect: string(effect)}
	for _, old := range matches {
		r.Replaces = append(r.Replaces, old.CPV())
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
		fmt.Fprintf(&b, "Review removal with arise slots --retire =%s\n\n", r.CPV)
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

// Check one exact installation. Removing several providers together can
// break alternatives that survived each individual check.
func browseRetirement(ctx context.Context, query string) (browseList, error) {
	b := browseList{title: "SLOT RETIREMENT", column: "Review", summary: "Read-only check of one installed version. Check active services, selected tools, and boot entries separately."}
	a, err := atom.ParsePackageAtom(query)
	if err != nil || a.Op != atom.OpEq || a.Version == nil || query != "="+a.CP()+"-"+a.Version.Raw {
		return b, fmt.Errorf("select one exact installed version, for example arise slots --retire =dev-lang/python-3.12.10")
	}
	report, err := explainInstalled(ctx, []string{"--keep", query})
	if err != nil {
		return b, err
	}
	if len(report.Keep) != 1 || "="+report.Keep[0].CPV != query {
		return b, fmt.Errorf("expected one exact installed version for %s", query)
	}
	review := report.Keep[0]
	status, next := retirementDecision(review, report.Limits)
	b.incomplete = len(report.Limits) > 0
	var text strings.Builder
	fmt.Fprintf(&text, "%s\n%s\nRemoving this version adds %d runtime and %d build findings.\n", review.Protection, next, review.NewRuntime, review.NewBuild)
	for _, limit := range report.Limits {
		fmt.Fprintln(&text, limit)
	}
	for _, c := range review.Consumers {
		reasons := c.reasons()
		if len(reasons) == 0 {
			continue
		}
		fmt.Fprintf(&text, "\n%s   %s\n", c.CPV, strings.Join(reasons, ", "))
		if c.Candidate != "" {
			fmt.Fprintf(&text, "Preview arise --pretend --oneshot =%s and recheck linkage after rebuilding.\n", c.Candidate)
		}
	}
	b.add(query, status, text.String(), map[string]any{"retirement": review, "limitations": report.Limits, "next": next})
	return b, nil
}

func retirementDecision(r keepReview, limits []string) (string, string) {
	switch {
	case r.NewBuild+r.NewRuntime > 0 || slices.ContainsFunc(r.Consumers, func(c keepConsumer) bool { return c.ELF || c.Runtime || c.Build }):
		return "keep", "Check the consumers below before retiring this version."
	case len(limits) > 0 || r.Protection == "unknown":
		return "incomplete", "Resolve the missing evidence before deciding."
	case r.Protection != noCleanupProtection:
		return "keep", "Trace selection and dependencies with arise why --trace =" + r.CPV
	case strings.HasPrefix(r.CPV, "sys-kernel/"):
		return "review boot", "Check the running kernel, bootloader, and fallback kernel before considering removal."
	default:
		return "preview", "Review the exact removal with arise --pretend depclean =" + r.CPV
	}
}
