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
	Target        string            `json:"target"`
	Problem       string            `json:"problem,omitempty"`
	Checked       int               `json:"checked"`
	Limited       bool              `json:"limited"`
	Fixes         []useFix          `json:"fixes"`
	KeywordRepair *repairSuggestion `json:"keyword_repair,omitempty"`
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
	return d, d.args(), true
}

func (d useDraft) args() []string {
	args := []string{}
	for _, rule := range d.rules() {
		for _, flag := range rule.Flags {
			args = append(args, "--use="+rule.Atom+":"+flag)
		}
	}
	return args
}

// A dependency may be satisfied at the provider or avoided at the
// requester. REQUIRED_USE alternatives stay separate from this search.
type dependencyEdit struct {
	provider, requester useDraft
}

func dependencyChoices(ctx context.Context, groups [][]useChoice, details []resolve.ConflictDetail) []dependencyEdit {
	var choices []dependencyEdit
	for _, detail := range details {
		if ctx.Err() != nil {
			return nil
		}
		if detail.Kind != "use-change" {
			continue
		}
		var pair dependencyEdit
		for _, a := range detail.Alternatives {
			switch {
			case a.Kind == "package-use" && pair.provider == nil:
				pair.provider = fixEdits(groups, detail, a)
			case a.Kind == "requester-use" && pair.requester == nil:
				pair.requester = fixEdits(groups, detail, a)
			}
		}
		if pair.provider != nil || pair.requester != nil {
			choices = append(choices, pair)
		}
	}
	return choices
}

// Split the ordered conflicts at a series of boundaries in both directions.
// Endpoints give the two uniform strategies. A one-sided choice always uses
// its available edit. Never let an assignment overwrite a contradictory one.
func combinedDependencyEdits(choices []dependencyEdit, split int, providerFirst bool) useDraft {
	combined := useDraft{}
	for i, pair := range choices {
		edit := pair.provider
		preferProvider := (i < split) == providerFirst
		if edit == nil || !preferProvider && pair.requester != nil {
			edit = pair.requester
		}
		for key, enabled := range edit {
			if prev, ok := combined[key]; ok && prev != enabled {
				return nil
			}
			combined[key] = enabled
		}
	}
	return combined
}

func (s *exploreSession) checkFixes(ctx context.Context, groups [][]useChoice, current explorePlan, original useDraft) (fixReport, error) {
	targets := []string{s.target}
	out, err := s.checkTargetFixes(ctx, groups, current, original, targets, nil)
	if err != nil || len(out.Fixes) != 0 || len(current.conflicts) == 0 || out.Checked >= maxFixTrials {
		return out, err
	}
	cfg := s.withDraft(original)
	if !previewSupported(cfg) {
		return out, nil
	}
	// Keep keyword advice separate from editable USE drafts. Replay the
	// current draft under the same session lock as an ordinary preview.
	s.mu.Lock()
	defer s.mu.Unlock()
	if *resolverTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, *resolverTimeout)
		defer cancel()
	}
	left := maxFixTrials - out.Checked
	search := suggestionSearch{ctx: ctx, g: s.graph, targets: targets, cfg: cfg, left: left}
	search.exceptions(&resolve.ResolveResult{ConflictDetails: current.conflicts}, cfg, nil, true)
	if err := ctx.Err(); err != nil {
		return out, err
	}
	out.Checked += left - search.left
	if search.solved() {
		out.KeywordRepair = &search.found[len(search.found)-1]
	}
	return out, nil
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
	if choices := dependencyChoices(ctx, groups, current.conflicts); len(choices) >= 2 {
		try("Prefer dependency flags", combinedDependencyEdits(choices, len(choices), true))
		try("Prefer changing requesting features", combinedDependencyEdits(choices, len(choices), false))
		// Preserve room for diagnostics when either strategy already worked.
		if len(out.Fixes) == 0 {
			splits := 0
			for i := 1; i < len(choices) && !out.Limited && ctx.Err() == nil; i++ {
				if prev := choices[i-1]; prev.provider == nil || prev.requester == nil {
					continue
				}
				splits++
				if splits > maxFixTrials {
					out.Limited = true
					break
				}
				for _, providerFirst := range []bool{true, false} {
					try("Mix dependency and requester flags", combinedDependencyEdits(choices, i, providerFirst))
				}
			}
		}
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
	if r.KeywordRepair != nil {
		return "Verified testing keyword preview for the current draft."
	}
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
	if r.KeywordRepair != nil {
		fmt.Fprintln(&b, r.keywordReview())
	}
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

func (r fixReport) keywordReview() string {
	var b strings.Builder
	writeKeywordReview(&b, *r.KeywordRepair, false)
	writeRepairImpact(&b, *r.KeywordRepair)
	return b.String()
}
