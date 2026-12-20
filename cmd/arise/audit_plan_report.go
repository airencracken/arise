package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/airencracken/arise/internal/mergehistory"
	"github.com/airencracken/arise/internal/resolve"
)

type planComparison struct {
	Deferred      *resolve.WorldDeferral `json:"deferred_updates,omitempty"`
	Schema        string                 `json:"schema"`
	Targets       []string               `json:"targets"`
	From          time.Time              `json:"from"`
	Until         time.Time              `json:"until"`
	Jobs          int                    `json:"jobs"`
	Removals      int                    `json:"removals"`
	SourceTimed   int                    `json:"source_timed"`
	Switches      int                    `json:"switches"`
	DownloadBytes int64                  `json:"download_bytes"`
	Transfer      float64                `json:"transfer_seconds"`
	Saved         float64                `json:"package_seconds_saved"`
	Elapsed       *planElapsed           `json:"elapsed,omitempty"`
	Warnings      []string               `json:"warnings,omitempty"`
	Rows          []planChoice           `json:"rows"`
}

type planElapsed struct {
	Source float64 `json:"source_seconds"`
	Mixed  float64 `json:"mixed_seconds"`
	Saved  float64 `json:"seconds_saved"`
}

type planChoice struct {
	CPV           string                   `json:"cpv"`
	Slot          string                   `json:"slot"`
	Repository    string                   `json:"repository"`
	Domain        resolve.DependencyDomain `json:"domain"`
	TimingCPV     string                   `json:"timing_cpv,omitempty"`
	SourceSeconds float64                  `json:"source_seconds,omitempty"`
	Switch        bool                     `json:"switch"`
	Omitted       bool                     `json:"omitted,omitempty"`
	Reason        string                   `json:"reason"`
	Candidate     *auditBinary             `json:"candidate,omitempty"`
}

func checkComparisonScope(base, mixed *resolve.ResolveResult) error {
	if (base.DeferredUpdates == nil) != (mixed.DeferredUpdates == nil) || base.DeferredUpdates != nil && !slices.Equal(base.DeferredUpdates.Packages, mixed.DeferredUpdates.Packages) {
		return fmt.Errorf("binary selection changes deferred updates. Review the source plan")
	}
	removals := map[string]int{}
	for _, a := range base.Uninstall {
		removals[resolve.ActionIdentity(a)]++
	}
	for _, a := range mixed.Uninstall {
		removals[resolve.ActionIdentity(a)]--
	}
	for _, count := range removals {
		if count != 0 {
			return fmt.Errorf("binary selection changes removals. Review the source plan")
		}
	}
	return nil
}

// A binary can eliminate build-only dependencies. Give those no speculative
// saving in the per-package total. The elapsed forecast uses the actual DAGs.
func (r *planComparison) finish(base, mixed *resolve.ResolveResult) error {
	if err := checkComparisonScope(base, mixed); err != nil {
		return err
	}
	r.Deferred = base.DeferredUpdates
	byID := map[string]int{}
	source := make([]mergehistory.Task, 0, len(base.Install))
	var proposed []mergehistory.Task
	for i, a := range base.Install {
		id := resolve.ActionIdentity(a)
		byID[id] = i
		row := &r.Rows[i]
		if row.SourceSeconds > 0 {
			r.SourceTimed++
		}
		source = append(source, comparisonTask(a, row.SourceSeconds))
	}
	for _, a := range mixed.Install {
		id := resolve.ActionIdentity(a)
		i, ok := byID[id]
		if !ok || !maps.Equal(base.Install[i].UseFlags, a.UseFlags) || a.Action != base.Install[i].Action {
			return fmt.Errorf("binary selection changes the update or USE flags for %s", a.Atom)
		}
		delete(byID, id)
		seconds, err := r.account(&r.Rows[i], a)
		if err != nil {
			return err
		}
		proposed = append(proposed, comparisonTask(a, seconds))
	}
	for _, i := range byID {
		r.Rows[i].Switch, r.Rows[i].Omitted = false, true
		r.Rows[i].Reason = "No longer required in the mixed plan."
		if c := r.Rows[i].Candidate; c != nil {
			c.Timing.Saved = nil
		}
	}
	return r.forecast(source, proposed)
}

