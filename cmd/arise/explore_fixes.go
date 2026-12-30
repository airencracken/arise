package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"strings"

	"github.com/airencracken/arise/internal/resolve"
)

// Only run the extra solves on request. A UI choice is an immutable draft,
// never an installer command or an approval for the resulting transaction.
const maxFixTrials = 6

type fixReport struct {
	Target  string   `json:"target"`
	Problem string   `json:"problem,omitempty"`
	Checked int      `json:"checked"`
	Limited bool     `json:"limited"`
	Fixes   []useFix `json:"fixes"`
}

type useFix struct {
	Summary  string   `json:"summary"`
	Changes  []string `json:"changes"`
	UseArgs  []string `json:"use_args"`
	Builds   int      `json:"builds"`
	Warnings []string `json:"warnings,omitempty"`
	draft    useDraft
}

// Replay exactly the same slot-qualified inputs as explore --use. Never
// broaden a slot-specific repair to a package-wide policy change.
func fixEdits(groups [][]useChoice, detail resolve.ConflictDetail, a resolve.ConflictAlternative) useDraft {
	if (a.Kind != "package-use" && a.Kind != "requester-use") || !validPreviewRule(a) {
		return nil
	}
	scope := a.Package
	if a.Kind == "package-use" && detail.Slot != "" {
		scope += ":" + detail.Slot
	}
	edits := useDraft{}
	for _, raw := range a.UseChanges {
		flag := strings.TrimPrefix(raw, "-")
		match, err := draftChoice(groups, scope, flag, raw)
		if err != nil {
			return nil
		}
		if _, duplicate := edits[match.key]; duplicate {
			return nil
		}
		edits[match.key] = flag == raw
	}
	return edits
}

func fixDraft(groups [][]useChoice, original, changes useDraft) (useDraft, []string, bool) {
	d := maps.Clone(original)
	if d == nil {
		d = useDraft{}
	}
	for key, enabled := range changes {
		flag := key.flag
		if !enabled {
			flag = "-" + flag
		}
		if err := setDraftFlag(groups, "", d, key.atom+":"+flag); err != nil {
			return nil, nil, false
		}
	}
	if maps.Equal(d, original) {
		return nil, nil, false
	}
	args := []string{}
	for _, rule := range d.rules() {
		for _, flag := range rule.Flags {
			args = append(args, "--use="+rule.Atom+":"+flag)
		}
	}
	return d, args, true
}

// Only combine dependency requirements. REQUIRED_USE alternatives can be
// mutually exclusive, and contradictory assignments have no combined draft.
func combinedDependencyEdits(ctx context.Context, groups [][]useChoice, details []resolve.ConflictDetail, kind string) useDraft {
	combined := useDraft{}
	count := 0
	for _, detail := range details {
		if ctx.Err() != nil {
			return nil
		}
		if detail.Kind != "use-change" {
			continue
		}
		for _, a := range detail.Alternatives {
			if a.Kind != kind {
				continue
			}
			edits := fixEdits(groups, detail, a)
			if len(edits) == 0 {
				continue
			}
			count++
			for key, enabled := range edits {
				if prev, ok := combined[key]; ok && prev != enabled {
					return nil
				}
				combined[key] = enabled
			}
			break
		}
	}
	if count < 2 {
		return nil
	}
	return combined
}

func (s *exploreSession) checkFixes(ctx context.Context, groups [][]useChoice, current explorePlan, original useDraft) (fixReport, error) {
	return s.checkTargetFixes(ctx, groups, current, original, []string{s.target}, nil)
}

func conflictSummary(problem string) string {
	// The resolver can append a configuration hint to each diagnostic.
	// Present only the cause alongside independently checked alternatives.
	problems := strings.Split(problem, " | ")
	for i, problem := range problems {
		problems[i], _, _ = strings.Cut(problem, "\n")
	}
	return strings.Join(problems, " | ")
}

func (s *exploreSession) checkTargetFixes(ctx context.Context, groups [][]useChoice, current explorePlan, original useDraft, targets []string, blocked *[]blockedTrial) (fixReport, error) {
	out := fixReport{Target: s.target, Problem: conflictSummary(current.Problem), Fixes: []useFix{}}
	seen := map[string]bool{}
	try := func(summary string, changes useDraft) {
		d, args, ok := fixDraft(groups, original, changes)
		// A resolver suggestion may already match the configured value.
		// Report the actual difference, including reversions of draft edits.
		for key := range changes {
			before, wasEdited := original[key]
			after, nowEdited := d[key]
			if wasEdited == nowEdited && before == after {
				delete(changes, key)
			}
		}
		key := strings.Join(args, " ")
		if !ok || len(changes) == 0 || seen[key] || ctx.Err() != nil {
			return
		}
		if out.Checked >= maxFixTrials {
			out.Limited = true
			return
		}
		seen[key] = true
		out.Checked++
		p := s.solveTargets(ctx, targets, d)
		if blocked != nil && !p.Verified && len(p.conflicts) > 0 {
			*blocked = append(*blocked, compareBlockers(out.Problem, conflictSummary(p.Problem), changes))
		}
		if !p.Verified || p.deferred || p.Removals != 0 || len(previewDowngrades(p.choices)) != 0 {
			return
		}
		out.Fixes = append(out.Fixes, useFix{Summary: summary, Changes: changes.lines(), UseArgs: args, Builds: p.Builds, Warnings: p.Warnings, draft: d})
	}
	if combined := combinedDependencyEdits(ctx, groups, current.conflicts, "package-use"); len(combined) > 0 {
		try("Satisfy dependency flags together", combined)
	}
	if combined := combinedDependencyEdits(ctx, groups, current.conflicts, "requester-use"); len(combined) > 0 {
		try("Disable the requesting features together", combined)
	}
	for _, detail := range current.conflicts {
		for _, a := range detail.Alternatives {
			if out.Limited || ctx.Err() != nil {
				return out, ctx.Err()
			}
			if edits := fixEdits(groups, detail, a); len(edits) > 0 {
				try(a.Summary, edits)
			}
		}
	}
	return out, ctx.Err()
}

func (r fixReport) status() string {
	if r.Problem == "" {
		return "The preview is already verified."
	}
	noun := "fixes"
	if len(r.Fixes) == 1 {
		noun = "fix"
	}
	status := fmt.Sprintf("%d verified USE %s from %s", len(r.Fixes), noun, reportCount(r.Checked, "trial"))
	if r.Limited {
		status += " (search limit reached)"
	}
	return status
}

func (r fixReport) write(w io.Writer, machine bool) error {
	if machine {
		return json.NewEncoder(w).Encode(r)
	}
	var b strings.Builder
	if r.Problem != "" {
		fmt.Fprintln(&b, "Blocked", reportText(r.Problem))
	}
	fmt.Fprintln(&b, r.status())
	for i, fix := range r.Fixes {
		fmt.Fprintf(&b, "\n%d. %s · %s\n", i+1, reportText(fix.Summary), reportCount(fix.Builds, "build"))
		for _, line := range fix.Changes {
			fmt.Fprintln(&b, "   USE", reportText(line))
		}
		for _, warning := range fix.Warnings {
			fmt.Fprintln(&b, "   Warning", reportText(warning))
		}
		args := append([]string{"arise", "explore", r.Target, "--plain"}, fix.UseArgs...)
		fmt.Fprintln(&b, "  ", reportText(strings.Join(args, " ")))
	}
	_, err := io.WriteString(w, b.String())
	return err
}
