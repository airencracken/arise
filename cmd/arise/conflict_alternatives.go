package main

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
)

// validateConflictAlternatives refuses to advertise policy advice based only
// on dependency provenance. Every retained choice must produce a verified
// resolver plan and pass the independent frozen-plan validator.
func validateConflictAlternatives(ctx context.Context, graph *resolve.DepGraph, targets []string, cfg resolve.ResolveConfig, result *resolve.ResolveResult) {
	if graph == nil || result == nil {
		return
	}
	preview, reduced := combinedPreviews(ctx, graph, targets, cfg, result)
	checked := make(map[string]*alternativeEvidence)
	for detailIndex := range result.ConflictDetails {
		detail := &result.ConflictDetails[detailIndex]
		validated := make([]resolve.ConflictAlternative, 0, len(detail.Alternatives))
		for _, alternative := range detail.Alternatives {
			// For a large coordinated transition, present the verified
			// group once instead of solving every single line separately.
			if ctx.Err() != nil || (effortFor(ctx).budget == quickSearch && (preview != nil || len(checked) >= 2)) || (preview != nil && len(preview.PackageUse) > 8 && alternative.Kind == "package-use") {
				continue
			}
			key := alternative.Kind + "\x00" + alternative.Package + "\x00" + strings.Join(alternative.UseChanges, "\x00")
			evidence, known := checked[key]
			if !known {
				evidence = validateAlternative(ctx, graph, targets, cfg, alternative)
				checked[key] = evidence
			}
			if evidence == nil {
				continue
			}
			alternative.Command = evidence.command
			alternative.RequiresApproval = true
			alternative.ActionCount = evidence.impact.Installs + evidence.impact.Removals
			alternative.RemovedPackages = evidence.impact.Removed
			alternative.Downgrades = evidence.impact.Downgrades
			alternative.PreExisting = evidence.impact.Existing
			if alternative.Kind != "remove-requester" {
				alternative.PreviewOptions = []string{"--pretend"}
			}
			alternative.Validated = true
			validated = append(validated, alternative)
		}
		detail.Alternatives = validated
	}
	if preview != nil && ctx.Err() == nil {
		first := &result.ConflictDetails[0]
		first.Alternatives = append(first.Alternatives, *preview)
		if reduced != nil {
			first.Alternatives = append(first.Alternatives, *reduced)
		}
	}
	for i := range result.ConflictDetails {
		slices.SortStableFunc(result.ConflictDetails[i].Alternatives, func(a, b resolve.ConflictAlternative) int {
			return cmp.Or(cmp.Compare(len(a.RemovedPackages), len(b.RemovedPackages)), cmp.Compare(len(a.Downgrades), len(b.Downgrades)))
		})
	}
}

type alternativeEvidence struct {
	command string
	impact  *repairImpact
}

func validateAlternative(ctx context.Context, graph *resolve.DepGraph, targets []string, cfg resolve.ResolveConfig, alternative resolve.ConflictAlternative) *alternativeEvidence {
	var command string
	var candidate *resolve.ResolveResult
	var candidateTargets []string
	candidateCfg := cfg
	switch alternative.Kind {
	case "package-use", "requester-use":
		candidateCfg.PortageConfig = configWithPackageUse(cfg.PortageConfig, alternative.Package, alternative.UseChanges)
		candidateTargets = append([]string(nil), targets...)
		resolved, err := resolve.ResolveContext(ctx, graph, candidateTargets, candidateCfg)
		if err != nil || resolved == nil || !resolved.Verified || len(resolved.Conflicts) != 0 || len(resolved.Install) == 0 {
			return nil
		}
		candidate = resolved
		command = fmt.Sprintf("%s %s", alternative.Package, strings.Join(alternative.UseChanges, " "))
	case "remove-requester":
		if !explicitRemovalCandidate(targets, cfg.WorldSet, alternative.Package) {
			return nil
		}
		removal, ok := exactInstalledRemoval(graph, alternative.Package)
		if !ok {
			return nil
		}
		removal.Reason = "validated conflict alternative"
		candidateTargets = targetsWithoutPackage(targets, alternative.Package)
		if len(candidateTargets) == 0 {
			return nil
		}
		verified, err := resolve.ResolveContext(ctx, graph, candidateTargets, candidateCfg)
		if err != nil || verified == nil || !verified.Verified || len(verified.Conflicts) != 0 || verified.Incomplete != nil || len(verified.Uninstall) != 0 {
			return nil
		}
		transaction, verifyErr := resolve.VerifyTransaction(graph, verified.Install, []resolve.PkgAction{removal}, candidateCfg)
		// A removal needs both the resolver's exact transaction check and
		// the independent audit. Never promote a rejected transaction.
		if verifyErr != nil || transaction == nil || !transaction.Verified {
			return nil
		}
		candidate = transaction
		command = fmt.Sprintf("arise deselect %s && arise uninstall %s", alternative.Package, removal.Atom.String())
	default:
		return nil
	}
	audit, err := prepareIndependentPlanAudit(graph, candidate, candidateTargets, candidateCfg)
	if err != nil || audit == nil || candidate.Incomplete != nil || ctx.Err() != nil {
		return nil
	}
	check := audit.validate()
	if !check.Valid || ctx.Err() != nil {
		return nil
	}
	return &alternativeEvidence{command, impactOf(candidate, check.PreExisting)}
}

