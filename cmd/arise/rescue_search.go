package main

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/vdb"
)

func solveRepairs(ctx context.Context, nodes graph.ResolverNodes, targets []string, cfg resolve.ResolveConfig, p repairPlan) (repairPlan, error) {
	g := nodes.ToResolveGraph()
	p.Attempts++
	result, _, err := checkedStage(ctx, g, targets, cfg)
	if err == nil {
		p.Verified = true
		p.Stages = append(p.Stages, rescueStage{result.Install, targets, jsonActions(result.Install)})
		return p, nil
	}
	p.Problems = append(p.Problems, err.Error())
	if ctx.Err() != nil {
		return p, ctx.Err()
	}
	// An intermediate version can supply the build dependency of an upgrade.
	// Re-solve against its simulated installed state before showing either step.
	for _, mid := range intermediateTargets(g, targets) {
		if ctx.Err() != nil {
			return p, ctx.Err()
		}
		p.Attempts++
		first, audit, err := checkedStage(ctx, g, []string{mid}, cfg)
		if err != nil || len(first.Install) == 0 {
			continue
		}
		next, err := afterRepair(nodes, audit)
		if err != nil {
			return p, err
		}
		p.Attempts++
		last, _, err := checkedStage(ctx, next, targets, cfg)
		if err != nil {
			continue
		}
		p.Verified = true
		p.Stages = []rescueStage{{first.Install, []string{mid}, jsonActions(first.Install)}, {last.Install, targets, jsonActions(last.Install)}}
		p.Limits = append(p.Limits, "Intermediate upgrade supplies a validated starting state. Replan after the first stage.")
		return p, nil
	}
	// Breadth first by number of policy entries, bounded on very old systems.
	queue := [][]string{{}}
	seen := map[string]bool{"": true}
	for len(queue) > 0 && p.Attempts < 40 {
		changes := queue[0]
		queue = queue[1:]
		current := cfg
		candidate := result
		if len(changes) > 0 {
			for _, entry := range changes {
				current.PortageConfig = repairPolicy(current.PortageConfig, entry)
			}
			p.Attempts++
			candidate, _, err = checkedStage(ctx, g, targets, current)
			if err == nil {
				p.Verified = true
				p.Changes = changes
				p.Stages = append(p.Stages, rescueStage{candidate.Install, targets, jsonActions(candidate.Install)})
				p.Limits = append(p.Limits, "Conditional on the listed policy changes. No files changed. Review and replan before installing.")
				return p, nil
			}
		}
		if ctx.Err() != nil {
			return p, ctx.Err()
		}
		if len(changes) >= 3 {
			continue
		}
		for _, edit := range repairEdits(g, targets, current, candidate) {
			if slices.Contains(changes, edit) {
				continue
			}
			proposal := append(slices.Clone(changes), edit)
			slices.Sort(proposal)
			key := strings.Join(proposal, "\n")
			if !seen[key] && len(seen) < 80 {
				seen[key] = true
				queue = append(queue, proposal)
			}
		}
	}
	p.Limits = append(p.Limits, "No validated repair within the search limits. No actions proposed.")
	return p, nil
}

func repairPolicy(cfg *portage.Config, entry string) *portage.Config {
	fields := strings.Fields(entry)
	clone := *cfg
	switch fields[0] {
	case "package.use":
		return configWithPackageUse(cfg, fields[1], fields[2:])
	case "package.unmask":
		clone.PackageUnmask = append(slices.Clone(cfg.PackageUnmask), fields[1])
	case "package.accept_keywords":
		rules := slices.Clone(cfg.PackageAcceptKeywordRules)
		if len(rules) == 0 {
			for name, value := range cfg.PackageAcceptKeywords {
				rules = append(rules, portage.PackageUseRule{Atom: name, Flags: strings.Fields(value)})
			}
		}
		clone.PackageAcceptKeywordRules = append(rules, portage.PackageUseRule{Atom: fields[1], Flags: fields[2:]})
	}
	return &clone
}

