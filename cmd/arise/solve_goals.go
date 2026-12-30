package main

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/planadapter"
	"github.com/airencracken/arise/internal/planvalidate"
)

func (o solveOptions) goals() bool { return o.Fast || len(o.Avoid)+len(o.KeepUse) > 0 }
func validGoalScope(scope string) bool {
	a, err := atom.ParsePackageAtom(scope)
	return err == nil && a.Category != "" && (scope == a.CP() || a.Slot != "" && scope == a.CP()+":"+a.Slot)
}
func parseFeature(raw string) (useEdit, bool, error) {
	i := strings.LastIndexByte(raw, ':')
	if i > 0 && validGoalScope(raw[:i]) {
		flag := raw[i+1:]
		if name := strings.TrimPrefix(flag, "-"); depstring.ValidUseName(name) {
			return useEdit{raw[:i], name}, name == flag, nil
		}
	}
	return useEdit{}, false, fmt.Errorf("--keep-use expects category/package[:slot]:[-]flag, got %q", raw)
}
func (o solveOptions) avoids(cp, slot string) bool {
	return slices.Contains(o.Avoid, cp) || slices.Contains(o.Avoid, cp+":"+slot)
}

// A policy line alone cannot prove that a flag survived a changed graph.
// Check every matching slot in the independently projected final inventory.
func checkFeatures(state []planvalidate.Package, required useDraft) error {
	for key, on := range required {
		found := false
		for _, p := range state {
			cat, name, _, _ := atom.SplitCPV(p.CPV)
			cp := cat + "/" + name
			if key.atom != cp && key.atom != cp+":"+p.Slot {
				continue
			}
			found = true
			if _, declared := p.IUse[key.flag]; !declared || p.Use[key.flag] != on {
				return fmt.Errorf("%s does not satisfy requested USE setting for %s", p.CPV, key.flag)
			}
		}
		if !found {
			return fmt.Errorf("%s is absent from the projected system", key.atom)
		}
	}
	return nil
}

func goalFeatures(groups [][]useChoice, raw []string) (useDraft, useDraft, error) {
	want, changes := useDraft{}, useDraft{}
	for _, v := range raw {
		key, on, err := parseFeature(v)
		if err != nil {
			return nil, nil, err
		}
		if prev, ok := want[key]; ok && prev != on {
			return nil, nil, fmt.Errorf("contradictory USE goals for %s", v)
		}
		want[key] = on
		for _, group := range groups {
			for _, c := range group {
				cp, _, _ := strings.Cut(c.key.atom, ":")
				if c.key.flag != key.flag || key.atom != cp && key.atom != c.key.atom || c.on == on {
					continue
				}
				if c.lock != "" {
					return nil, nil, fmt.Errorf("%s is %s by the profile", v, c.lock)
				}
				changes[c.key] = on
			}
		}
	}
	return want, changes, nil
}

const goalBudget = 12

// Try edits at recorded conditional edges of scheduled builds. Do not
// discard a repository candidate to make a requested update disappear.
func (o solveOptions) trials(p explorePlan, state []planvalidate.Package, groups [][]useChoice, base useDraft) ([]useDraft, error) {
	edges, err := o.goalEdges(p, state)
	if err != nil {
		return nil, err
	}
	slots := installedSlots(state)
	var trials []useDraft
	together := maps.Clone(base)
	seen := map[string]bool{}
	add := func(d useDraft) {
		id := strings.Join(d.lines(), "\n")
		if !seen[id] && !maps.Equal(d, base) && len(trials) < goalBudget {
			seen[id] = true
			trials = append(trials, d)
		}
	}
	for _, e := range edges {
		for _, guard := range e.Guards {
			key, on := guardEdit(e, slots, guard)
			if _, fixed := base[key]; fixed {
				continue
			}
			d := maps.Clone(base)
			d[key] = on
			if validateDraft(groups, d) != nil {
				continue
			}
			together[key] = on
			if len(trials) < goalBudget-1 {
				add(d)
			}
		}
	}
	if len(together)-len(base) <= goalBudget {
		add(together)
	}
	return trials, nil
}

