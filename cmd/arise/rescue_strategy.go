package main

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/resolve"
)

type repairStrategy struct {
	Name       string        `json:"strategy"`
	Actions    int           `json:"actions"`
	Downgrades []string      `json:"downgrades,omitempty"`
	Changes    []string      `json:"policy_changes,omitempty"`
	Stages     []rescueStage `json:"stages"`
}

type repairSearchReport struct {
	InstalledDependencies bool             `json:"installed_dependencies,omitempty"`
	Adaptive              bool             `json:"adaptive,omitempty"`
	Effort                string           `json:"effort"`
	Escalated             bool             `json:"escalated,omitempty"`
	AttemptLimit          int              `json:"attempt_limit"`
	Stopped               string           `json:"stopped,omitempty"`
	Strategy              string           `json:"strategy,omitempty"`
	Downgrades            []string         `json:"downgrades,omitempty"`
	Reason                string           `json:"reason,omitempty"`
	Alternatives          []repairStrategy `json:"alternatives,omitempty"`
}

type repairSearch struct {
	ctx          context.Context
	settings     effortSettings
	started      time.Time
	lastProgress time.Time
	budget       effortBudget
	targets      []string
	cfg          resolve.ResolveConfig
	attempts     int
	best         []repairStrategy
	rejected     string
}

func solveRepairs(ctx context.Context, nodes graph.ResolverNodes, targets []string, cfg resolve.ResolveConfig, p repairPlan) (repairPlan, error) {
	return searchRepairs(ctx, nodes, targets, cfg, p, nil)
}

func searchRepairs(ctx context.Context, nodes graph.ResolverNodes, targets []string, cfg resolve.ResolveConfig, p repairPlan, reducible map[string]bool) (repairPlan, error) {
	e := effortFor(ctx)
	s := repairSearch{ctx: ctx, settings: e, budget: e.budget, started: time.Now(), targets: targets, cfg: cfg, attempts: p.Attempts}
	g := nodes.ToResolveGraph()
	s.progress("Checking current policy")
	if ctx.Err() != nil {
		return p, ctx.Err()
	}
	result, audit, err := s.try(g, targets, cfg)
	if err == nil {
		s.accept("Current policy", nil, []rescueStage{stageFor(targets, result, audit)})
		if e.budget.grouped > 0 && len(targets) > 1 && len(reducible) > 0 {
			s.reduceRebuilds(g, reducible)
		}
		return s.finish(p)
	}
	p.Problems = append(p.Problems, err.Error())
	if s.tryInstalledDependencies(nodes, g, &p) {
		p, err = s.finish(p)
		p.Search.InstalledDependencies = true
		p.Limits = append(p.Limits, "Uses recorded dependencies for retained packages and current recipes for rebuilds. Preview these targets with --pretend --deep --complete-graph --dynamic-deps=false --oneshot install.")
		if slices.ContainsFunc(p.Stages[0].sources, func(a resolve.PkgAction) bool { return a.InstalledVersion == "" }) {
			p.Limits = append(p.Limits, "New slots need separate installation. Rescue apply requires a recoverable installed package for each action.")
		}
		return p, err
	}
	if err := s.explore(nodes, g, result); err != nil {
		return p, err
	}
	if s.canEscalate() {
		s.budget = deepSearch
		s.progress("Normal search found no verified repair. Expanding to deep")
		if err := s.explore(nodes, g, result); err != nil {
			return p, err
		}
	}
	return s.finish(p)
}

// An unchanged version in an old VDB can have very different dependencies
// from today's recipe. Try the actual retained state before proposing policy
// changes. Keep the current recipe for every build and audit the entire plan.
func (s *repairSearch) tryInstalledDependencies(nodes graph.ResolverNodes, g *resolve.DepGraph, p *repairPlan) bool {
	cfg := s.cfg
	if s.done() || !cfg.DynamicDeps || !cfg.Deep || !cfg.CompleteGraph || !cfg.ExplicitReinstall || cfg.Update || cfg.UsePkg || slices.Contains(s.targets, "@world") {
		return false
	}
	s.progress("Checking dependencies recorded at installation")
	cfg.DynamicDeps = false
	result, audit, err := s.try(g, s.targets, cfg)
	if err != nil || len(result.Install) == 0 {
		if err != nil && result != nil && (len(result.Uninstall) > 0 || len(result.Conflicts) > 0) && !slices.Contains(p.Problems, err.Error()) {
			p.Problems = append(p.Problems, "With installed dependencies, "+err.Error())
			if s.ctx.Err() == nil {
				p.Problems = append(p.Problems, retainedBlockers(nodes, result.ConflictDetails)...)
			}
		}
		return false
	}
	s.accept("Retain installed dependencies", nil, []rescueStage{stageFor(s.targets, result, audit)})
	return true
}