func exactInstalledRemoval(graph *resolve.DepGraph, cp string) (resolve.PkgAction, bool) {
	node := graph.Packages[cp]
	if node == nil {
		return resolve.PkgAction{}, false
	}
	var installed *resolve.VersionInfo
	for _, version := range node.Versions {
		if version == nil || !version.Installed {
			continue
		}
		if installed != nil {
			return resolve.PkgAction{}, false
		}
		installed = version
	}
	if installed == nil || installed.Version == nil {
		return resolve.PkgAction{}, false
	}
	exact, err := atom.Parse("=" + cp + "-" + installed.Version.Raw)
	if err != nil {
		return resolve.PkgAction{}, false
	}
	return resolve.PkgAction{
		Atom: exact, Action: "uninstall", Slot: installed.Slot, Subslot: installed.Subslot,
		Repository: installed.Repository, Domain: resolve.DomainROOT,
	}, true
}

func configWithPackageUse(source *portage.Config, packageAtom string, changes []string) *portage.Config {
	var cloned portage.Config
	if source != nil {
		cloned = *source
	}
	cloned.PackageUseRules = append([]portage.PackageUseRule(nil), cloned.PackageUseRules...)
	cloned.PackageUseRules = append(cloned.PackageUseRules, portage.PackageUseRule{
		Atom: packageAtom, Flags: append([]string(nil), changes...),
	})
	return &cloned
}

func explicitRemovalCandidate(targets []string, worldSet *resolve.WorldSet, cp string) bool {
	for _, target := range targets {
		parsed, err := atom.Parse(target)
		if err == nil && parsed.CP() == cp {
			return true
		}
	}
	if worldSet != nil {
		for _, entry := range worldSet.Entries {
			parsed, err := atom.Parse(entry)
			if err == nil && parsed.CP() == cp {
				return true
			}
		}
	}
	return false
}

func targetsWithoutPackage(targets []string, cp string) []string {
	filtered := make([]string, 0, len(targets))
	for _, target := range targets {
		parsed, err := atom.Parse(target)
		if err == nil && parsed.CP() == cp {
			continue
		}
		filtered = append(filtered, target)
	}
	return filtered
}

