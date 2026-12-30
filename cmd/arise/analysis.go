package main

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/planadapter"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/vdb"
)

type analysisReport interface{ print() }

func runAnalysis(ctx context.Context, cmd string, args []string) int {
	var report analysisReport
	var err error
	status := 0
	if *resume || *nodeps || *autoUnmaskW || *approvePlan != "" || *approvePlanSHA256 != "" || *savePlan != "" {
		fmt.Fprintf(os.Stderr, "%s requires a complete read-only analysis without mutation or approval options\n", cmd)
		return 2
	}
	switch cmd {
	case "why":
		report, err = explainInstalled(ctx, args)
	case "simulate":
		if len(args) == 1 && setName.MatchString(args[0]) {
			var world worldSimulation
			world, err = simulateSet(ctx, args[0])
			report = world
			if !world.Verified {
				status = 1
			}
		} else {
			report, err = simulateInstalled(ctx, args)
		}
	case "solve":
		var result solutionReport
		result, err = compareSolutions(ctx, args)
		report = result
		if len(result.Solutions) == 0 {
			status = 1
		}
	}
	if err == nil {
		if *jsonOutput {
			err = json.NewEncoder(os.Stdout).Encode(report)
		} else {
			report.print()
		}
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", cmd, err)
		return 1
	}
	return status
}

type whyReport struct {
	Suggestions []releaseTrial             `json:"suggestions,omitempty"`
	Keep        []keepReview               `json:"keep,omitempty"`
	Schema      int                        `json:"schema"`
	Results     []planvalidate.Explanation `json:"results"`
	Limits      []string                   `json:"limitations,omitempty"`
}

func explainInstalled(ctx context.Context, args []string) (whyReport, error) {
	r := whyReport{Schema: 1}
	keep := len(args) > 0 && args[0] == "--keep"
	suggest := len(args) > 0 && args[0] == "--suggest"
	trace := suggest || len(args) > 0 && args[0] == "--trace"
	if keep || trace || len(args) > 0 && args[0] == "--installed" {
		args = args[1:]
	}
	if len(args) != 1 {
		return r, fmt.Errorf("expected one installed atom")
	}
	ids, err := resolveUninstallTargets(*vdbDir, args)
	if err != nil {
		return r, err
	}
	pkgs, err := checkedRescueInventory(ctx, *vdbDir)
	if err != nil {
		return r, err
	}
	var roots, system []string
	cfg, err := portage.LoadEffectiveConfig(*portageConfigRoot)
	if err == nil {
		system = cfg.SystemSet
		roots, err = cleanupRoots(*worldFile, cfg)
	}
	if err != nil {
		r.Limits = append(r.Limits, "Incomplete selection history. "+err.Error())
	}
	all := make([]string, len(pkgs))
	for i, p := range pkgs {
		all[i] = p.CPV()
	}
	elf, linkErr := cleanupELF(ctx, *vdbDir, pkgs, all)
	if linkErr != nil {
		r.Limits = append(r.Limits, "Cannot check recorded ELF consumers. "+linkErr.Error())
	}
	state := planadapter.InstalledState(pkgs)
	explain := planvalidate.ExplainLinked
	if trace {
		explain = planvalidate.TraceLinked
	}
	r.Results, err = explain(state, roots, system, ids, elf)
	if err == nil && suggest {
		if len(r.Limits) > 0 {
			return r, fmt.Errorf("cannot suggest rebuilds with incomplete evidence: %s", r.Limits[0])
		}
		for _, x := range r.Results {
			t, err := releasePreview(ctx, x, state)
			if err != nil {
				return r, err
			}
			r.Suggestions = append(r.Suggestions, t)
		}
	}
	if err == nil && keep {
		err = r.reviewRetention(ctx, pkgs, cfg, state)
	}
	return r, err
}

