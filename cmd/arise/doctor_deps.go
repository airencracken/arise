package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/depstring"
	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/llvmtargets"
	"github.com/airencracken/arise/internal/planadapter"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/repositoryquery"
	"github.com/airencracken/arise/internal/vdb"
)

type dependencyFinding struct {
	planvalidate.Violation
	Providers  []string `json:"installed_candidates,omitempty"`
	Introduced bool     `json:"introduced,omitempty"`
}

type dependencyReport struct {
	slots             map[string]string
	Schema            int                             `json:"schema"`
	Records           int                             `json:"records_read"`
	Without           []string                        `json:"without,omitempty"`
	Before            int                             `json:"before"`
	Owners            []string                        `json:"affected_packages"`
	Findings          []dependencyFinding             `json:"findings"`
	Rebuild           []string                        `json:"rebuild_preview_targets,omitempty"`
	Unavailable       []string                        `json:"no_visible_source,omitempty"`
	Scope             string                          `json:"scope"`
	FlagGaps          []planvalidate.ProviderFlagGap  `json:"provider_flag_gaps,omitempty"`
	ProviderConflicts []planvalidate.ProviderConflict `json:"provider_conflicts,omitempty"`
}

func runDoctorDeps(args []string, index string) int {
	const usage = "Usage: arise [--json] doctor deps [--suggest | --without category/package-version ...]"
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Println(usage)
		fmt.Println("Check installed dependencies and group version, subslot and USE problems by provider. Verify the original build before changing metadata.")
		return 0
	}
	suggest := len(args) == 1 && args[0] == "--suggest"
	if suggest {
		args = nil
	} else if len(args) > 0 {
		if len(args) < 2 || args[0] != "--without" {
			fmt.Fprintln(os.Stderr, usage)
			return 2
		}
		args = args[1:]
	}
	var cfg *portage.Config
	if suggest {
		var err error
		cfg, err = portage.LoadEffectiveConfig(*portageConfigRoot)
		if err != nil {
			fmt.Fprintf(os.Stderr, "doctor deps: %v\n", err)
			return 1
		}
	}
	report, err := diagnoseDependencies(commandContext, *vdbDir, args, cfg)
	if err == nil && suggest && len(report.Owners) > 0 {
		err = suggestDependencyRepairs(&report, index, cfg)
	}
	if err == nil {
		err = writeDependencyReport(os.Stdout, report, *jsonOutput)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "doctor deps: %v\n", err)
		return 1
	}
	if len(report.Findings) > 0 {
		return 1
	}
	return 0
}

