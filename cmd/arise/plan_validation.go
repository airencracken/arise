package main

import (
	"fmt"
	"io"
	"strings"

	"github.com/airencracken/arise/internal/planadapter"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/resolve"
)

type independentPlanAudit struct {
	deferred []planvalidate.Violation // Only for targeted rescue stages.
	fixture  planvalidate.Fixture
	plan     planvalidate.Plan
}

func prepareIndependentPlanAudit(graph *resolve.DepGraph, result *resolve.ResolveResult, targets []string, cfg resolve.ResolveConfig) (*independentPlanAudit, error) {
	return prepareIndependentPlanEvidence(graph, result, targets, cfg, false)
}

func prepareIndependentPlanEvidence(graph *resolve.DepGraph, result *resolve.ResolveResult, targets []string, cfg resolve.ResolveConfig, allowIncomplete bool) (*independentPlanAudit, error) {
	if graph == nil || result == nil {
		return nil, nil
	}
	if cfg.NoDeps {
		if result.Verification != resolve.VerificationSkippedNoDeps {
			return nil, nil
		}
	} else if !result.Verified && !allowIncomplete {
		return nil, nil
	}
	expandedTargets, err := expandIndependentAuditTargets(targets, cfg)
	if err != nil {
		return nil, err
	}
	expandedTargets, err = canonicalizeIndependentAuditTargets(graph, expandedTargets)
	if err != nil {
		return nil, err
	}
	operation := "install"
	if cfg.Update {
		operation = "update"
	}
	partialMode := ""
	if cfg.NoDeps {
		partialMode = "nodeps"
	} else if cfg.OnlyDeps {
		partialMode = "onlydeps"
	}
	policy, packagePolicy := freezeIndependentPolicy(cfg)
	fixture, plan, err := planadapter.Freeze(graph, result, planadapter.Options{
		ImplicitIUSE: cfg.PortageConfig.ImplicitIUSE(),
		BuildOnly:    cfg.BuildPkgOnly,
		Operation:    operation, Targets: expandedTargets, OriginalTargets: targets,
		PartialMode: partialMode, Strictness: cfg.Strictness,
		Policy:      policy, PackagePolicy: packagePolicy,
		// A mounted target may share just one domain with the build host.
		DomainsAliasToRoot: true, InstalledByDomain: cfg.InstalledByDomain,
	})
	if err != nil {
		return nil, err
	}
	return &independentPlanAudit{fixture: fixture, plan: plan}, nil
}

func canonicalizeIndependentAuditTargets(graph *resolve.DepGraph, targets []string) ([]string, error) {
	canonical := append([]string(nil), targets...)
	for index, target := range canonical {
		if strings.Contains(target, "/") || strings.HasPrefix(target, "@") {
			continue
		}
		matches := graph.BarePackageCandidates(target)
		switch len(matches) {
		case 1:
			canonical[index] = matches[0]
		case 0:
			return nil, fmt.Errorf("independent plan audit: package %q is absent from the frozen graph", target)
		default:
			return nil, fmt.Errorf("independent plan audit: package name %q is ambiguous: [%s]", target, strings.Join(matches, ", "))
		}
	}
	return canonical, nil
}

func freezeIndependentPolicy(cfg resolve.ResolveConfig) (planvalidate.Policy, func(string, string, string) planvalidate.PackagePolicy) {
	portageConfig := cfg.PortageConfig
	if portageConfig == nil {
		return planvalidate.Policy{SupportedEAPIs: []string{"7", "8", "9"}}, nil
	}
	licenseGroups := make(map[string][]string, len(portageConfig.LicenseGroups))
	for name, members := range portageConfig.LicenseGroups {
		licenseGroups[name] = append([]string(nil), members...)
	}
	policy := planvalidate.Policy{
		AcceptedKeywords: append([]string(nil), portageConfig.ACCEPT_KEYWORDS...),
		AcceptedLicenses: append([]string(nil), portageConfig.ACCEPT_LICENSE...),
		SupportedEAPIs:   []string{"7", "8", "9"},
		LicenseGroups:    licenseGroups,
	}
	arch := portageConfig.MakeConf["ARCH"]
	return policy, func(cpv, slot, repository string) planvalidate.PackagePolicy {
		mask := portageConfig.PackageMaskStatus(cpv, slot, repository)
		return planvalidate.PackagePolicy{
			BaseKeyword: arch,
			KeywordChanges: append([]string(nil),
				portageConfig.PackageAcceptKeywordsFor(cpv, slot, repository, arch)...),
			LicenseChanges: append([]string(nil),
				portageConfig.PackageLicensesFor(cpv, slot, repository)...),
			Masked: mask.Masked, MaskAtom: mask.Atom, MaskSource: mask.Source,
		}
	}
}

