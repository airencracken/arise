package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/planadapter"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/vdb"
)

type worldSimulation struct {
	Set          string              `json:"set,omitempty"`
	Transitions  []blockerTransition `json:"blocker_transitions,omitempty"`
	OrderFailure string              `json:"build_order_failure,omitempty"`
	Migration    *worldMigration     `json:"migration,omitempty"`
	Blockers     []string            `json:"blocker_removals,omitempty"`
	requesters   []string
	Conflicts    []resolve.ConflictDetail `json:"conflicts,omitempty"`
	Schema       int                      `json:"schema"`
	Verified     bool                     `json:"verified"`
	Warnings     []string                 `json:"warnings,omitempty"`
	Actions      []jsonAction             `json:"actions"`
	Before       int                      `json:"runtime_before"`
	After        int                      `json:"runtime_after"`
	Added        []planvalidate.Violation `json:"new_runtime"`
	Bindings     []planvalidate.Violation `json:"changed_build_bindings"`
	Rejected     []planvalidate.Violation `json:"audit_failures"`
	Failure      string                   `json:"failure,omitempty"`
}

func simulateSet(ctx context.Context, target string) (worldSimulation, error) {
	w := worldSimulation{Schema: 1}
	_, err := withRepairScenario(ctx, []string{target}, func(ctx context.Context, s repairScenario) (repairPlan, error) {
		var roots []string
		if target == "@world" {
			var err error
			roots, err = cleanupRoots(*worldFile, s.cfg.PortageConfig)
			if err != nil {
				return repairPlan{}, err
			}
		}
		s.cfg.Deep = *deep
		var inventory *worldInventory
		w, inventory = worldProjection(ctx, s, s.cfg.Deep)
		w.Set = target
		if target == "@world" && s.cfg.Deep && inventory != nil && len(w.Added) > 0 && ctx.Err() == nil {
			w.Migration = inspectMigration(ctx, s, w, inventory, roots)
		}
		return repairPlan{}, ctx.Err()
	})
	return w, err
}

func projectWorld(ctx context.Context, s repairScenario) worldSimulation {
	w, _ := worldProjection(ctx, s, false)
	return w
}

type worldInventory struct {
	before, after []planvalidate.Package
}

// Only the read-only deep simulation may inspect a plan that requires
// blocker removals. The solver still requires install-only repair stages.
func worldProjection(ctx context.Context, s repairScenario, inspect bool) (worldSimulation, *worldInventory) {
	w := worldSimulation{Schema: 1, Before: len(planvalidate.InstalledFindings(planadapter.InstalledState(s.pkgs)))}
	w.After = w.Before
	g := s.nodes.ToResolveGraph()
	result, err := resolve.ResolveContext(ctx, g, s.targets, s.cfg)
	if result != nil {
		w.Conflicts = result.ConflictDetails
	}
	if err != nil {
		w.Failure = err.Error()
		return w, nil
	}
	stageErr := installStageError(result)
	if stageErr != nil {
		w.Failure = stageErr.Error()
		if !inspect || result == nil || !result.Verified || len(result.Conflicts) != 0 || len(result.Uninstall) == 0 {
			return w, nil
		}
		for _, a := range result.Uninstall {
			if a.Atom == nil {
				return w, nil
			}
			w.Blockers = append(w.Blockers, a.Atom.CPV())
		}
	}
	audit, err := prepareIndependentPlanAudit(g, result, s.targets, s.cfg)
	if err != nil {
		w.Failure = err.Error()
		return w, nil
	}
	if audit == nil {
		w.Failure = "Missing independent evidence"
		return w, nil
	}
	w.Actions = jsonActions(result.Install)
	w.Warnings = warningsForDisplay(result.Warnings, false)
	w.requesters = newSlotConsumers(result.Install, s.pkgs)
	w.Failure = ""
	projected := planvalidate.ApplyPlan(audit.fixture.Installed, audit.plan)
	if len(projected.Violations) > 0 {
		w.Failure = projected.Violations[0].Message
		return w, nil
	}
	final := projected.State.Packages
	w.auditProjection(audit, final, result)
	if stageErr != nil {
		w.Verified = false
		if w.Failure == "" {
			w.Failure = stageErr.Error()
		}
	}
	return w, &worldInventory{before: audit.fixture.Installed, after: final}
}