func repairEdits(g *resolve.DepGraph, targets []string, cfg resolve.ResolveConfig, result *resolve.ResolveResult) []string {
	pc := cfg.PortageConfig
	if pc == nil {
		return nil
	}
	arch := pc.MakeConf["ARCH"]
	var proposals []string
	candidates := slices.Clone(targets)
	if result != nil {
		for _, d := range result.ConflictDetails {
			candidates = append(candidates, d.Package)
			for _, alt := range d.Alternatives {
				if (alt.Kind == "package-use" || alt.Kind == "requester-use") && len(alt.UseChanges) > 0 {
					proposals = append(proposals, "package.use "+alt.Package+" "+strings.Join(alt.UseChanges, " "))
				}
			}
		}
	}
	// Inspect direct requirements even if a masked dependency failed before
	// the resolver could produce a structured slot conflict.
	depth := len(candidates)
	for i := 0; i < len(candidates) && i < 128; i++ {
		a, err := atom.ParsePackageAtom(candidates[i])
		if err != nil {
			continue
		}
		node := g.Packages[a.CP()]
		if node == nil {
			continue
		}
		var versions []*resolve.VersionInfo
		for _, v := range node.Versions {
			if v.Available && resolve.VersionMatchesConstraint(node.Atom, a, v) {
				versions = append(versions, v)
			}
		}
		slices.SortFunc(versions, compareRepairVersion)
		for _, v := range versions[:min(len(versions), 4)] {
			cpv := a.CP() + "-" + v.Version.Raw
			exact := "=" + cpv
			if v.Repository != "" {
				exact += "::" + v.Repository
			}
			if pc.PackageMaskStatus(cpv, v.Slot, v.Repository).Masked {
				proposals = append(proposals, "package.unmask "+exact)
			}
			if arch != "" && slices.Contains(strings.Fields(v.Keywords), "~"+arch) {
				proposals = append(proposals, "package.accept_keywords "+exact+" ~"+arch)
			}
			for _, flag := range a.UseFlags {
				if flag.Conditional || flag.Equal {
					continue
				}
				name := flag.Name
				if !flag.Enabled {
					name = "-" + name
				}
				proposals = append(proposals, "package.use "+exact+" "+name)
			}
			if i < depth {
				candidates = append(candidates, strings.Fields(v.Rdepend+" "+v.Depend+" "+v.Bdepend+" "+v.Idepend+" "+v.Pdepend)...)
			}
		}
	}
	slices.Sort(proposals)
	return slices.Compact(proposals)
}

func compareRepairVersion(a, b *resolve.VersionInfo) int {
	if c := b.Version.Compare(a.Version); c != 0 {
		return c
	}
	return strings.Compare(a.Repository, b.Repository)
}

func intermediateTargets(g *resolve.DepGraph, targets []string) []string {
	var result []string
	for _, t := range targets {
		a, err := atom.ParsePackageAtom(t)
		if err != nil {
			continue
		}
		node := g.Packages[a.CP()]
		if node == nil {
			continue
		}
		var choices []*resolve.VersionInfo
		for _, v := range node.Versions {
			old := node.GetInstalledVersionForSlot(v.Slot)
			if old == nil || !v.Available || v.Version.Compare(old.Version) <= 0 || a.Slot != "" && a.Slot != v.Slot || a.Repo != "" && v.Repository != a.Repo {
				continue
			}
			for _, goal := range node.Versions {
				if goal.Available && goal.Slot == v.Slot && goal.Version.Compare(v.Version) > 0 && resolve.VersionMatchesConstraint(node.Atom, a, goal) {
					choices = append(choices, v)
					break
				}
			}
		}
		slices.SortFunc(choices, compareRepairVersion)
		for _, v := range choices {
			target := "=" + a.CP() + "-" + v.Version.Raw
			if v.Repository != "" {
				target += "::" + v.Repository
			}
			result = append(result, target)
			if len(result) == 6 {
				return result
			}
		}
	}
	return result
}

func afterRepair(nodes graph.ResolverNodes, audit *independentPlanAudit) (*resolve.DepGraph, error) {
	next, err := projectRepair(nodes, audit)
	if err != nil {
		return nil, err
	}
	return next.ToResolveGraph(), nil
}

func projectRepair(nodes graph.ResolverNodes, audit *independentPlanAudit) (graph.ResolverNodes, error) {
	applied := planvalidate.ApplyPlan(audit.fixture.Installed, audit.plan)
	if len(applied.Violations) > 0 {
		return nil, fmt.Errorf("intermediate state: %s", applied.Violations[0].Message)
	}
	next := graph.ResolverNodes{}
	for cp, node := range nodes {
		copy := *node
		copy.InstalledVersions = nil
		copy.Metadata = nil
		next[cp] = &copy
	}
	changed := map[string]bool{}
	for _, action := range audit.plan.Actions {
		changed[action.Package.CPV] = true
	}
	for _, pkg := range applied.State.Packages {
		a, err := atom.Parse(pkg.CPV)
		if err != nil || a.Version == nil || next[a.CP()] == nil {
			return nil, fmt.Errorf("cannot simulate %q", pkg.CPV)
		}
		v := vdb.Package{Category: a.Category, Package: a.Package, Version: a.Version.Raw, Slot: pkg.Slot, Subslot: pkg.Subslot, Repository: pkg.Repository, EAPI: pkg.EAPI, RequiredUse: pkg.RequiredUse, Depend: pkg.Dependencies["DEPEND"], BDepend: pkg.Dependencies["BDEPEND"], RDepend: pkg.Dependencies["RDEPEND"], PDepend: pkg.Dependencies["PDEPEND"], IDepend: pkg.Dependencies["IDEPEND"]}
		for name, enabled := range pkg.Use {
			if enabled {
				v.Use = append(v.Use, name)
			}
		}
		for name := range pkg.IUse {
			v.IUse = append(v.IUse, name)
		}
		if !changed[pkg.CPV] {
			for _, original := range nodes[a.CP()].InstalledVersions {
				if original.CPV() == pkg.CPV {
					v = original
					break
				}
			}
		}
		node := next[a.CP()]
		node.InstalledVersions = append(node.InstalledVersions, v)
	}
	return next, nil
}