// Use installed metadata only. A resolver candidate is not evidence of an
// installed provider, and historical build tools are not runtime requirements.
func diagnoseDependencies(ctx context.Context, path string, without []string, cfg *portage.Config) (dependencyReport, error) {
	pkgs, issues, err := vdb.ScanWithIssues(ctx, path, false)
	if err != nil {
		return dependencyReport{}, err
	}
	if len(issues) != 0 {
		return dependencyReport{}, fmt.Errorf("incomplete VDB at %q: %s. Run arise doctor vdb", issues[0].Path, issues[0].Message)
	}
	exclude := make(map[string]bool, len(without))
	for _, cpv := range without {
		if exclude[cpv] {
			return dependencyReport{}, fmt.Errorf("duplicate installed CPV %q", cpv)
		}
		exclude[cpv] = true
	}
	remaining := make([]vdb.Package, 0, len(pkgs))
	candidates := make(map[string][]string)
	for _, p := range pkgs {
		if exclude[p.CPV()] {
			delete(exclude, p.CPV())
			continue
		}
		remaining = append(remaining, p)
		candidates[p.CP()] = append(candidates[p.CP()], p.CPV()+":"+p.Slot+"/"+atom.EffectiveSubslot(p.Slot, p.Subslot))
	}
	for cpv := range exclude {
		return dependencyReport{}, fmt.Errorf("expected exact installed CPV, got %q", cpv)
	}
	// Freeze the evidence once. Simulating a removal must never turn an
	// existing metadata problem into a newly introduced dependency failure.
	problems := installedConstraintProblems(path, pkgs, cfg)
	state := planadapter.InstalledState(pkgs)
	before := dependencyFindings(state, problems)
	after := before
	if len(without) > 0 {
		state = planadapter.InstalledState(remaining)
		after = dependencyFindings(state, problems)
	}
	existing := map[planvalidate.Violation]bool{}
	for _, item := range before {
		existing[item] = true
	}
	report := dependencyReport{Schema: 1, Records: len(pkgs), Without: without, Before: len(before), Owners: []string{}, Findings: []dependencyFinding{}, Scope: "Installed RDEPEND, PDEPEND and REQUIRED_USE only. This does not check world selection, file ownership or ELF linkage."}
	report.FlagGaps, report.ProviderConflicts = planvalidate.ExplainProviders(state, after)
	owners := map[string]bool{}
	for _, item := range after {
		if item.Package != "" && !owners[item.Package] {
			owners[item.Package] = true
			report.Owners = append(report.Owners, item.Package)
		}
		report.Findings = append(report.Findings, dependencyFinding{Violation: item, Introduced: !existing[item], Providers: installedCandidates(item, candidates)})
	}
	sort.Strings(report.Owners)
	report.slots = map[string]string{}
	for _, p := range remaining {
		if owners[p.CPV()] {
			report.slots[p.CPV()] = p.CP() + ":" + p.Slot
		}
	}
	return report, nil
}

// Without a profile an older record may have implicit flags we cannot
// reconstruct. Check syntax and satisfaction, but do not guess its domain.
func installedConstraintProblems(path string, pkgs []vdb.Package, cfg *portage.Config) map[string]string {
	problems := map[string]string{}
	implicit := cfg.ImplicitIUSE()
	for _, p := range pkgs {
		if strings.TrimSpace(p.RequiredUse) == "" {
			continue
		}
		var domain map[string]bool
		if p.EffectiveIUse != nil || cfg != nil {
			domain = depstring.IUSEDefaults(strings.Join(p.IUse, " "))
			flags := p.EffectiveIUse
			if flags == nil {
				flags = implicit
			}
			for _, flag := range flags {
				domain[flag] = true
			}
		}
		if _, err := depstring.ParseRequiredUseFor(p.RequiredUse, domain); err != nil {
			message := err.Error()
			if p.EffectiveIUse == nil && cfg != nil {
				message += " (checked against current profile because IUSE_EFFECTIVE is missing)"
			}
			problems[p.CPV()] = message
			continue
		}
		if len(p.Use) == 0 {
			info, err := os.Lstat(filepath.Join(path, p.CPV(), "USE"))
			switch {
			case os.IsNotExist(err):
				problems[p.CPV()] = "missing USE, cannot verify REQUIRED_USE"
			case err != nil:
				problems[p.CPV()] = err.Error()
			case !info.Mode().IsRegular():
				problems[p.CPV()] = "expected a regular USE file"
			}
		}
	}
	return problems
}

func dependencyFindings(state []planvalidate.Package, problems map[string]string) []planvalidate.Violation {
	var invalid []planvalidate.Violation
	for i, p := range state {
		if message, ok := problems[p.CPV]; ok {
			invalid = append(invalid, planvalidate.Violation{Kind: "invalid-required-use", Package: p.CPV, RequiredBy: p.CPV, Requirement: p.RequiredUse, Message: message})
			state[i].RequiredUse = "" // no reliable selection to evaluate
		}
	}
	return append(planvalidate.InstalledFindings(state), invalid...)
}

func suggestDependencyRepairs(r *dependencyReport, index string, cfg *portage.Config) error {
	db, err := ingest.OpenReadOnlyDB(index)
	if err != nil {
		return err
	}
	defer db.Close()
	return r.suggest(func(target string) (bool, error) {
		best, err := repositoryquery.BestVisible(db, cfg, target)
		return best != nil, err
	})
}