func (w *worldSimulation) auditProjection(audit *independentPlanAudit, final []planvalidate.Package, result *resolve.ResolveResult) {
	old := audit.fixture.Installed
	before, after := planvalidate.InstalledFindings(old), planvalidate.InstalledFindings(final)
	w.Before, w.After = len(before), len(after)
	w.Added = additionalIssues(before, after)
	w.Bindings = planvalidate.ChangedBuildBindings(old, final)
	impact := audit.validate()
	w.Rejected = impact.Violations
	if len(w.Blockers) > 0 {
		var err error
		w.Transitions, err = rehearseBlockers(audit, result)
		if err != nil {
			w.OrderFailure = err.Error()
		}
		return
	}
	if err := planvalidate.ValidateRepairOrder(audit.fixture, audit.plan); err != nil {
		w.OrderFailure = err.Error()
		w.Failure = w.OrderFailure
	}
	if !impact.Valid || len(after) > 0 || w.Failure != "" {
		return
	}
	finalCheck := planvalidate.ValidateFinalState(audit.fixture, audit.plan)
	w.Verified = finalCheck.Valid
	w.Rejected = finalCheck.Violations
}

func (w worldSimulation) print() {
	label := w.Set
	if label == "@world" {
		label = "World"
	}
	fmt.Printf("%s simulation  |  %d proposed actions  |  fully verified %t\n", label, len(w.Actions), w.Verified)
	printStageWarnings(os.Stdout, w.Warnings)
	if w.Actions != nil {
		fmt.Printf("Runtime findings  %d -> %d  |  %d new\n", w.Before, w.After, len(w.Added))
		for _, v := range w.Rejected {
			fmt.Printf("  Audit  %s  %s  %s  %s\n", v.Package, v.DependencyClass, reportText(v.Requirement), reportText(v.Message))
		}
		fmt.Printf("Changed historical build bindings  %d\n", len(w.Bindings))
		if *verbose {
			for _, v := range w.Bindings {
				fmt.Printf("  %s  %s  %s\n", v.Package, v.DependencyClass, reportText(v.Requirement))
			}
			for _, a := range w.Actions {
				fmt.Printf("  %s  %s  %s\n", a.Action, a.CPV, reportText(a.Reason))
			}
		}
	}
	printTransitions(w.Transitions)
	if w.OrderFailure != "" && w.Failure != w.OrderFailure {
		fmt.Println("  Build order  " + reportText(w.OrderFailure))
	}
	if w.Migration != nil {
		w.Migration.print()
	}
	if w.Failure != "" {
		fmt.Println(reportText(w.Failure))
	}
	if !w.Verified {
		fmt.Printf("Review the findings before updating. Try arise solve %s.\n", w.Set)
	}
}

// Verify repairs separately, then project their installed metadata into a
// fresh graph for the world update. Never carry assumptions about the old
// package set into the second resolver pass.
func (r *solutionReport) world(ctx context.Context, s repairScenario, original graph.ResolverNodes) error {
	if _, err := cleanupRoots(*worldFile, s.cfg.PortageConfig); err != nil {
		return err
	}
	p := s.baseline
	p.Attempts++
	s.cfg.Deep = *deep
	probe := projectWorld(ctx, s)
	if !probe.Verified && len(s.needs) > 0 && !r.Options.NoRemovals {
		preview, removed, targets, err := automaticScope(ctx, original, s.pkgs, s.needs, s.cfg)
		if err != nil {
			return err
		}
		if len(removed) > 0 {
			p.Cleanup = &preview
			s.nodes = withoutCleanup(s.nodes, removed)
			s.pkgs = slices.DeleteFunc(slices.Clone(s.pkgs), func(pkg vdb.Package) bool { return removed[pkg.CPV()] })
		}
		if len(targets) > 0 {
			p.Attempts++
			if err := prependRepairs(ctx, &s, &p, targets); err != nil {
				r.Rejected = append(r.Rejected, "Repair before world update: "+err.Error())
				return ctx.Err()
			}
		}
		p.Attempts++
		probe = projectWorld(ctx, s)
	}
	if probe.Verified {
		p.Verified = true
		p.Stages = append(p.Stages, rescueStage{Targets: s.targets, Actions: probe.Actions, Warnings: probe.Warnings})
		r.add("World update", p, s.pkgs)
		return nil
	}
	return r.worldAlternatives(ctx, s, p, probe)
}