// A dependency upgrade can repair a retained consumer without rebuilding
// it. Explicit requests and damaged payloads are never candidates to skip.
func (s *repairSearch) reduceRebuilds(g *resolve.DepGraph, allowed map[string]bool) {
	s.progress("Checking for unnecessary rebuilds")
	targets := s.targets
	for _, id := range s.targets {
		if len(targets) < 2 || s.done() {
			return
		}
		if !allowed[id] {
			continue
		}
		trial := slices.DeleteFunc(slices.Clone(targets), func(t string) bool { return id == t })
		if len(trial) == 0 {
			continue
		}
		result, audit, err := s.try(g, trial, s.cfg)
		if err != nil || len(result.Install) == 0 || len(result.Install) >= s.best[0].Actions {
			continue
		}
		if !noNewDowngrades(previewDowngrades(result.Install), s.best[0].Downgrades) {
			continue
		}
		targets = trial
		s.accept("Fewer explicit rebuilds", nil, []rescueStage{stageFor(trial, result, audit)})
	}
}

func (s *repairSearch) canEscalate() bool {
	return s.settings.adaptive && s.budget == normalSearch && len(s.best) == 0 && s.ctx.Err() == nil
}

func (s *repairSearch) progress(message string) {
	if w := s.settings.progress; w != nil {
		s.lastProgress = time.Now()
		fmt.Fprintf(w, "  %s  |  %s  |  %d/%d attempts  |  %s\n", message, s.budget.name, s.attempts, s.budget.attempts, time.Since(s.started).Round(time.Millisecond))
	}
}

func (s *repairSearch) try(g *resolve.DepGraph, targets []string, cfg resolve.ResolveConfig) (*resolve.ResolveResult, *independentPlanAudit, error) {
	s.attempts++
	if s.attempts%10 == 0 || (s.settings.progress != nil && time.Since(s.lastProgress) > time.Second) {
		s.progress("Checking another repair")
	}
	result, audit, err := checkedStage(s.ctx, g, targets, cfg)
	if err != nil && result != nil && result.Verified && len(result.Uninstall) == 0 && len(result.Conflicts) == 0 && s.rejected == "" && s.ctx.Err() == nil {
		s.rejected = err.Error()
	}
	return result, audit, err
}

func (s *repairSearch) done() bool {
	return s.ctx.Err() != nil || s.attempts >= s.budget.attempts || (len(s.best) > 0 && s.budget.grouped == 0)
}

func stageFor(targets []string, result *resolve.ResolveResult, audit *independentPlanAudit) rescueStage {
	stage := rescueStage{sources: result.Install, Targets: targets, Actions: jsonActions(result.Install), Warnings: warningsForDisplay(result.Warnings, false)}
	if audit != nil {
		stage.Deferred = audit.deferred
	}
	return stage
}

func (s *repairSearch) explore(nodes graph.ResolverNodes, g *resolve.DepGraph, result *resolve.ResolveResult) error {
	if s.done() {
		return nil
	}
	if s.budget.intermediate > 0 {
		s.progress("Checking intermediate upgrades")
		if err := s.intermediates(nodes, g, nil); err != nil {
			return err
		}
	}
	if !s.done() && len(s.best) == 0 && s.cfg.PortageConfig != nil {
		s.progress("Comparing policy changes")
		s.policies(g, result)
	}
	return nil
}