// Print evidence before a fatal resolver error exits the command. Only
// independently validated policy changes may be presented as alternatives.
func printResolutionChoices(w io.Writer, result *resolve.ResolveResult, cfg resolve.ResolveConfig) {
	if cfg.Quiet {
		return
	}
	if cfg.Verbose {
		for _, choice := range result.DecisionHistory {
			if choice.Kind == "conflict-rewind" {
				fmt.Fprintf(w, "  Reconsidered %s -> %s (%s)\n", choice.From, choice.To, choice.Key)
			}
		}
	}
	if len(result.Conflicts) > 0 {
		fmt.Fprintln(w, "\nConflicts:")
		if recommendCycleCheck(result, cfg) {
			if cfg.EmptyTree {
				fmt.Fprintln(w, "  An installed package needs its old provider during removal. Check a staged update before retrying the full rebuild.")
			} else {
				fmt.Fprintln(w, "  An installed package still needs a library or tool that the update would replace.")
			}
			fmt.Fprintln(w, "  Run arise rescue cycles with the same paths to check temporary removals and reinstalls. This check makes no changes.")
		}
		if !cfg.Verbose && printGroupedUseConflicts(w, result) {
			return
		}
		for _, c := range result.Conflicts {
			fmt.Fprintf(w, "  %s\n", c)
			if cfg.Verbose {
				for _, detail := range result.ConflictDetails {
					if detail.Message != c {
						continue
					}
					for _, requirement := range detail.Requirements {
						if requirement.Reason != "" {
							fmt.Fprintf(w, "    %s — %s\n", requirement.Atom, requirement.Reason)
						} else {
							fmt.Fprintf(w, "    %s\n", requirement.Atom)
						}
					}
					for _, candidate := range detail.Candidates {
						visibility := ""
						if !candidate.Visible && candidate.Visibility != "" {
							visibility = "; " + candidate.Visibility
						}
						fmt.Fprintf(w, "    candidate %s (%s%s): satisfies [%s], rejects [%s]\n",
							candidate.CPV, candidate.State, visibility,
							strings.Join(candidate.Satisfies, ", "), strings.Join(candidate.Rejects, ", "))
					}
				}
			}
			for _, detail := range result.ConflictDetails {
				if detail.Message != c {
					continue
				}
				if !cfg.Verbose && detail.Kind == "slot-conflict" {
					seen := make(map[resolve.ConflictRequirement]bool)
					for _, req := range detail.Requirements {
						owner, ok := strings.CutPrefix(req.Reason, "dependency of ")
						if !ok || seen[req] {
							continue
						}
						if len(seen) == 4 {
							fmt.Fprintln(w, "    Use --verbose for all constraints.")
							break
						}
						seen[req] = true
						fmt.Fprintf(w, "    %s requires %s\n", reportText(owner), reportText(req.Atom))
					}
				}
				for _, alternative := range detail.Alternatives {
					if !alternative.Validated {
						continue
					}
					fmt.Fprintf(w, "    validated alternative: %s\n", alternative.Summary)
					switch alternative.Kind {
					case "combined-preview", "reduced-feature-preview":
						printPreview(w, &alternative, cfg.Verbose)
					case "package-use", "requester-use":
						fmt.Fprintf(w, "      add to package.use: %s\n", alternative.Command)
						for _, d := range alternative.Downgrades {
							fmt.Fprintf(w, "      Downgrade %s\n", reportText(d))
						}
						if len(alternative.RemovedPackages) > 0 {
							fmt.Fprintf(w, "      Would remove %s\n", reportText(strings.Join(alternative.RemovedPackages, ", ")))
						}
					case "remove-requester":
						fmt.Fprintf(w, "      Would remove %s. Review the removal separately before changing world.\n", reportText(strings.Join(alternative.RemovedPackages, ", ")))
					}
				}
			}
		}
	}
}

func printPreview(w io.Writer, alternative *resolve.ConflictAlternative, verbose bool) {
	for _, change := range alternative.Downgrades {
		fmt.Fprintf(w, "      Downgrade %s\n", change)
	}
	printPreviewRules(w, alternative.PackageUse, verbose)
}

func printPreviewRules(w io.Writer, entries []string, verbose bool) {
	if len(entries) == 0 {
		return
	}
	fmt.Fprintln(w, "      Review these package.use entries together before retrying")
	limit := len(entries)
	if !verbose {
		limit = min(6, limit)
	}
	for _, line := range entries[:limit] {
		fmt.Fprintf(w, "        %s\n", line)
	}
	if limit < len(entries) {
		fmt.Fprintf(w, "        %d more entries. Use --verbose or --json for the complete proposal.\n", len(entries)-limit)
	}
}

// Summarize only when each diagnostic belongs to the group and doing so
// won't bury an independent option. Keep the full list in verbose and JSON.
func printGroupedUseConflicts(w io.Writer, result *resolve.ResolveResult) bool {
	if len(result.Conflicts) <= 6 || len(result.Conflicts) != len(result.ConflictDetails) {
		return false
	}
	var preview *resolve.ConflictAlternative
	for i, d := range result.ConflictDetails {
		if d.Kind != "use-change" || result.Conflicts[i] != d.Message {
			return false
		}
		for j := range d.Alternatives {
			a := &d.Alternatives[j]
			if !a.Validated {
				continue
			}
			if preview != nil || a.Kind != "combined-preview" {
				return false
			}
			preview = a
		}
	}
	if preview == nil {
		return false
	}
	fmt.Fprintf(w, "  %d USE conflicts. Run with --verbose to inspect each requirement.\n", len(result.Conflicts))
	fmt.Fprintf(w, "    validated alternative: %s\n", preview.Summary)
	printPreview(w, preview, false)
	return true
}