func (r *dependencyReport) suggest(visible func(string) (bool, error)) error {
	for _, cpv := range r.Owners {
		target := r.slots[cpv]
		if _, err := atom.ParsePackageAtom(target); err != nil {
			return err
		}
		ok, err := visible(target)
		if err != nil {
			return err
		}
		if ok {
			r.Rebuild = append(r.Rebuild, target)
		} else {
			r.Unavailable = append(r.Unavailable, cpv)
		}
	}
	return nil
}

func installedCandidates(item planvalidate.Violation, byCP map[string][]string) []string {
	if item.DependencyClass == "" {
		return nil
	}
	node, err := depstring.Parse(item.Requirement)
	if err != nil || node == nil {
		return nil
	}
	var matches []string
	seen := map[string]bool{}
	for _, raw := range node.Atoms() {
		a, err := atom.ParsePackageAtom(raw)
		if err == nil && !seen[a.CP()] {
			matches = append(matches, byCP[a.CP()]...)
			seen[a.CP()] = true
		}
	}
	return matches
}

func writeDependencyReport(w io.Writer, r dependencyReport, machine bool) error {
	if machine {
		return json.NewEncoder(w).Encode(r)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Installed dependencies  |  %s  |  %s across %s\n", reportCount(r.Records, "record"), reportCount(len(r.Findings), "finding"), reportCount(len(r.Owners), "package"))
	switch {
	case len(r.Without) > 0:
		fmt.Fprintf(&b, "Simulated without %s. Original findings: %d. No packages changed.\n", reportCount(len(r.Without), "record"), r.Before)
	case r.Records == 0:
		b.WriteString("No installed records found. Check ROOT and --vdb-dir.\n")
	case len(r.Findings) == 0:
		b.WriteString("No broken installed dependencies found.\n")
	case len(r.Rebuild)+len(r.Unavailable) == 0 && len(r.Owners) > 0:
		b.WriteString("Run arise doctor deps --suggest to look for source packages in the affected slots.\n")
	}
	writeProviderGaps(&b, r.FlagGaps, *verbose)
	writeProviderConflicts(&b, r.ProviderConflicts, *verbose)
	type group struct{ class, kind, providers string }
	seen := map[group]bool{}
	skipped := 0
	for _, f := range r.Findings {
		// Keep every new failure in a removal simulation, and every finding
		// for which we cannot identify an installed provider.
		key := group{f.DependencyClass, f.Kind, strings.Join(f.Providers, ", ")}
		if !*verbose && len(r.Findings) > 8 && !f.Introduced && len(f.Providers) > 0 && (f.Kind == "unsatisfied-dependency" || f.Kind == "unsatisfied-any-of") {
			if seen[key] {
				skipped++
				continue
			}
			seen[key] = true
		}
		if f.Introduced {
			b.WriteString("NEW ")
		}
		label := f.Message
		if !*verbose {
			switch f.Kind {
			case "unsatisfied-dependency":
				label = "The installed packages do not satisfy this requirement."
			case "unsatisfied-any-of":
				label = "None of the installed alternatives satisfies this requirement."
			}
		}
		if label == "" || *verbose || f.Kind == "invalid-required-use" {
			label = strings.TrimSpace(f.Kind + " " + label)
		}
		fmt.Fprintf(&b, "%s  %s\n  %s\n", reportText(f.Package), reportText(f.DependencyClass), reportText(label))
		if f.Requirement != "" {
			fmt.Fprintf(&b, "  Required  %s\n", reportText(f.Requirement))
		}
		if len(f.Providers) > 0 {
			if len(f.Providers) > 2 && !*verbose {
				fmt.Fprintf(&b, "  Installed  %s and %d more (use --verbose for all)\n", reportText(strings.Join(f.Providers[:2], ", ")), len(f.Providers)-2)
			} else {
				fmt.Fprintf(&b, "  Installed  %s\n", reportText(key.providers))
			}
		}
	}
	if skipped > 0 {
		fmt.Fprintf(&b, "\n%s with the same installed providers omitted. Repeat with --verbose for every requirement.\n", reportCount(skipped, "additional finding"))
	}
	if len(r.Rebuild) > 0 {
		fmt.Fprintf(&b, "Preview same-slot rebuilds with arise --pretend --oneshot --complete-graph %s\n", strings.Join(r.Rebuild, " "))
	}
	for _, cpv := range r.Unavailable {
		fmt.Fprintf(&b, "No visible same-slot source for %s. Check masks, keywords and repository state.\n", cpv)
	}
	fmt.Fprintln(&b, r.Scope)
	_, err := io.WriteString(w, b.String())
	return err
}

func writeProviderGaps(out *strings.Builder, groups []planvalidate.ProviderFlagGap, detail bool) {
	if len(groups) == 0 {
		return
	}
	out.WriteString("\nCheck installed provider metadata\n")
	for _, g := range groups {
		fmt.Fprintf(out, "  %s  |  %s affecting %s\n", reportText(g.Provider), reportCount(g.Findings, "finding"), reportCount(len(g.Consumers), "package"))
		flags := reportText(strings.Join(g.Flags, " "))
		if !detail && len(g.Flags) > 4 {
			flags = fmt.Sprintf("%s and %d more (use --verbose for all)", reportText(strings.Join(g.Flags[:4], " ")), len(g.Flags)-4)
		}
		fmt.Fprintf(out, "    Enabled in USE but absent from %s: %s\n", g.Declaration, flags)
		writeConsumers(out, g.Consumers, detail)
		if llvmPackage(g.Provider) {
			out.WriteString("    Run arise doctor llvm to check compiler targets separately.\n")
		}
	}
	out.WriteString("Verify the original build before restoring declarations. Metadata alone cannot enable a feature.\n")
}

func llvmPackage(cpv string) bool {
	category, name, _, err := atom.SplitCPV(cpv)
	return err == nil && llvmtargets.Applies(category, name)
}

func writeProviderConflicts(out *strings.Builder, groups []planvalidate.ProviderConflict, detail bool) {
	if len(groups) == 0 {
		return
	}
	out.WriteString("\nInstalled providers outside recorded requirements\n")
	for _, g := range groups {
		fmt.Fprintf(out, "  %s  |  %s affecting %s\n", reportText(g.Provider), reportCount(g.Findings, "finding"), reportCount(len(g.Consumers), "package"))
		if n := g.Reasons["version"]; n > 0 {
			fmt.Fprintf(out, "    No matching installed version for %s.\n", reportCount(n, "requirement"))
		}
		if len(g.Subslots) > 0 {
			fmt.Fprintf(out, "    Required slot/subslot bindings  %s\n", reportText(strings.Join(g.Subslots, ", ")))
		}
		if len(g.Flags) > 0 {
			label := "Undeclared or disabled USE flags"
			if g.Reasons["disabled"] == 0 {
				label = "Undeclared USE flags"
			} else if g.Reasons["undeclared"] == 0 {
				label = "Disabled USE flags"
			}
			fmt.Fprintf(out, "    %s  %s\n", label, reportText(strings.Join(g.Flags, " ")))
		}
		if detail || len(g.Installed) == 1 {
			fmt.Fprintf(out, "    Installed  %s\n", reportText(strings.Join(g.Installed, ", ")))
		}
		writeConsumers(out, g.Consumers, detail)
	}
	out.WriteString("Check the affected consumers and alternatives before changing a provider.\n\n")
}

func writeConsumers(out *strings.Builder, consumers []string, detail bool) {
	if len(consumers) == 0 {
		return
	}
	show := len(consumers)
	if !detail {
		show = min(show, 2)
	}
	fmt.Fprintf(out, "    Required by  %s", reportText(strings.Join(consumers[:show], ", ")))
	if n := len(consumers) - show; n > 0 {
		fmt.Fprintf(out, " and %d more (use --verbose for all)", n)
	}
	out.WriteByte('\n')
}