// Each prefix has passed both order and final-state validation. Limit the
// intermediate search to half the budget to leave room for policy trials.
func (s *repairSearch) intermediates(nodes graph.ResolverNodes, g *resolve.DepGraph, prefix []rescueStage) error {
	for _, mid := range intermediateTargets(g, s.targets, s.budget.intermediate) {
		if s.done() || s.attempts >= s.budget.attempts/2 {
			break
		}
		targets := []string{mid}
		first, audit, err := s.try(g, targets, s.cfg)
		if err != nil || len(first.Install) == 0 || s.done() {
			continue
		}
		next, err := projectRepair(nodes, audit)
		if err != nil {
			return err
		}
		stages := append(slices.Clone(prefix), stageFor(targets, first, audit))
		projected := next.ToResolveGraph()
		last, lastAudit, err := s.try(projected, s.targets, s.cfg)
		if err == nil {
			s.accept("Intermediate upgrade", nil, append(stages, stageFor(s.targets, last, lastAudit)))
		} else if len(stages)+1 < s.budget.stages && !s.done() {
			if err := s.intermediates(next, projected, stages); err != nil {
				return err
			}
		}
	}
	return nil
}

func rankRepair(a, b repairStrategy) int {
	// Only compare policy edits if no current-policy plan passed.
	// Cleanup is fixed for every candidate in this search.
	return cmp.Or(cmp.Compare(len(a.Downgrades), len(b.Downgrades)), cmp.Compare(len(a.Changes), len(b.Changes)), cmp.Compare(a.Actions, b.Actions), cmp.Compare(len(a.Stages), len(b.Stages)))
}

func (s *repairSearch) accept(name string, changes []string, stages []rescueStage) {
	choice := repairStrategy{Name: name, Stages: stages, Changes: changes}
	for _, stage := range stages {
		choice.Actions += len(stage.Actions)
		choice.Downgrades = append(choice.Downgrades, previewDowngrades(stage.sources)...)
	}
	improved := len(s.best) == 0 || rankRepair(choice, s.best[0]) < 0
	s.best = append(s.best, choice)
	slices.SortStableFunc(s.best, rankRepair)
	if len(s.best) > 3 {
		s.best = s.best[:3]
	}
	if improved {
		s.progress(fmt.Sprintf("Best verified repair so far  %d actions, %d downgrades, %d policy edits", choice.Actions, len(choice.Downgrades), len(choice.Changes)))
	}
}

func (s *repairSearch) finish(p repairPlan) (repairPlan, error) {
	p.Attempts = s.attempts
	p.Search = &repairSearchReport{Adaptive: s.settings.adaptive, Effort: s.budget.name, AttemptLimit: s.budget.attempts, Escalated: s.settings.budget != s.budget}
	if err := s.ctx.Err(); err != nil {
		p.Search.Stopped = err.Error()
		p.Limits = append(p.Limits, "Search stopped early. This result is for review only. Run a fresh search before applying.")
	}
	if len(s.best) == 0 {
		if s.rejected != "" {
			p.Limits = append(p.Limits, "Full repair check failed. "+s.rejected+". Review arise doctor deps.")
		}
		p.Limits = append(p.Limits, "No validated repair within the search limits. No actions proposed.")
		return p, nil
	}
	best := s.best[0]
	p.Verified, p.Changes, p.Stages = true, best.Changes, best.Stages
	if len(p.Stages) > 0 && len(p.Stages[len(p.Stages)-1].Deferred) > 0 {
		p.Limits = append(p.Limits, "Unrelated dependency findings will remain. Run arise doctor deps after this repair.")
	}
	p.Search.Strategy, p.Search.Downgrades = best.Name, best.Downgrades
	p.Search.Alternatives = s.best[1:]
	if len(s.best) > 1 {
		p.Search.Reason = repairReason(best, s.best[1])
	}
	if len(p.Changes) > 0 {
		p.Limits = append(p.Limits, "Conditional on the listed policy changes. No files changed. Review and replan before installing.")
	}
	if len(p.Stages) > 1 {
		p.Limits = append(p.Limits, "Intermediate upgrade supplies a validated starting state. Replan after the first stage.")
	}
	return p, nil
}

func repairReason(a, b repairStrategy) string {
	switch {
	case len(a.Downgrades) != len(b.Downgrades):
		return "Fewer same-slot downgrades than the next option."
	case len(a.Changes) != len(b.Changes):
		return "Fewer policy edits than the next option."
	case a.Actions != b.Actions:
		return "Fewer package actions than the next option."
	case len(a.Stages) != len(b.Stages):
		return "Fewer stages than the next option."
	default:
		return "Equal measured cost. The first verified option wins the tie."
	}
}