func (r *solutionReport) worldAlternatives(ctx context.Context, s repairScenario, p repairPlan, probe worldSimulation) error {
	if probe.Failure != "" {
		r.Rejected = append(r.Rejected, probe.Failure)
	}
	consumers, pins, buildConsumers := probe.options(s.pkgs)
	for _, v := range probe.Rejected {
		r.Rejected = append(r.Rejected, v.Package+" "+v.Message+" "+v.Requirement)
	}
	if len(consumers) > 0 {
		trial := s
		trial.targets = append(slices.Clone(s.targets), consumers...)
		r.worldTrial(ctx, trial, p, "Also request affected consumers "+strings.Join(consumers, ", "), solveOptions{})
	}
	if len(pins) > 0 {
		r.worldTrial(ctx, s, p, "Hold providers", solveOptions{Keep: pins})
		holds := append(slices.Clone(pins), probe.requesters...)
		slices.Sort(holds)
		before := len(r.Solutions)
		r.worldTrial(ctx, s, p, "Stay in installed slots", solveOptions{existingSlots: true, Keep: slices.Compact(holds)})
		if len(r.Solutions) > before && len(buildConsumers) > 0 && len(buildConsumers) < len(consumers) {
			r.retryBuildConsumers(ctx, s, p, buildConsumers, r.Solutions[before].Holds)
		}
	}
	return ctx.Err()
}

// Runtime and historical build bindings can require different remedies.
// Preserve the conservative solution, then try the affected build consumers
// explicitly and keep a second result only if it lifts a hold.
func (r *solutionReport) retryBuildConsumers(ctx context.Context, s repairScenario, p repairPlan, consumers, holds []string) {
	if len(holds) == 0 || ctx.Err() != nil {
		return
	}
	s.targets = append(slices.Clone(s.targets), consumers...)
	before := len(r.Solutions)
	r.worldTrial(ctx, s, p, "Stay in installed slots and request "+strings.Join(consumers, ", "), solveOptions{existingSlots: true, Keep: holds})
	if len(r.Solutions) > before && len(r.Solutions[before].Holds) >= len(holds) {
		r.Solutions = r.Solutions[:before]
	}
}

func prependRepairs(ctx context.Context, s *repairScenario, p *repairPlan, targets []string) error {
	cfg := s.cfg
	cfg.Update, cfg.ExplicitReinstall, cfg.WorldSet = false, true, nil
	cfg.Deep = resolve.DefaultResolveConfig().Deep
	result, audit, err := checkedStage(ctx, s.nodes.ToResolveGraph(), targets, cfg)
	if err != nil {
		return err
	}
	s.nodes, err = projectRepair(s.nodes, audit)
	if err != nil {
		return err
	}
	s.pkgs = nil
	for _, node := range s.nodes {
		s.pkgs = append(s.pkgs, node.InstalledVersions...)
	}
	p.Stages = append(p.Stages, stageFor(targets, result, nil))
	p.Limits = append(p.Limits, "Repair dependencies first. Re-resolve after each stage. File damage is outside this world projection.")
	return nil
}

