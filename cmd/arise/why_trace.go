package main

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/planvalidate"
)

func tracePath(path []planvalidate.Edge) string {
	var lines []string
	for _, e := range path {
		lines = append(lines, reportText(e.From+" → "+e.To)+"   "+edgeLabel(e))
	}
	return strings.Join(lines, "\n")
}

type releaseTrial struct {
	CPV      string   `json:"cpv"`
	Use      []string `json:"package_use,omitempty"`
	Targets  []string `json:"targets,omitempty"`
	Verified bool     `json:"verified"`
	Builds   int      `json:"builds,omitempty"`
	Note     string   `json:"note"`
	Warnings []string `json:"warnings,omitempty"`
}

func (r releaseTrial) text() string {
	lines := []string{r.CPV + "   " + r.Note}
	if r.Verified {
		lines = append(lines, "Rebuild preview   "+reportCount(r.Builds, "build"), "package.use", strings.Join(r.Use, "\n"), "Rebuild "+strings.Join(r.Targets, " "), "Recheck with arise --pretend depclean '="+r.CPV+"' before considering removal.")
	}
	return strings.Join(append(lines, r.Warnings...), "\n")
}

func guardEdit(e planvalidate.Edge, slots map[string]string, guard string) (useEdit, bool) {
	cat, pkg, _, _ := atom.SplitCPV(e.From)
	return useEdit{cat + "/" + pkg + ":" + slots[e.From], strings.TrimPrefix(guard, "!")}, strings.HasPrefix(guard, "!")
}

// Test the consumer rebuild, never authorize removal. Its eventual ELF
// records cannot be known until the payload has actually been built.
func releasePreview(ctx context.Context, x planvalidate.Explanation, state []planvalidate.Package) (releaseTrial, error) {
	out := releaseTrial{CPV: x.CPV}
	if len(x.Roots) > 0 {
		out.Note = "Selected directly. Review the selection first."
		return out, nil
	}
	slots := installedSlots(state)
	edits := useDraft{}
	targets := map[string]bool{}
	for _, e := range slices.Concat(x.Runtime, x.Build) {
		if len(e.Guards) == 0 {
			continue
		}
		key, on := guardEdit(e, slots, e.Guards[len(e.Guards)-1])
		if old, ok := edits[key]; ok && old != on {
			out.Note = "Consumers require opposing USE edits."
			return out, nil
		}
		edits[key] = on
		targets[key.atom] = true
	}
	if len(edits) == 0 {
		out.Note = "No conditional consumer to change. Check recorded users and targeted depclean."
		return out, nil
	}
	out.Targets = slices.Sorted(maps.Keys(targets))
	s, err := openExplorer(out.Targets[0])
	if err != nil {
		return out, err
	}
	s.cfg.CompleteGraph = true
	base := s.solveTargets(ctx, out.Targets, nil)
	if err := validateDraft(exploreChoices(base, ""), edits); err != nil {
		out.Note = err.Error()
		return out, ctx.Err()
	}
	p := s.solveTargets(ctx, out.Targets, edits)
	if !p.Verified || p.deferred || p.Removals != 0 || len(previewDowngrades(p.choices)) > 0 {
		out.Note = "No verified rebuild without removals, downgrades, or deferred updates. " + conflictSummary(p.Problem)
		return out, ctx.Err()
	}
	applied := planvalidate.ApplyPlan(state, p.plan)
	if len(applied.Violations) != 0 {
		return out, fmt.Errorf("cannot project rebuild: %s", applied.Violations[0].Message)
	}
	if err := checkFeatures(applied.State.Packages, edits); err != nil {
		out.Note = err.Error()
		return out, nil
	}
	after, err := planvalidate.ExplainInstalled(applied.State.Packages, nil, nil, []string{x.CPV})
	if err != nil {
		return out, err
	}
	if len(after[0].Runtime)+len(after[0].Build) > 0 {
		out.Note = "Other declared requirements remain after changing the conditional consumers."
		return out, nil
	}
	out.Verified, out.Builds, out.Use, out.Warnings = true, p.Builds, edits.lines(), p.Warnings
	out.Note = "Verified rebuild clears declared references. Check actual ELF users and cleanup protections after rebuilding."
	return out, ctx.Err()
}

func printTrace(t *planvalidate.Trace) {
	n := len(t.Routes)
	if !*verbose {
		n = min(n, 4)
	}
	for _, path := range t.Routes[:n] {
		fmt.Println("  Selection route\n" + tracePath(path))
	}
	if n < len(t.Routes) {
		fmt.Printf("  %d more selection routes. Use --verbose for all routes.\n", len(t.Routes)-n)
	}
	for _, e := range t.Needs {
		fmt.Println("  Needs", e.To, edgeLabel(e))
	}
	if len(t.Cycles) > 0 {
		fmt.Println("  Cycle through", strings.Join(t.Cycles, ", "))
	}
}

func installedSlots(state []planvalidate.Package) map[string]string {
	slots := map[string]string{}
	for _, pkg := range state {
		slots[pkg.CPV] = pkg.Slot
	}
	return slots
}
