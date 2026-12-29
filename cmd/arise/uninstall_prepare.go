package main

import (
	"fmt"
	"io"
	"path/filepath"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/merge"
	"github.com/airencracken/arise/internal/rebuild"
	"github.com/airencracken/arise/internal/resolve"
)

func prepareUninstallTargets(vdb string, targets []string, g *resolve.DepGraph, saved map[string]*rebuild.SavedRemoval) ([]resolve.PkgAction, error) {
	var removals []resolve.PkgAction
	for _, cpv := range targets {
		parsed, err := atom.Parse(cpv)
		if err != nil || parsed.Version == nil {
			return nil, fmt.Errorf("invalid resolved installed package %q", cpv)
		}
		path := filepath.Join(vdb, parsed.Category, parsed.Package+"-"+parsed.Version.Raw)
		saved[path], err = inspectUninstallVDB(path)
		if err == nil && targetPrefix() != "" {
			err = merge.CheckPrefixRemoval(commandEnv("ROOT", "/"), targetPrefix(), path)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", cpv, err)
		}
		removals = append(removals, resolve.PkgAction{Atom: parsed, Action: "uninstall", Domain: resolve.DomainROOT})
	}
	consumers, err := removalConsumers(vdb, targets)
	if err != nil {
		return nil, err
	}
	ordered, err := resolve.OrderUninstalls(g, removals, consumers)
	if err != nil {
		return nil, fmt.Errorf("refusing removal: %w", err)
	}
	cpvs := make([]string, len(ordered))
	for i, a := range ordered {
		cpvs[i] = a.Atom.CPV()
	}
	if err := checkConsumerOrder(consumers, cpvs); err != nil {
		return nil, fmt.Errorf("refusing removal: %w", err)
	}
	return ordered, nil
}

func confirmUninstall(input io.Reader, output io.Writer, targets []string) bool {
	fmt.Fprintln(output, "Packages to remove:")
	for _, target := range targets {
		fmt.Fprintf(output, "  %s\n", target)
	}
	return confirmOperation(input, output, "Proceed with removal? [y/N] ")
}

func removePreexistingUninstallConflicts(result, baseline *resolve.ResolveResult) {
	if result == nil || baseline == nil || len(result.Conflicts) == 0 {
		return
	}
	preexisting := make(map[string]bool, len(baseline.Conflicts))
	for _, conflict := range baseline.Conflicts {
		preexisting[conflict] = true
	}
	novel := result.Conflicts[:0]
	for _, conflict := range result.Conflicts {
		if !preexisting[conflict] {
			novel = append(novel, conflict)
		}
	}
	result.Conflicts = novel
	if len(novel) != 0 || result.Incomplete != nil {
		return
	}
	result.Verified = true
	result.Verification = resolve.VerificationVerified
	if len(baseline.Conflicts) != 0 {
		result.Warnings = append(result.Warnings, fmt.Sprintf("%d pre-existing verification conflict(s) unchanged by removal", len(baseline.Conflicts)))
	}
}

// A flag promising a non-installing operation must never fall through to
// the normal removal path, including when a saved approval is present.
func checkRemovalMode(command string) error {
	switch command {
	case "uninstall", "unmerge", "remove", "depclean":
		if *preflightOnly || *fetchOnly || *buildPkgOnly || *onlydeps {
			return fmt.Errorf("%s: --preflight-only, --fetchonly, --buildpkgonly, and --onlydeps are install options. Use --pretend to preview removal", command)
		}
	}
	return nil
}
