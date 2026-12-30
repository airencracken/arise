package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
)

// Search the install stage only. Staged removals always get their own review
// after installation, and cannot be used to make a USE trial succeed.
type pendingFixes struct {
	Targets []string        `json:"targets"`
	Later   []string        `json:"later,omitempty"`
	Problem string          `json:"problem,omitempty"`
	Checked int             `json:"checked"`
	Limited bool            `json:"limited"`
	Fixes   []pendingOption `json:"fixes"`
	Blocked []blockedTrial  `json:"blocked,omitempty"`
}

type pendingOption struct {
	Summary  string        `json:"summary"`
	Changes  []string      `json:"changes"`
	Builds   int           `json:"builds"`
	Warnings []string      `json:"warnings,omitempty"`
	Draft    draftDocument `json:"draft"`
}

type blockedTrial struct {
	Changes    []string `json:"changes"`
	Cleared    []string `json:"cleared,omitempty"`
	Remaining  []string `json:"remaining,omitempty"`
	Introduced []string `json:"introduced,omitempty"`
}

func compareBlockers(before, after string, changes useDraft) blockedTrial {
	t := blockedTrial{Changes: changes.lines()}
	old, next := strings.Split(before, " | "), strings.Split(after, " | ")
	for _, s := range old {
		if slices.Contains(next, s) {
			t.Remaining = append(t.Remaining, s)
		} else {
			t.Cleared = append(t.Cleared, s)
		}
	}
	for _, s := range next {
		if !slices.Contains(old, s) {
			t.Introduced = append(t.Introduced, s)
		}
	}
	return t
}

func searchPending(ctx context.Context, set pendingSet) (pendingFixes, error) {
	var r pendingReview
	if err := r.collect(set); err != nil {
		return pendingFixes{}, err
	}
	if r.stage == "uninstall" {
		return pendingFixes{}, fmt.Errorf("USE fixes need an install or world update request")
	}
	s, err := r.explorer()
	if err != nil {
		return pendingFixes{}, err
	}
	return r.searchFixes(ctx, s, set)
}

func (r *pendingReview) explorer() (*exploreSession, error) {
	target := r.targets[0]
	if i := slices.IndexFunc(r.targets, setName.MatchString); i >= 0 {
		target = r.targets[i]
	}
	s, err := openExplorer(target)
	if err != nil {
		return nil, err
	}
	s.cfg.CompleteGraph = true
	return s, nil
}

func (r *pendingReview) searchFixes(ctx context.Context, s *exploreSession, set pendingSet) (pendingFixes, error) {
	out := pendingFixes{Targets: r.targets, Later: r.later, Fixes: []pendingOption{}}
	base := s.solveTargets(ctx, r.targets, nil)
	if err := ctx.Err(); err != nil {
		return out, err
	}
	groups := exploreChoices(base, "")
	if err := validateDraft(groups, r.use); err != nil {
		return out, err
	}
	current := base
	if len(r.use) > 0 {
		current = s.solveTargets(ctx, r.targets, r.use)
	}
	report, err := s.checkTargetFixes(ctx, groups, current, r.use, r.targets, &out.Blocked)
	if err != nil {
		return out, err
	}
	out.Checked, out.Limited, out.Problem = report.Checked, report.Limited, report.Problem
	for _, fix := range report.Fixes {
		next := set.withFix(fix.draft, current)
		out.Fixes = append(out.Fixes, pendingOption{fix.Summary, fix.Changes, fix.Builds, fix.Warnings, next.document()})
	}
	return out, nil
}

// Preserve the ownership of existing edits, including shared settings.
// Prefer the affected package, then its requester. Indirect requirements
// without a staged parent belong to the first install in stable draft order.
func (set pendingSet) withFix(d useDraft, current explorePlan) pendingSet {
	next := maps.Clone(set)
	remaining := maps.Clone(d)
	var first string
	for _, cp := range slices.Sorted(maps.Keys(set)) {
		item := set[cp]
		if item.remove {
			continue
		}
		if first == "" {
			first = cp
		}
		item.use = useDraft{}
		for key := range set[cp].use {
			if enabled, ok := d[key]; ok {
				item.use[key] = enabled
				delete(remaining, key)
			}
		}
		next[cp] = item
	}
	for key, enabled := range remaining {
		owner := set.fixOwner(key, current, first)
		next[owner].use[key] = enabled
	}
	return next
}

func (set pendingSet) fixOwner(key useEdit, current explorePlan, fallback string) string {
	cp, _, _ := strings.Cut(key.atom, ":")
	if item, ok := set[cp]; ok && !item.remove {
		return cp
	}
	for _, detail := range current.conflicts {
		if detail.Package != cp || detail.Slot != "" && cp+":"+detail.Slot != key.atom {
			continue
		}
		for _, a := range detail.Alternatives {
			if item, ok := set[a.Requester]; ok && !item.remove && a.Kind == "package-use" {
				return a.Requester
			}
		}
	}
	return fallback
}

func (r pendingFixes) summary() string {
	if r.Problem == "" {
		return "The combined preview is already verified."
	}
	text := reportCount(len(r.Fixes), "verified option") + " from " + reportCount(r.Checked, "trial")
	if r.Limited {
		text += " (search limit reached)"
	}
	return text
}

func (t blockedTrial) details() string {
	var b strings.Builder
	for _, group := range []struct {
		label  string
		issues []string
	}{{"Cleared", t.Cleared}, {"Still blocked", t.Remaining}, {"New", t.Introduced}} {
		for _, issue := range group.issues {
			fmt.Fprintln(&b, group.label, " ", issue)
		}
	}
	return b.String()
}

func (r pendingFixes) write(w io.Writer, machine bool) error {
	if machine {
		return json.NewEncoder(w).Encode(r)
	}
	var b strings.Builder
	fmt.Fprintln(&b, r.summary())
	if r.Problem != "" {
		fmt.Fprintln(&b, "Blocked ", reportText(r.Problem))
	}
	for _, v := range r.Later {
		fmt.Fprintln(&b, "Separate removal review ", reportText(v))
	}
	for i, f := range r.Fixes {
		fmt.Fprintf(&b, "\n%d. %s · %s\n", i+1, reportText(f.Summary), reportCount(f.Builds, "build"))
		for _, line := range f.Changes {
			fmt.Fprintln(&b, "  USE", reportText(line))
		}
		for _, v := range f.Warnings {
			fmt.Fprintln(&b, "  Warning", reportText(v))
		}
		fmt.Fprintln(&b, "  Review as a new draft")
		fmt.Fprint(&b, "  arise draft save NEW-NAME")
		for _, req := range f.Draft.Requests {
			if req.Remove {
				fmt.Fprint(&b, " --remove")
			}
			fmt.Fprintf(&b, " '%s'", req.Target)
			for _, line := range req.Use {
				fmt.Fprintf(&b, " --use '%s'", line)
			}
		}
		fmt.Fprintln(&b)
	}
	for _, t := range r.Blocked {
		fmt.Fprintln(&b, "\nUnverified trial ", reportText(strings.Join(t.Changes, ", ")))
		for _, line := range strings.Split(strings.TrimSpace(t.details()), "\n") {
			fmt.Fprintln(&b, "  ", reportText(line))
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}