func (r *solutionReport) searchGoals(ctx context.Context, s repairScenario) error {
	s.cfg.NewUse = true
	s.cfg.Deep = s.cfg.Update
	session := &exploreSession{target: s.targets[0], graph: s.nodes.ToResolveGraph(), cfg: s.cfg, estimates: loadMergeEstimates(*emergeLog)}
	p := session.solveTargets(ctx, s.targets, nil)
	groups := exploreChoices(p, "")
	want, edits, err := goalFeatures(groups, r.Options.KeepUse)
	if err != nil {
		return err
	}
	if len(edits) > 0 {
		p = session.solveTargets(ctx, s.targets, edits)
	}
	initial := planadapter.InstalledState(s.pkgs)
	check := func(name string, plan explorePlan, d useDraft) []planvalidate.Package {
		reject := func(reason string) {
			r.Rejected = append(r.Rejected, strings.TrimSpace(name+" "+strings.Join(d.lines(), ", "))+": "+reason)
		}
		if !plan.Verified {
			reject(plan.Problem)
			return nil
		}
		if plan.deferred || plan.Removals != 0 || len(previewDowngrades(plan.choices)) > 0 {
			reject("requires deferred upgrades, removals, or downgrades")
			return nil
		}
		projected := planvalidate.ApplyPlan(initial, plan.plan)
		if len(projected.Violations) > 0 {
			reject(projected.Violations[0].Message)
			return nil
		}
		state := projected.State.Packages
		for _, id := range r.Options.Keep {
			if !slices.ContainsFunc(state, func(pkg planvalidate.Package) bool { return pkg.CPV == id }) {
				reject("would replace pinned " + id)
				return state
			}
		}
		for _, a := range plan.choices {
			if r.Options.avoids(a.Atom.CP(), a.Slot) {
				reject("would build " + a.Atom.CPV())
				return state
			}
		}
		for _, required := range []useDraft{want, d} {
			if err := checkFeatures(state, required); err != nil {
				reject(err.Error())
				return state
			}
		}
		candidate := s.baseline
		candidate.Verified = true
		candidate.Changes = d.lines()
		candidate.Stages = []rescueStage{{Targets: s.targets, Actions: plan.Actions, Warnings: plan.Warnings}}
		before := len(r.Solutions)
		r.add(name, candidate, s.pkgs)
		if len(r.Solutions) > before {
			f := forecastBuilds(plan.Actions, plan.costs, *jobsVal)
			r.Solutions[before].Forecast = &f
		}
		return state
	}
	state := check("Requested goals", p, edits)
	if state == nil {
		return ctx.Err()
	}
	trials, err := r.Options.trials(p, state, exploreChoices(p, ""), edits)
	if err != nil {
		return err
	}
	for _, d := range trials {
		if err := ctx.Err(); err != nil {
			return err
		}
		check("Change conditional dependencies", session.solveTargets(ctx, s.targets, d), d)
	}
	return ctx.Err()
}

// Walk from the avoided build back through intermediate dependencies.
// One visit per package bounds traversal even for shared, cyclic subgraphs.
func (o solveOptions) goalEdges(p explorePlan, state []planvalidate.Package) ([]planvalidate.Edge, error) {
	var builds, queue []string
	for _, a := range p.choices {
		id := a.Atom.CPV()
		builds = append(builds, id)
		if o.avoids(a.Atom.CP(), a.Slot) {
			queue = append(queue, id)
		}
	}
	if len(o.Avoid) == 0 && o.Fast {
		queue = builds
	}
	if len(queue) == 0 {
		return nil, nil
	}
	refs, err := planvalidate.ExplainInstalled(state, nil, nil, builds)
	if err != nil {
		return nil, err
	}
	in := map[string][]planvalidate.Edge{}
	for _, x := range refs {
		in[x.CPV] = slices.Concat(x.Runtime, x.Build)
	}
	var edges []planvalidate.Edge
	for i := 0; i < len(queue); i++ {
		for _, e := range in[queue[i]] {
			if len(e.Guards) > 0 {
				edges = append(edges, e)
			}
			queue = append(queue, e.From)
		}
		delete(in, queue[i])
	}
	return edges, nil
}