func (r whyReport) print() {
	for _, x := range r.Results {
		fmt.Printf("%s  |  %d runtime and %d build or install references\n", x.CPV, len(x.Runtime), len(x.Build))
		if x.Trace != nil {
			printTrace(x.Trace)
		}
		if len(x.Path) == 0 {
			fmt.Println("  No path found from known selections. This does not establish safe removal.")
		}
		if x.Trace == nil {
			printPreferredPaths(x)
		}
		if len(x.ELF) > 0 {
			fmt.Printf("  %d recorded ELF consumers\n", len(x.ELF))
		}
		for _, edges := range [][]planvalidate.Edge{x.Runtime, x.Build, x.ELF} {
			limit := len(edges)
			if !*verbose {
				limit = min(limit, 4)
			}
			for _, edge := range edges[:limit] {
				fmt.Printf("    %s  %s\n", edge.From, edgeLabel(edge))
			}
			if limit < len(edges) {
				fmt.Printf("    %d more. Use --verbose for all references.\n", len(edges)-limit)
			}
		}
	}
	for _, t := range r.Suggestions {
		fmt.Println(t.text())
	}
	for _, review := range r.Keep {
		review.print()
	}
	for _, msg := range r.Limits {
		fmt.Println(reportText(msg))
	}
	fmt.Println("Build requirements describe the recorded build. ELF references come from installed linkage records.")
}

func edgeLabel(e planvalidate.Edge) string {
	label := e.Class + " " + e.Requirement
	for _, guard := range e.Guards {
		label += " when " + guard
	}
	if e.Alternative {
		label += " (one of several matches)"
	}
	return reportText(label)
}

type simulation struct {
	Schema   int                      `json:"schema"`
	Scenario string                   `json:"scenario"`
	Flag     string                   `json:"flag,omitempty"`
	Changed  []string                 `json:"changed"`
	Before   int                      `json:"runtime_before"`
	After    int                      `json:"runtime_after"`
	New      []planvalidate.Violation `json:"new_runtime"`
	Gone     []planvalidate.Violation `json:"cleared_runtime"`
	Removed  int                      `json:"findings_on_removed_packages"`
	Build    []planvalidate.Violation `json:"new_build_requirements"`
	Risks    []string                 `json:"selection_and_linkage_risks"`
}

func simulateInstalled(ctx context.Context, args []string) (simulation, error) {
	s := simulation{Schema: 1, Changed: []string{}, Risks: []string{}}
	if len(args) < 2 {
		return s, fmt.Errorf("expected --remove ATOM ..., --enable-use FLAG or --disable-use FLAG")
	}
	s.Scenario = strings.TrimPrefix(args[0], "--")
	switch args[0] {
	case "--remove":
	case "--enable-use", "--disable-use":
		s.Flag, args = args[1], args[1:]
		if !depstring.ValidUseName(s.Flag) {
			return s, fmt.Errorf("invalid USE flag %q", s.Flag)
		}
	default:
		return s, fmt.Errorf("unknown scenario %q", args[0])
	}
	var targets []string
	var err error
	if len(args) > 1 {
		targets, err = resolveUninstallTargets(*vdbDir, args[1:])
		if err != nil {
			return s, err
		}
	}
	pkgs, err := checkedRescueInventory(ctx, *vdbDir)
	if err != nil {
		return s, err
	}
	if len(pkgs) == 0 {
		return s, fmt.Errorf("no installed state to simulate")
	}
	s.project(planadapter.InstalledState(pkgs), targets)
	if s.Flag == "" {
		err = s.removalRisks(ctx, pkgs)
	}
	return s, err
}