func (w worldSimulation) options(pkgs []vdb.Package) ([]string, []string, []string) {
	var consumers, pins, buildConsumers []string
	for _, v := range w.Rejected {
		if v.Kind == "unsatisfied-dependency" {
			for _, pkg := range pkgs {
				if pkg.CPV() == v.Package {
					consumers = append(consumers, pkg.CP()+":"+pkg.Slot)
				}
			}
			pins = append(pins, oldProviders(pkgs, v.Requirement)...)
		}
		if v.Kind == "unjustified-action" {
			for _, a := range w.Actions {
				if a.CPV != v.Package {
					continue
				}
				id, err := atom.Parse(a.CPV)
				if err != nil {
					continue
				}
				for _, b := range w.Bindings {
					for _, pkg := range pkgs {
						if b.Package == pkg.CPV() && pkg.CP() == id.CP() && pkg.Slot == a.Slot {
							buildConsumers = append(buildConsumers, pkg.CP()+":"+pkg.Slot)
							pins = append(pins, oldProviders(pkgs, b.Requirement)...)
						}
					}
				}
			}
		}
	}
	for _, conflict := range w.Conflicts {
		if conflict.Kind != "slot-conflict" {
			continue
		}
		for _, pkg := range pkgs {
			if pkg.CP() == conflict.Package && pkg.Slot == conflict.Slot {
				pins = append(pins, pkg.CPV())
			}
		}
	}
	slices.Sort(buildConsumers)
	consumers = append(consumers, buildConsumers...)
	slices.Sort(consumers)
	slices.Sort(pins)
	return slices.Compact(consumers), slices.Compact(pins), slices.Compact(buildConsumers)
}

func oldProviders(pkgs []vdb.Package, requirement string) []string {
	a, err := atom.ParsePackageAtom(requirement)
	if err != nil {
		return nil
	}
	var ids []string
	for _, pkg := range pkgs {
		if pkg.CP() == a.CP() && a.Slot == pkg.Slot && a.Subslot == atom.EffectiveSubslot(pkg.Slot, pkg.Subslot) {
			ids = append(ids, pkg.CPV())
		}
	}
	return ids
}

func (r *solutionReport) worldTrial(ctx context.Context, s repairScenario, p repairPlan, name string, scope solveOptions) {
	trial := func(o solveOptions) (*resolve.ResolveResult, error) {
		p.Attempts++
		result, _, err := checkedStage(ctx, o.restrict(s.nodes).ToResolveGraph(), s.targets, s.cfg)
		return result, err
	}
	result, err := trial(scope)
	if err != nil {
		if len(scope.Keep) > 0 {
			name += " (" + strings.Join(scope.Keep, ", ") + ")"
		}
		r.Rejected = append(r.Rejected, name+": "+err.Error())
		return
	}
	// Dependency closure can include upgrades unrelated to the conflict.
	// Try dropping holds within the effort budget, validating each less restrictive solution.
	if scope.existingSlots {
		for _, id := range scope.Keep[:min(len(scope.Keep), effortFor(ctx).budget.holdTrials())] {
			if ctx.Err() != nil {
				return
			}
			next := scope
			next.Keep = slices.DeleteFunc(slices.Clone(scope.Keep), func(x string) bool { return x == id })
			if candidate, err := trial(next); err == nil {
				result, scope = candidate, next
			}
		}
	}
	p.Verified = true
	p.Limits = append(slices.Clone(p.Limits), "Update alternatives are conditional previews. A normal update will not apply these constraints.")
	p.Stages = append(slices.Clone(p.Stages), stageFor(s.targets, result, nil))
	i := len(r.Solutions)
	r.add(name, p, s.pkgs)
	if i < len(r.Solutions) {
		r.Solutions[i].Holds = scope.Keep
		r.Solutions[i].ExistingSlots = scope.existingSlots
	}
}

// Find updates that directly request a new slot of an already installed
// package. Use exact dependency identities, never human-readable reasons.
func newSlotConsumers(actions []resolve.PkgAction, installed []vdb.Package) []string {
	slots := map[string]map[string]string{}
	for _, pkg := range installed {
		if slots[pkg.CP()] == nil {
			slots[pkg.CP()] = map[string]string{}
		}
		slots[pkg.CP()][pkg.Slot] = pkg.Version
	}
	newSlots := map[string]bool{}
	for _, a := range actions {
		if s := slots[a.Atom.CP()]; s != nil && s[a.Slot] == "" {
			newSlots[resolve.ActionIdentity(a)] = true
		}
	}
	var holds []string
	for _, a := range actions {
		old := slots[a.Atom.CP()][a.Slot]
		if old == "" || a.Atom.Version == nil || a.Atom.Version.Raw == old {
			continue
		}
		if slices.ContainsFunc(a.Prerequisites, func(id string) bool { return newSlots[id] }) {
			holds = append(holds, a.Atom.CP()+"-"+old)
		}
	}
	slices.Sort(holds)
	return slices.Compact(holds)
}