func (r *planComparison) account(row *planChoice, a resolve.PkgAction) (float64, error) {
	if a.MergeType != "binary" {
		if row.Switch {
			row.Switch, row.Reason = false, "The resolver kept the source build. Check binary runtime dependencies."
			row.Candidate.Timing.Saved = nil
		}
		return row.SourceSeconds, nil
	}
	if !row.Switch || a.BinaryPath != row.Candidate.selected.Path || a.BinaryMetadataSHA256 != row.Candidate.selected.SelectionSHA256() {
		return 0, fmt.Errorf("unexpected binary for %s", a.Atom)
	}
	t := row.Candidate.Timing
	r.Switches++
	r.Saved += *t.Saved
	if t.Transfer != nil {
		r.DownloadBytes += row.Candidate.Size
		r.Transfer += *t.Transfer
	}
	return t.Binary, nil
}

func (r *planComparison) forecast(source, proposed []mergehistory.Task) error {
	if len(source) == 0 || len(source) != r.SourceTimed || r.Removals != 0 {
		return nil
	}
	before, err := mergehistory.ForecastPlan(source, r.Jobs, nil, nil)
	if err != nil {
		return err
	}
	after, err := mergehistory.ForecastPlan(proposed, r.Jobs, nil, nil)
	if err != nil {
		return err
	}
	// Acquisition runs before the worker pool starts. Do not hide downloads
	// underneath unrelated builds or count transfer twice.
	elapsed := after.Elapsed.Seconds() + r.Transfer
	r.Elapsed = &planElapsed{before.Elapsed.Seconds(), elapsed, before.Elapsed.Seconds() - elapsed}
	return nil
}

func comparisonTask(a resolve.PkgAction, seconds float64) mergehistory.Task {
	return mergehistory.Task{ID: resolve.ActionIdentity(a), Prerequisites: a.Prerequisites, Expected: time.Duration(seconds * float64(time.Second)), Known: seconds > 0}
}

func (r planComparison) render(verbose bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Update comparison  |  -uDN %s  |  %d installs, %d removals\n", strings.Join(r.Targets, " "), len(r.Rows), r.Removals)
	for _, w := range r.Warnings {
		if r.Deferred != nil && !verbose && w == r.Deferred.Summary() {
			fmt.Fprintf(&b, "Partial update. Estimates exclude %d deferred actions. Run arise rescue cycles to review.\n", len(r.Deferred.Packages))
			continue
		}
		fmt.Fprintln(&b, w)
	}
	if len(r.Rows) == 0 {
		fmt.Fprintln(&b, "No source builds to compare.")
		return b.String()
	}
	r.writeSummary(&b)
	r.writeChoices(&b, verbose)
	fmt.Fprintln(&b, "\nRead-only comparison. Review the exact builds before installing. Verification and network overhead are excluded.")
	return b.String()
}