func (s *simulation) project(before []planvalidate.Package, targets []string) {
	scope := map[string]bool{}
	for _, id := range targets {
		scope[id] = true
	}
	var after []planvalidate.Package
	for _, pkg := range before {
		if len(scope) == 0 || scope[pkg.CPV] {
			if s.Scenario == "remove" {
				s.Changed = append(s.Changed, pkg.CPV)
				continue
			}
			enabled := s.Scenario == "enable-use"
			if pkg.IUse[s.Flag] && pkg.Use[s.Flag] != enabled {
				pkg.Use = maps.Clone(pkg.Use)
				if pkg.Use == nil {
					pkg.Use = map[string]bool{}
				}
				pkg.Use[s.Flag] = enabled
				s.Changed = append(s.Changed, pkg.CPV)
			}
		}
		after = append(after, pkg)
	}
	old, now := planvalidate.InstalledFindings(before), planvalidate.InstalledFindings(after)
	s.Before, s.After = len(old), len(now)
	s.New = additionalIssues(old, now)
	s.Gone = []planvalidate.Violation{}
	for _, v := range additionalIssues(now, old) {
		if s.Scenario == "remove" && scope[v.Package] {
			s.Removed++
			continue
		}
		s.Gone = append(s.Gone, v)
	}
	s.Build = additionalIssues(planvalidate.BuildFindings(before), planvalidate.BuildFindings(after))
}

func additionalIssues(before, after []planvalidate.Violation) []planvalidate.Violation {
	known := map[planvalidate.Violation]bool{}
	for _, v := range before {
		known[v] = true
	}
	result := []planvalidate.Violation{}
	for _, v := range after {
		if !known[v] {
			result = append(result, v)
		}
	}
	return result
}

func (s *simulation) removalRisks(ctx context.Context, pkgs []vdb.Package) error {
	cfg, err := portage.LoadEffectiveConfig(*portageConfigRoot)
	if err != nil {
		return err
	}
	roots, err := cleanupRoots(*worldFile, cfg)
	if err != nil {
		return err
	}
	state := planadapter.InstalledState(pkgs)
	graph, err := planvalidate.NewCleanupGraph(state, s.Changed)
	if err != nil {
		return err
	}
	elf, err := cleanupELF(ctx, *vdbDir, pkgs, s.Changed)
	if err != nil {
		return err
	}
	retained, err := graph.Select(s.Changed, roots, cfg.SystemSet, elf)
	if err != nil {
		s.Risks = append(s.Risks, err.Error())
		return nil
	}
	for _, id := range s.Changed {
		if why := retained.Kept[id]; why != "" {
			s.Risks = append(s.Risks, id+"  "+why)
		}
	}
	return nil
}

func (s simulation) print() {
	fmt.Printf("Simulation  |  %s  |  Packages changed  %d\n", strings.TrimSpace(s.Scenario+" "+s.Flag), len(s.Changed))
	for _, id := range s.Changed {
		fmt.Println("  ", id)
	}
	fmt.Printf("Runtime findings  %d -> %d  |  %d new, %d cleared, %d on removed packages\n", s.Before, s.After, len(s.New), len(s.Gone), s.Removed)
	for _, r := range s.Risks {
		fmt.Println("  Retention check ", reportText(r))
	}
	for _, group := range []struct {
		name string
		rows []planvalidate.Violation
	}{{"New", s.New}, {"Cleared", s.Gone}, {"Build or install", s.Build}} {
		for _, v := range group.rows {
			fmt.Printf("  %s  %s  %s  %s  %s\n", group.name, v.Package, v.DependencyClass, reportText(v.Requirement), reportText(v.Message))
		}
	}
	fmt.Println("Installed metadata only. No rebuilds, replacement providers or policy changes simulated.")
}

func printPreferredPaths(x planvalidate.Explanation) {
	for _, edge := range x.Path {
		fmt.Printf("  %s -> %s  %s\n", edge.From, edge.To, edgeLabel(edge))
	}
	if len(x.WorldPath) > 0 && !slices.EqualFunc(x.WorldPath, x.Path, func(a, b planvalidate.Edge) bool { return a.From == b.From && a.To == b.To }) {
		fmt.Println("  Shortest path from world")
		for _, edge := range x.WorldPath {
			fmt.Printf("    %s -> %s  %s\n", edge.From, edge.To, edgeLabel(edge))
		}
	}
}
