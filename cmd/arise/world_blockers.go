package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/resolve"
)

// Show dependency exposure if execution stops between an unmerge and
// the requester's commit, including removals needed before compilation.
type blockerTransition struct {
	BeforeBuild bool                     `json:"before_build,omitempty"`
	FollowUp    *virtualUpdate           `json:"earlier_virtual_update,omitempty"`
	Step        int                      `json:"install_step"`
	Requester   string                   `json:"requester"`
	Removed     string                   `json:"removed"`
	Gap         []planvalidate.Violation `json:"new_during_removal,omitempty"`
	Remaining   []planvalidate.Violation `json:"still_broken_after_merge,omitempty"`
}

func blockerSchedule(result *resolve.ResolveResult, plan planvalidate.Plan) (map[int][]planvalidate.Action, error) {
	if len(plan.Actions) != len(result.Install)+len(result.Uninstall) {
		return nil, fmt.Errorf("blocker rehearsal requires a complete plan")
	}
	first := map[string]int{}
	for i, a := range result.Install {
		step := plan.Actions[i]
		if a.Atom == nil || step.Kind != planvalidate.ActionInstall || step.ID != resolve.ActionIdentity(a) {
			return nil, fmt.Errorf("unmatched install at step %d", i+1)
		}
		if a.Domain == "" || a.Domain == resolve.DomainROOT {
			if _, seen := first[a.Atom.CP()]; !seen {
				first[a.Atom.CP()] = i
			}
		}
	}
	schedule := map[int][]planvalidate.Action{}
	for i, a := range result.Uninstall {
		step := plan.Actions[len(result.Install)+i]
		if a.Atom == nil || a.Domain != "" && a.Domain != resolve.DomainROOT || step.Kind != planvalidate.ActionRemove || step.ID != resolve.ActionIdentity(a) || len(a.RemovalBefore) == 0 {
			return nil, fmt.Errorf("unmatched blocker removal at position %d", i+1)
		}
		at := len(result.Install)
		for _, cp := range a.RemovalBefore {
			index, ok := first[cp]
			if !ok {
				return nil, fmt.Errorf("missing requester %s for %s", cp, step.Package.CPV)
			}
			at = min(at, index)
		}
		schedule[at] = append(schedule[at], step)
	}
	return schedule, nil
}

func projectSteps(state []planvalidate.Package, steps []planvalidate.Action) ([]planvalidate.Package, error) {
	if len(steps) == 0 {
		return state, nil
	}
	projected := planvalidate.ApplyPlan(state, planvalidate.Plan{Schema: planvalidate.SchemaVersion, Actions: steps})
	if len(projected.Violations) > 0 {
		v := projected.Violations[0]
		return nil, fmt.Errorf("%s: %s", v.Package, v.Message)
	}
	return projected.State.Packages, nil
}

// Validate each install segment with the previous replacement already
// committed. A later build must never rely on a removed provider. Keep
// inspecting hypothetical transitions even after the first build failure.
func rehearseBlockers(audit *independentPlanAudit, result *resolve.ResolveResult) ([]blockerTransition, error) {
	schedule, err := blockerSchedule(result, audit.plan)
	if err != nil {
		return nil, err
	}
	fixture := audit.fixture
	steps := audit.plan.Actions[:len(result.Install)]
	var transitions []blockerTransition
	var orderErr error
	start := 0
	for i, step := range steps {
		if len(schedule[i]) == 0 {
			continue
		}
		if orderErr == nil {
			orderErr = planvalidate.ValidateRepairOrder(fixture, planvalidate.Plan{Actions: steps[start:i]})
		}
		state, err := projectSteps(fixture.Installed, steps[start:i])
		if err != nil {
			return nil, err
		}
		var early, late []planvalidate.Action
		for _, removal := range schedule[i] {
			if slices.Contains(result.Install[i].BeforeBuildRemovals, removal.ID) {
				early = append(early, removal)
			} else {
				late = append(late, removal)
			}
		}
		if orderErr == nil {
			orderErr = validateBlockerPhases(fixture, state, step, early, late)
		}
		var group []blockerTransition
		fixture.Installed, group, err = projectReplacement(state, i+1, step, append(early, late...))
		if err != nil {
			return nil, err
		}
		for j := range early {
			group[j].BeforeBuild = true
		}
		checkVirtualUpdates(fixture, steps, result, i, group)
		transitions = append(transitions, group...)
		start = i + 1
	}
	if orderErr == nil {
		orderErr = planvalidate.ValidateRepairOrder(fixture, planvalidate.Plan{Actions: steps[start:]})
	}
	return transitions, orderErr
}

