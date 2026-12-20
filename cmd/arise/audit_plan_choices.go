package main

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/mergehistory"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/vdb"
	"github.com/airencracken/gentooling"
)

// Compare against the version, USE, and package environment the source
// resolver actually chose, including dependencies absent from the world file.
func plannedPackage(a resolve.PkgAction) vdb.Package {
	p := vdb.Package{Category: a.Atom.Category, Package: a.Atom.Package, Version: a.Atom.Version.Raw,
		Slot: a.Slot, Subslot: a.Subslot, Repository: a.Repository, EAPI: a.EAPI}
	p.Use, _ = sortedUseFlags(a.UseFlags)
	return p
}

// Include all installed slots of a planned package when grouping history.
// Otherwise a per-target filter could make a multi-slot package look unique.
func comparisonRecords(actions []resolve.PkgAction, pkgs []vdb.Package) (map[string]bool, map[string]vdb.Package, map[string]vdb.Package) {
	wanted := map[string]bool{}
	records := map[string]vdb.Package{}
	for _, a := range actions {
		p := plannedPackage(a)
		wanted[p.CP()] = true
		records[p.CPV()] = p
	}
	installed := map[string]vdb.Package{}
	for _, p := range pkgs {
		if wanted[p.CP()] {
			installed[p.CPV()] = p
			if _, planned := records[p.CPV()]; !planned {
				records[p.CPV()] = p
			}
		}
	}
	return wanted, installed, records
}

func compareUpdateActions(ctx context.Context, cfg resolve.ResolveConfig, targets []string, base *resolve.ResolveResult, pkgs []vdb.Package, o worldAuditOptions) (planComparison, error) {
	r := planComparison{Schema: "arise.audit-plan.v1", Targets: targets, Jobs: max(1, cfg.Jobs), From: o.from, Until: o.now,
		Rows: []planChoice{}, Warnings: base.Warnings, Removals: len(base.Uninstall)}
	if len(base.Install) == 0 {
		return r, nil
	}
	wanted, installed, records := comparisonRecords(base.Install, pkgs)
	h := worldAuditReport{}
	times, err := h.readTimes(ctx, o, records)
	if err != nil {
		return r, err
	}
	compile, err := h.readCompile(ctx, o, records)
	if err != nil {
		return r, err
	}
	r.Warnings = append(r.Warnings, h.Warnings...)
	sources, err := o.binaries.sources(ctx, cfg.PortageConfig, wanted)
	if err != nil {
		return r, err
	}
	db, err := os.OpenRoot(*vdbDir)
	if err != nil {
		return r, err
	}
	defer db.Close()
	for _, a := range base.Install {
		if err := ctx.Err(); err != nil {
			return r, err
		}
		p := plannedPackage(a)
		row := planChoice{CPV: p.CPV(), Slot: p.Slot, Repository: p.Repository, Domain: a.Domain}
		if a.Domain != "" && a.Domain != resolve.DomainROOT {
			row.Reason = "Separate build root. Check its own cache and history."
			r.Rows = append(r.Rows, row)
			continue
		}
		old := installed[p.CP()+"-"+a.InstalledVersion]
		d, basis := planSamples(p, old, h.durations)
		row.TimingCPV, row.SourceSeconds = basis, medianMerge(d.source)
		history := times[p.CPV()].prediction
		if history.Samples == 0 && samePackageLine(p, old) {
			history = times[old.CPV()].prediction
		}
		settings, err := configuredSettings(cfg.PortageConfig, p)
		if err != nil {
			return r, err
		}
		blocker, err := installedHookBlocker(db, old)
		if err != nil {
			return r, err
		}
		if err := row.choose(p, old, settings, sources, blocker, history, d, o.binaries.mbps); err != nil {
			return r, err
		}
		if row.Candidate != nil {
			row.Candidate.Timing.Compile = compile[basis]
		}
		r.Rows = append(r.Rows, row)
	}
	return r, nil
}

func samePackageLine(p, old vdb.Package) bool {
	return old.Version != "" && p.CP() == old.CP() && old.Slot == p.Slot && old.Repository == p.Repository
}

