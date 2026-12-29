package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/plancompare"
	"github.com/airencracken/arise/internal/planvalidate"
)

type skippedUpdate struct {
	Slot         string   `json:"slot"`
	Reason       string   `json:"reason"`
	Requirements []string `json:"requirements,omitempty"`
}

var skipSlot = regexp.MustCompile(`^[A-Za-z0-9+._-]+/[A-Za-z0-9+._-]+:[A-Za-z0-9+._-]+$`)
var skipConsumer = regexp.MustCompile(`^([~<>=A-Za-z0-9+._:/\[\],!?*-]+) required by \(([A-Za-z0-9+._/-]+):`)

// Preserve only package evidence, never arbitrary stderr or USE dumps.
func skippedUpdates(output string) []skippedUpdate {
	var rows []skippedUpdate
	reason := ""
	current := -1
	for line := range strings.SplitSeq(output, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case strings.Contains(line, "skipped due to a dependency conflict"):
			reason, current = "dependency conflict", -1
		case strings.Contains(line, "skipped due to unsatisfied dependencies"):
			reason, current = "unsatisfied dependencies after backtracking (no individual cause reported)", -1
		case strings.HasPrefix(line, "WARNING:") || strings.HasPrefix(line, "!!!") && !strings.Contains(line, "triggered by backtracking"):
			reason, current = "", -1
		case reason != "" && len(line) < 512 && skipSlot.MatchString(line):
			rows = append(rows, skippedUpdate{Slot: line, Reason: reason})
			current = len(rows) - 1
		case current >= 0 && len(rows[current].Requirements) < 8:
			if m := skipConsumer.FindStringSubmatch(line); m != nil && len(m[0]) < 512 {
				rows[current].Requirements = append(rows[current].Requirements, m[2]+" requires "+m[1])
			}
		}
		if len(rows) >= plancompare.MaxActionDiagnostics {
			break
		}
	}
	return rows
}

// Partial actions have diagnostic value even when they cannot be applied
// as a final state (including two versions competing for one slot).
func missingActions(in comparisonInputs) []string {
	present := map[string]bool{}
	for _, a := range in.Portage {
		present[a.CPV()+":"+a.Slot] = true
	}
	var out []string
	for _, a := range in.Arise {
		key := a.CPV() + ":" + a.Slot
		if !present[key] {
			out = append(out, key)
		}
	}
	slices.Sort(out)
	return out
}

func (r report) printSkips() {
	for _, s := range r.Skipped {
		fmt.Printf("  Portage skipped %s (%s)\n", s.Slot, s.Reason)
		for _, req := range s.Requirements {
			fmt.Println("    " + req)
		}
	}
	if len(r.Missing) > 0 {
		fmt.Printf("Absent from the partial Portage action list (%d). No final-state comparison is possible.\n", len(r.Missing))
		for _, id := range r.Missing {
			fmt.Println("  " + id)
			for _, need := range r.Lost[id] {
				fmt.Printf("    Installed consumer would lose %s if only skipped providers changed.\n", need)
			}
		}
	}
}

// A counterfactual, independent of Portage's explanation. Replace only
// providers that Portage explicitly skipped. Record additional breakage for
// old consumers Arise would update or rebuild in the same transaction.
func skippedProviderImpact(installed []planvalidate.Package, plan planvalidate.Plan, skipped []skippedUpdate) map[string][]string {
	if len(skipped) == 0 {
		return nil
	}
	replacement := map[string]planvalidate.Package{}
	consumers := map[string]string{}
	for _, a := range plan.Actions {
		if a.Replaces == "" {
			continue
		}
		id, err := atom.Parse(a.Package.CPV)
		if err != nil {
			continue
		}
		slot := id.CP() + ":" + a.Package.Slot
		if slices.ContainsFunc(skipped, func(s skippedUpdate) bool { return s.Slot == slot }) {
			replacement[a.Replaces] = a.Package
		} else {
			consumers[a.Replaces] = a.Package.CPV + ":" + a.Package.Slot
		}
	}
	if len(replacement) == 0 {
		return nil
	}
	after := slices.Clone(installed)
	for i, p := range after {
		if next, ok := replacement[p.CPV]; ok {
			after[i] = next
		}
	}
	before := planvalidate.InstalledFindings(installed)
	lost := map[string][]string{}
	for _, v := range planvalidate.InstalledFindings(after) {
		key := consumers[v.Package]
		if key != "" && v.Kind == "unsatisfied-dependency" && !slices.Contains(before, v) {
			lost[key] = append(lost[key], v.Requirement)
		}
	}
	return lost
}