func (s *repairSearch) policies(g *resolve.DepGraph, initial *resolve.ResolveResult) {
	queue := [][]string{{}}
	seen := map[string]bool{"": true}
	for len(queue) > 0 && !s.done() {
		changes := queue[0]
		queue = queue[1:]
		cfg := s.cfg
		candidate := initial
		if len(changes) > 0 {
			for _, line := range changes {
				cfg.PortageConfig = repairPolicy(cfg.PortageConfig, line)
			}
			var err error
			var audit *independentPlanAudit
			candidate, audit, err = s.try(g, s.targets, cfg)
			if err == nil {
				s.accept("Requires policy review", changes, []rescueStage{stageFor(s.targets, candidate, audit)})
				continue
			}
		}
		if s.done() {
			break
		}
		// Once a solved graph fails independent validation, unrelated
		// keyword and unmask suggestions cannot substantiate the repair.
		if candidate != nil && candidate.Verified && len(candidate.Conflicts) == 0 {
			continue
		}
		batch := groupRepairEdits(candidate, s.budget.grouped)
		if len(batch) > 1 {
			if next := uniquePolicy(changes, batch, seen); next != nil && len(next) <= s.budget.grouped {
				queue = append([][]string{next}, queue...)
			}
		}
		if len(changes) >= s.budget.edits {
			continue
		}
		var edits []string
		if len(batch) > 1 || wideUseConflict(candidate, s.budget.edits) {
			// Avoid enumerating every subset of a coordinated change.
			// Test shared requesting features separately.
			edits = sharedRequesterEdits(candidate, s.targets)
		} else {
			edits = repairEdits(g, s.targets, cfg, candidate, s.budget.versions)
		}
		for _, edit := range edits {
			if len(seen) >= 2*s.budget.attempts {
				break
			}
			if next := uniquePolicy(changes, []string{edit}, seen); next != nil {
				queue = append(queue, next)
			}
		}
	}
}

func wideUseConflict(result *resolve.ResolveResult, depth int) bool {
	if result == nil {
		return false
	}
	packages := map[string]bool{}
	for _, d := range result.ConflictDetails {
		if d.Kind == "use-change" {
			packages[d.Package] = true
		}
	}
	return len(packages) > depth
}

func sharedRequesterEdits(result *resolve.ResolveResult, targets []string) []string {
	counts := map[string]int{}
	var edits []string
	for _, d := range result.ConflictDetails {
		for _, a := range d.Alternatives {
			if a.Kind != "requester-use" || !singlePreviewTarget(targets, a.Package) || !validPreviewRule(a) {
				continue
			}
			edit := "package.use " + a.Package + " " + strings.Join(a.UseChanges, " ")
			counts[edit]++
			if counts[edit] == 2 {
				edits = append(edits, edit)
			}
		}
	}
	slices.Sort(edits)
	return edits
}

func uniquePolicy(base, edits []string, seen map[string]bool) []string {
	next := append(slices.Clone(base), edits...)
	slices.Sort(next)
	next = slices.Compact(next)
	key := strings.Join(next, "\n")
	if seen[key] || !consistentEdits(next) {
		return nil
	}
	seen[key] = true
	return next
}

// Policy order must never decide an apparent repair.
func consistentEdits(lines []string) bool {
	flags := map[string]string{}
	for _, line := range lines {
		fields := strings.Fields(line)
		if fields[0] != "package.use" {
			continue
		}
		for _, flag := range fields[2:] {
			key := fields[1] + " " + strings.TrimPrefix(flag, "-")
			if prev := flags[key]; prev != "" && prev != flag {
				return false
			}
			flags[key] = flag
		}
	}
	return true
}

// Use only dependency-side USE requirements for a coordinated trial.
// REQUIRED_USE choices and requester feature switches remain alternatives.
func groupRepairEdits(result *resolve.ResolveResult, limit int) []string {
	if limit == 0 || result == nil {
		return nil
	}
	policy := previewPolicy{limit: limit, flags: map[string]string{}}
	cfg := resolve.ResolveConfig{}
	for _, detail := range result.ConflictDetails {
		if detail.Kind == "use-change" && !policy.extend(&cfg, []resolve.ConflictDetail{detail}) {
			return nil
		}
	}
	for i, line := range policy.lines {
		policy.lines[i] = "package.use " + line
	}
	return policy.lines
}