func validateBlockerPhases(f planvalidate.Fixture, state []planvalidate.Package, step planvalidate.Action, early, late []planvalidate.Action) error {
	deps := step.Package.Dependencies
	for _, phase := range []struct {
		remove  []planvalidate.Action
		classes []string
	}{
		{early, []string{"DEPEND", "BDEPEND"}},
		{late, []string{"IDEPEND"}},
	} {
		next, err := projectSteps(state, phase.remove)
		if err != nil {
			return err
		}
		state, f.Installed = next, next
		step.Package.Dependencies = map[string]string{}
		for _, class := range phase.classes {
			step.Package.Dependencies[class] = deps[class]
		}
		if err := planvalidate.ValidateRepairOrder(f, planvalidate.Plan{Actions: []planvalidate.Action{step}}); err != nil {
			return err
		}
	}
	return nil
}

func projectReplacement(state []planvalidate.Package, index int, step planvalidate.Action, removals []planvalidate.Action) ([]planvalidate.Package, []blockerTransition, error) {
	before := planvalidate.InstalledFindings(state)
	var group []blockerTransition
	for _, remove := range removals {
		next, err := projectSteps(state, []planvalidate.Action{remove})
		if err != nil {
			return nil, nil, err
		}
		after := planvalidate.InstalledFindings(next)
		group = append(group, blockerTransition{Step: index, Requester: step.Package.CPV, Removed: remove.Package.CPV, Gap: additionalIssues(before, after)})
		state, before = next, after
	}
	merged, err := projectSteps(state, []planvalidate.Action{step})
	if err != nil {
		return nil, nil, err
	}
	after := planvalidate.InstalledFindings(merged)
	for i, t := range group {
		for _, issue := range t.Gap {
			if slices.Contains(after, issue) {
				group[i].Remaining = append(group[i].Remaining, issue)
			}
		}
	}
	return merged, group, nil
}

type virtualUpdate struct {
	Package string `json:"package"`
	From    int    `json:"from_step"`
	To      int    `json:"trial_step"`
}

// Try the already selected virtual updates, in order, immediately after
// the replacement. Keep this local counterfactual out of the main replay.
// Never advance a package that could itself trigger another removal.
func checkVirtualUpdates(f planvalidate.Fixture, steps []planvalidate.Action, result *resolve.ResolveResult, at int, group []blockerTransition) {
	owners := map[string]int{}
	for i, t := range group {
		for _, v := range t.Remaining {
			if strings.HasPrefix(v.Package, "virtual/") {
				owners[v.Package] = i
			}
		}
	}
	if len(owners) == 0 {
		return
	}
	ready := map[string]bool{}
	for _, step := range steps[:at+1] {
		ready[step.ID] = true
	}
	before := planvalidate.InstalledFindings(f.Installed)
	trial := at + 2
	for i := at + 1; i < len(steps); i++ {
		step := steps[i]
		owner, ok := owners[step.Replaces]
		if !ok || group[owner].FollowUp != nil || i+1 <= trial || slices.ContainsFunc(step.Prerequisites, func(id string) bool { return !ready[id] }) {
			continue
		}
		if slices.ContainsFunc(result.Uninstall, func(a resolve.PkgAction) bool {
			return slices.Contains(a.RemovalBefore, result.Install[i].Atom.CP())
		}) {
			continue
		}
		one := []planvalidate.Action{step}
		if planvalidate.ValidateRepairOrder(f, planvalidate.Plan{Actions: one}) != nil {
			continue
		}
		next, err := projectSteps(f.Installed, one)
		if err != nil {
			continue
		}
		after := planvalidate.InstalledFindings(next)
		if len(after) >= len(before) || len(additionalIssues(before, after)) != 0 {
			continue
		}
		group[owner].FollowUp = &virtualUpdate{Package: step.Package.CPV, From: i + 1, To: trial}
		f.Installed, before, ready[step.ID] = next, after, true
		trial++
	}
}

func printTransitions(transitions []blockerTransition) {
	if len(transitions) == 0 {
		return
	}
	fmt.Println("\nBlocker rehearsal in listed order. Do not remove packages by hand.")
	for _, t := range transitions {
		when := "merge"
		if t.BeforeBuild {
			when = "build"
		}
		fmt.Printf("  Step %d  %s would replace blocker %s before %s\n", t.Step, reportText(t.Requester), reportText(t.Removed), when)
		fmt.Printf("    New runtime findings during removal  %d, still present after merge  %d\n", len(t.Gap), len(t.Remaining))
		if u := t.FollowUp; u != nil {
			fmt.Printf("    Local trial  %s at step %d instead of %d clears a dependency gap\n", reportText(u.Package), u.To, u.From)
		}
		for _, v := range t.Gap {
			if *verbose || slices.Contains(t.Remaining, v) {
				fmt.Printf("    %s  %s  %s\n", reportText(v.Package), reportText(v.DependencyClass), reportText(v.Requirement))
			}
		}
	}
	fmt.Println("  Local trials assume earlier steps succeed. Later builds, files, services and parallel execution remain unverified.")
}