// Never mix source observations from one version with binary observations
// from another. A paired sample for the replaced build is an explicit proxy.
func planSamples(p, old vdb.Package, samples map[string]mergeDurations) (mergeDurations, string) {
	d := samples[p.CPV()]
	if (len(d.source) == 0 || len(d.binary) == 0) && samePackageLine(p, old) {
		prior := samples[old.CPV()]
		if len(prior.source) > 0 && (len(d.source) == 0 || len(prior.binary) > 0) {
			return prior, old.CPV()
		}
	}
	if len(d.source) == 0 && len(d.binary) == 0 {
		return d, ""
	}
	return d, p.CPV()
}

func (row *planChoice) choose(p, old vdb.Package, settings []auditSetting, sources []auditSource, blocker string, history mergehistory.Prediction, d mergeDurations, mbps float64) error {
	row.Reason = "No binary for this exact version and slot."
	bestRank := -1
	for _, source := range sources {
		items, err := source.lookup(p.CP())
		if err != nil {
			return err
		}
		for _, info := range items {
			if info.CPV() != p.CPV() || info.Slot != p.Slot {
				continue
			}
			// A file at an advertised path must go through the host's digest checks.
			if source.name == "local" && slices.ContainsFunc(sources, func(s auditSource) bool { return s.advertised[info.Path] }) {
				continue
			}
			c, err := source.planCandidate(p, info, settings, blocker)
			if err != nil {
				return err
			}
			if old.Version != "" {
				c.Installed = old.CPV()
			}
			c.measure(history, 0, d, mbps)
			rank, reason := planCandidateRank(c)
			if rank < bestRank || (rank == bestRank && !betterSwitch(rank, c, row.Candidate)) {
				continue
			}
			if rank != switchRank {
				c.Timing.Saved = nil
			}
			bestRank = rank
			row.Candidate, row.Reason, row.Switch = &c, reason, rank == switchRank
		}
	}
	return nil
}

func (s auditSource) planCandidate(p vdb.Package, info *binpkg.BinPkgInfo, settings []auditSetting, blocker string) (auditBinary, error) {
	c := s.compare(p, settings, []*binpkg.BinPkgInfo{info})
	if blocker != "" {
		c.Blockers = append(c.Blockers, blocker)
	}
	if info.Repository != p.Repository || info.EAPI != p.EAPI {
		c.Blockers = append(c.Blockers, "repository or EAPI differs from the plan")
	}
	// Don't disclose a package path for a build already ruled out locally.
	if len(c.Blockers) == 0 && len(c.USE) == 0 {
		if err := s.inspectSelection(p, settings, &c); err != nil {
			return c, err
		}
	}
	c.Preview, c.Installed = "", ""
	return c, nil
}

const switchRank = 5

func betterSwitch(rank int, candidate auditBinary, best *auditBinary) bool {
	return rank == switchRank && *candidate.Timing.Saved > *best.Timing.Saved
}

func planCandidateRank(c auditBinary) (int, string) {
	if len(c.USE) > 0 {
		return 0, fmt.Sprintf("USE would change by %q", strings.Join(c.USE, " "))
	}
	if len(c.Blockers) > 0 {
		// A specific installed-hook or origin problem takes precedence
		// over general signature advice. Verbose output retains both.
		return 1, c.Blockers[len(c.Blockers)-1]
	}
	if c.Verification == "index" {
		return 2, "Check the signed build settings with --inspect."
	}
	var review []string
	for _, setting := range c.Settings {
		if setting.Local != "" && setting.Status != gentooling.BuildEqual {
			review = append(review, fmt.Sprintf("%s (%s)", setting.Name, setting.Status))
		}
	}
	if len(review) > 0 {
		return 2, "Review " + strings.Join(review, ", ")
	}
	t := c.Timing
	switch {
	case t.SourceSamples == 0 || t.BinarySamples == 0:
		return 3, "Need both source and binary merge timings for the same version."
	case t.Binary >= t.Source:
		return 4, "The source merge is at least as fast."
	case t.Saved == nil:
		return 4, fmt.Sprintf("Supply --download-mbps. Break-even speed is %.3g Mbps.", t.BreakEvenMbps)
	case *t.Saved <= 0:
		return 4, "The download consumes the time saved."
	}
	return switchRank, "Matching settings and a faster estimated install."
}