func expandIndependentAuditTargets(targets []string, cfg resolve.ResolveConfig) ([]string, error) {
	var expanded []string
	seen := make(map[string]bool)
	appendEntries := func(entries []string) {
		for _, entry := range entries {
			entry = strings.TrimSpace(entry)
			if entry != "" && !seen[entry] {
				seen[entry] = true
				expanded = append(expanded, entry)
			}
		}
	}
	for _, target := range targets {
		switch target {
		case "@world":
			if cfg.SystemSet != nil {
				appendEntries(cfg.SystemSet.Entries)
			}
			if cfg.WorldSet != nil {
				appendEntries(cfg.WorldSet.Entries)
			}
		case "@system":
			if cfg.SystemSet != nil {
				appendEntries(cfg.SystemSet.Entries)
			}
		default:
			if strings.HasPrefix(target, "@") {
				if cfg.PackageSetExpander == nil {
					return nil, fmt.Errorf("independent plan audit: package set %q has no expander", target)
				}
				entries, err := cfg.PackageSetExpander(target)
				if err != nil {
					return nil, fmt.Errorf("independent plan audit: expand %q: %w", target, err)
				}
				appendEntries(entries)
			} else {
				appendEntries([]string{target})
			}
		}
	}
	return expanded, nil
}

func (audit *independentPlanAudit) validate() planvalidate.ValidationResult {
	if audit == nil {
		return planvalidate.ValidationResult{Valid: true, Violations: []planvalidate.Violation{}}
	}
	return planvalidate.ValidatePlanImpact(audit.fixture, audit.plan)
}

func enforceIndependentPlanAudit(writer io.Writer, stage string, audit *independentPlanAudit) error {
	if audit == nil {
		return nil
	}
	result := audit.validate()
	reportIndependentPlanAudit(writer, stage, result)
	if result.Valid {
		return nil
	}
	return fmt.Errorf("independent plan validation rejected the %s executable plan", stage)
}

func reportIndependentPlanAudit(writer io.Writer, stage string, result planvalidate.ValidationResult) {
	if result.Valid {
		return
	}
	const maxDisplayedViolations = 5
	total := len(result.Violations) + result.OmittedViolations
	mutationStatus := "no package changes were made"
	if strings.HasPrefix(stage, "locked-") {
		mutationStatus = "the current package was not merged"
	}
	fmt.Fprintf(writer, "arise: plan safety check failed at %s; %s.\n", stage, mutationStatus)
	if len(result.Violations) > maxDisplayedViolations {
		fmt.Fprintf(writer, "  Found %s; showing the first %d.\n", auditIssueCount(total), maxDisplayedViolations)
	} else {
		fmt.Fprintf(writer, "  Found %s.\n", auditIssueCount(total))
	}
	shown := len(result.Violations)
	if shown > maxDisplayedViolations {
		shown = maxDisplayedViolations
	}
	for _, violation := range result.Violations[:shown] {
		if violation.Kind == "unjustified-action" {
			fmt.Fprintf(writer,
				"  Could not verify why %s needs to be installed. It matches no requested package, and the audit found no dependency reason for it; a dependency-triggered rebuild may have lost its justification.\n",
				violation.Package)
			continue
		}
		fmt.Fprintf(writer, "  %s: %s", violation.Kind, violation.Message)
		if violation.Package != "" {
			fmt.Fprintf(writer, " [%s]", violation.Package)
		}
		if violation.Requirement != "" {
			if violation.DependencyClass != "" {
				fmt.Fprintf(writer, " %s", violation.DependencyClass)
			}
			fmt.Fprintf(writer, " requires %s", violation.Requirement)
		}
		fmt.Fprintln(writer)
	}
	if hidden := len(result.Violations) - shown; hidden > 0 {
		fmt.Fprintf(writer, "  %s %s not shown here.\n", auditIssueCount(hidden), auditIssueVerb(hidden))
	}
	if result.OmittedViolations > 0 {
		fmt.Fprintf(writer, "  %s exceeded the validator's reporting limit.\n", auditIssueCount(result.OmittedViolations))
	}
}

func auditIssueCount(count int) string {
	noun := "issues"
	if count == 1 {
		noun = "issue"
	}
	return fmt.Sprintf("%d %s", count, noun)
}

func auditIssueVerb(count int) string {
	if count == 1 {
		return "is"
	}
	return "are"
}

func existingIssueWarning(result *planvalidate.ValidationResult) string {
	if result == nil || result.PreExisting == 0 {
		return ""
	}
	if result.PreExisting == 1 {
		return "1 pre-existing validation issue remains. Run arise doctor deps to inspect installed requirements."
	}
	return fmt.Sprintf("%d pre-existing validation issues remain. Run arise doctor deps to inspect installed requirements.", result.PreExisting)
}