func (r planComparison) writeSummary(b *strings.Builder) {
	fmt.Fprintf(b, "Source timings for %d/%d packages. %d proposed binary switches.\n", r.SourceTimed, len(r.Rows), r.Switches)
	if r.SourceTimed == 0 {
		fmt.Fprintln(b, "Savings need completed source and binary merges in the Arise transaction log. Use --transaction-log FILE to supply one.")
	}
	if r.Switches > 0 {
		fmt.Fprintf(b, "Estimated package time saved  %s", auditSeconds(r.Saved))
		if r.DownloadBytes > 0 {
			fmt.Fprintf(b, "  |  downloads %s (%s)", formatSize(r.DownloadBytes), auditSeconds(r.Transfer))
		}
		fmt.Fprintln(b)
	}
	if e := r.Elapsed; e != nil {
		fmt.Fprintf(b, "Estimated elapsed at %d job(s)  %s from source, %s mixed.\n", r.Jobs, auditSeconds(e.Source), auditSeconds(e.Mixed))
		if r.Switches > 0 && e.Saved <= 0 {
			fmt.Fprintln(b, "Keep the source plan for speed. Parallel builds and downloads eliminate the estimated gain.")
		} else if e.Saved > 0 {
			fmt.Fprintln(b, "Estimated elapsed time saved ", auditSeconds(e.Saved))
		}
	} else {
		fmt.Fprintln(b, "Elapsed time unknown. It needs source timings for every package and a plan without removals.")
	}
}

func (r planComparison) writeChoices(b *strings.Builder, verbose bool) {
	var reasons []string
	group := map[string][]string{}
	for _, row := range r.Rows {
		if row.Switch {
			row.write(b, verbose)
			continue
		}
		if _, seen := group[row.Reason]; !seen {
			reasons = append(reasons, row.Reason)
		}
		group[row.Reason] = append(group[row.Reason], row.CPV)
	}
	for _, row := range r.Rows {
		if !row.Switch && (verbose || len(group[row.Reason]) == 1) {
			row.write(b, verbose)
		}
	}
	if verbose {
		return
	}
	for _, reason := range reasons {
		names := group[reason]
		if len(names) < 2 {
			continue
		}
		fmt.Fprintf(b, "\n%d packages  |  %s\n", len(names), reason)
		for _, name := range names[:min(4, len(names))] {
			fmt.Fprintln(b, " ", name)
		}
		if len(names) > 4 {
			fmt.Fprintf(b, "  ... and %d more. Add --verbose before audit to see all packages.\n", len(names)-4)
		}
	}
}

func (row planChoice) write(b *strings.Builder, verbose bool) {
	mode := "Source"
	if row.Switch {
		mode = "Binary"
	} else if row.Omitted {
		mode = "Omitted"
	}
	fmt.Fprintf(b, "\n%s  %s:%s::%s", mode, row.CPV, row.Slot, row.Repository)
	c := row.Candidate
	if c != nil {
		fmt.Fprintf(b, "  |  %s", c.Source)
		if c.BuildID != "" {
			fmt.Fprintf(b, " build %q", c.BuildID)
		}
		if c.Cached {
			fmt.Fprint(b, " (cached)")
		}
	}
	fmt.Fprintln(b)
	if row.Switch {
		t := c.Timing
		fmt.Fprintf(b, "  Save %s  |  source %s, binary %s", auditSeconds(*t.Saved), auditSeconds(t.Source), auditSeconds(t.Binary))
		if t.Transfer != nil {
			fmt.Fprintf(b, ", download %s", auditSeconds(*t.Transfer))
		}
		fmt.Fprintln(b)
	} else {
		fmt.Fprintln(b, " ", row.Reason)
		if c != nil && c.Timing.SourceSamples == 0 && c.Timing.Merge != nil && !verbose {
			fmt.Fprintf(b, "  Median merge %s (may include binary installs).\n", auditSeconds(c.Timing.Merge.Seconds))
		}
	}
	if row.TimingCPV != "" && row.TimingCPV != row.CPV {
		fmt.Fprintln(b, "  Estimate based on", row.TimingCPV)
	}
	if verbose && c != nil {
		for _, why := range c.Blockers {
			if why != row.Reason {
				fmt.Fprintf(b, "  Blocked by %q\n", why)
			}
		}
		for _, s := range c.displaySettings() {
			if s.Local != "" && s.Local != s.Binary {
				fmt.Fprintf(b, "  %s %q -> %q\n", s.Name, s.Local, s.Binary)
			}
		}
		c.writeEvidence(b)
	}
}
