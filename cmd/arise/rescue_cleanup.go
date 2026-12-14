package main

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/planadapter"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/vdb"
)

func printRepairProblems(problems []string) {
	counts := map[string]int{}
	var order []string
	for _, s := range problems {
		if counts[s] == 0 {
			order = append(order, s)
		}
		counts[s]++
	}
	for _, s := range order {
		if counts[s] > 1 {
			s += fmt.Sprintf(" (%d findings)", counts[s])
		}
		fmt.Println("  ", reportText(s))
	}
}

func hasSlotRecipe(node *graph.PkgNode, slot string) bool {
	if node == nil {
		return false
	}
	for _, m := range node.AvailableVersions {
		if m != nil && strings.SplitN(m.SLOT, "/", 2)[0] == slot {
			return true
		}
	}
	return false
}

// A missing ebuild alone is insufficient reason to discard an installation.
// Limit automatic suggestions to empty virtuals with findings or superseded
// slots with a newer installed sibling and an indexed package.
func retiredCandidates(pkgs []vdb.Package, nodes graph.ResolverNodes, repair map[string]bool) ([]string, map[string]string) {
	pool := []string{}
	reasons := map[string]string{}
	for _, pkg := range pkgs {
		id := pkg.CPV()
		node := nodes[pkg.CP()]
		// An older kernel tree can still be the selected build tree or
		// support an installed kernel. A newer slot cannot prove it is unused.
		if kernelSources(pkg) || hasSlotRecipe(node, pkg.Slot) {
			continue
		}
		if repair[id] && pkg.Category == "virtual" && strings.TrimSpace(pkg.Contents) == "" {
			reasons[id] = "empty virtual with no indexed recipe"
		} else if node != nil && len(node.AvailableVersions) > 0 {
			for _, other := range node.InstalledVersions {
				if other.Slot != pkg.Slot && !repair[other.CPV()] && newerInstalled(other, pkg) {
					if repair[id] {
						reasons[id] = "damaged old slot with no indexed recipe"
					} else {
						reasons[id] = "related old slot with no indexed recipe"
					}
					break
				}
			}
		}
		if reasons[id] != "" {
			pool = append(pool, id)
		}
	}
	return pool, reasons
}

func newerInstalled(a, b vdb.Package) bool {
	x, err := atom.Parse(a.CPV())
	if err != nil || x.Version == nil {
		return false
	}
	y, err := atom.Parse(b.CPV())
	return err == nil && y.Version != nil && x.Version.Compare(y.Version) > 0
}

// Keep the original inventory intact and never promote VDB metadata to an ebuild.
func withoutCleanup(nodes graph.ResolverNodes, removed map[string]bool) graph.ResolverNodes {
	next := make(graph.ResolverNodes, len(nodes))
	for cp, n := range nodes {
		if len(n.InstalledVersions) == 0 {
			next[cp] = n
			continue
		}
		copy := *n
		copy.InstalledVersions = nil
		copy.Metadata = nil
		for _, pkg := range n.InstalledVersions {
			if !removed[pkg.CPV()] {
				copy.InstalledVersions = append(copy.InstalledVersions, pkg)
			}
		}
		next[cp] = &copy
	}
	return next
}

func (s repairScenario) planAutomatic(ctx context.Context) (repairPlan, error) {
	p := s.baseline
	preview, removed, targets, err := automaticScope(ctx, s.nodes, s.pkgs, s.needs, s.cfg)
	if err != nil {
		return p, err
	}
	if len(removed) == 0 {
		return searchRepairs(ctx, s.nodes, targets, s.cfg, p, s.reducible())
	}

	p.Attempts++
	if len(targets) == 0 {
		p.Verified = preview.After == 0
		e := effortFor(ctx)
		p.Search = &repairSearchReport{Adaptive: e.adaptive, Effort: e.budget.name, AttemptLimit: e.budget.attempts}
		if p.Verified {
			p.Search.Strategy = "Targeted cleanup"
		}
	} else {
		next := withoutCleanup(s.nodes, removed)
		var err error
		p, err = searchRepairs(ctx, next, targets, s.cfg, p, s.reducible())
		if err != nil {
			return p, err
		}
	}
	if !p.Verified {
		p.Limits = append(p.Limits, "Cleanup withheld because the remaining packages could not be repaired.")
		return p, nil
	}
	p.Cleanup = &preview
	p.Limits = append(p.Limits, "Conditional on reviewed cleanup. Check local uses and backups first. Replan after cleanup and run arise doctor rescue again.")
	return p, nil
}

func automaticScope(ctx context.Context, nodes graph.ResolverNodes, pkgs []vdb.Package, repair map[string]bool, cfg resolve.ResolveConfig) (cleanupPreview, map[string]bool, []string, error) {
	pool, reasons := retiredCandidates(pkgs, nodes, repair)
	var preview cleanupPreview
	if slices.ContainsFunc(pool, func(id string) bool { return repair[id] }) {
		g, err := planvalidate.NewCleanupGraph(planadapter.InstalledState(pkgs), pool)
		if err != nil {
			return preview, nil, nil, err
		}
		targets := g.Related(pool, repair)
		preview, err = previewCleanup(ctx, pkgs, g, targets, cfg.PortageConfig, reasons)
		if err != nil {
			return preview, nil, nil, err
		}
	}
	removed := map[string]bool{}
	for _, item := range preview.Results {
		removed[item.CPV] = true
	}
	var targets []string
	for _, pkg := range pkgs {
		if repair[pkg.CPV()] && !removed[pkg.CPV()] {
			targets = append(targets, pkg.CP()+":"+pkg.Slot)
		}
	}
	return preview, removed, targets, nil
}

// An update can strand an installed-only consumer that is still required
// today. Show the installed edge that prevents removing it before the update.
// This diagnostic never proposes a removal or changes the search graph.
func retainedBlockers(nodes graph.ResolverNodes, details []resolve.ConflictDetail) []string {
	var targets []string
	for _, d := range details {
		node := nodes[d.Package]
		if d.Kind != "post-solve-verification" || node == nil || len(node.AvailableVersions) > 0 {
			continue
		}
		for _, pkg := range node.InstalledVersions {
			if d.Slot == "" || d.Slot == pkg.Slot {
				targets = append(targets, pkg.CPV())
			}
		}
	}
	if len(targets) == 0 {
		return nil
	}
	slices.Sort(targets)
	targets = slices.Compact(targets)
	var pkgs []vdb.Package
	for _, n := range nodes {
		pkgs = append(pkgs, n.InstalledVersions...)
	}
	slices.SortFunc(pkgs, func(a, b vdb.Package) int { return strings.Compare(a.CPV(), b.CPV()) })
	g, err := planvalidate.NewCleanupGraph(planadapter.InstalledState(pkgs), targets)
	if err != nil {
		return nil
	}
	result, err := g.Select(targets, nil, nil, nil)
	if err != nil {
		return nil
	}
	var reasons []string
	for _, id := range targets {
		if reason := result.Kept[id]; reason != "" {
			reasons = append(reasons, "Keep "+id+" for now. It is "+reason+" on the installed system.")
		}
	}
	return reasons
}
