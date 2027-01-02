package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/configdoctor"
	"github.com/airencracken/arise/internal/graph"
	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/portage"
)

func runDoctor(args []string, dbPath string) int {
	if len(args) == 1 && systemArea(args[0]) {
		if err := writeSystemReport(os.Stdout, args[0], *jsonOutput); err != nil {
			fmt.Fprintln(os.Stderr, "doctor", args[0], err)
			return 1
		}
		return 0
	}
	if len(args) == 1 && args[0] == "health" {
		return runHealthDoctor(os.Stdout, os.Stderr)
	}
	if len(args) == 1 && args[0] == "linkage" {
		return runLinkageDoctor()
	}
	if len(args) == 1 && args[0] == "portage" {
		return runPortageDoctor(os.Stdout, commandStatePath("/"), *jsonOutput)
	}
	if len(args) == 1 && args[0] == "rescue" {
		return runRescueDoctor(os.Stdout, commandStatePath("/"), *vdbDir, *jsonOutput)
	}
	if len(args) > 0 && args[0] == "deps" {
		return runDoctorDeps(args[1:], dbPath)
	}
	if len(args) == 1 && args[0] == "llvm" {
		return runLLVMDoctor(os.Stdout, commandStatePath("/"), *vdbDir, *jsonOutput)
	}
	if len(args) == 1 && args[0] == "storage" {
		return runStorageDoctor()
	}
	if len(args) == 1 && args[0] == "vdb" {
		report, err := diagnoseVDB(commandContext, *vdbDir)
		if err == nil {
			err = writeVDBReport(os.Stdout, report, *jsonOutput)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "doctor vdb: %v\n", err)
			return 1
		}
		if len(report.Findings) != 0 {
			return 1
		}
		return 0
	}
	if len(args) != 1 || (args[0] != "package-use" && args[0] != "package-policy" && args[0] != "world" && args[0] != "all") {
		fmt.Fprintln(os.Stderr, "doctor: expected health, network, graphics, session, rescue, portage, linkage, storage, vdb, deps, llvm, package-use, package-policy, world, or all")
		return 2
	}
	config, err := portage.LoadEffectiveConfig(*portageConfigRoot)
	if err != nil {
		fmt.Fprintf(os.Stderr, "doctor: load Portage configuration: %v\n", err)
		return 1
	}
	db, err := ingest.OpenReadOnlyDB(dbPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "doctor: open resolver index: %v\n", err)
		return 1
	}
	defer db.Close()
	state, err := graph.BuildFromState(db, *vdbDir, 0)
	if err != nil {
		fmt.Fprintf(os.Stderr, "doctor: build package state: %v\n", err)
		return 1
	}
	resolverGraph := state.ToResolveGraph()
	var worldEntries []string
	if args[0] == "world" || args[0] == "all" {
		selected, loadErr := newSetCatalog(config).expand("@selected")
		if loadErr != nil {
			fmt.Fprintf(os.Stderr, "doctor: load world set: %v\n", loadErr)
			return 1
		}
		worldEntries = selected
	}
	var report configdoctor.Report
	switch args[0] {
	case "package-use":
		report = configdoctor.PackageUse(config, resolverGraph)
	case "package-policy":
		report = configdoctor.PackagePolicy(config, resolverGraph)
	case "world":
		report = configdoctor.WorldTargets(worldEntries, resolverGraph)
	default:
		report = configdoctor.All(config, resolverGraph, worldEntries)
	}
	if err := writeDoctorReport(os.Stdout, report, config, *jsonOutput); err != nil {
		fmt.Fprintf(os.Stderr, "doctor: write report: %v\n", err)
		return 1
	}
	return 0
}

func writeDoctorReport(writer io.Writer, report configdoctor.Report, config *portage.Config, jsonOutput bool) error {
	if jsonOutput {
		encoder := json.NewEncoder(writer)
		encoder.SetIndent("", "  ")
		return encoder.Encode(report)
	}
	if len(report.Findings) == 0 {
		_, err := fmt.Fprintln(writer, "No configuration findings.")
		return err
	}
	type group struct{ family, severity, kind, message string }
	var order []group
	groups := map[group][]configdoctor.Finding{}
	var errors, inherited int
	for _, f := range report.Findings {
		family := f.Family
		if family == "package.mask" && config != nil && f.Rule > 0 && f.Rule <= len(config.PackageMaskRules) {
			source := config.PackageMaskRules[f.Rule-1].Source
			if rel, err := filepath.Rel(*portageConfigRoot, source); source != "" && err == nil && !filepath.IsLocal(rel) {
				family = "Inherited package.mask"
				inherited++
			}
		}
		key := group{family, f.Severity, f.Kind, f.Message}
		if f.Severity == "error" {
			errors++
		}
		if len(groups[key]) == 0 {
			order = append(order, key)
		}
		groups[key] = append(groups[key], f)
	}
	var out strings.Builder
	fmt.Fprintf(&out, "Configuration  |  %s\n", reportCount(len(report.Findings), "finding"))
	if errors > 0 {
		fmt.Fprintf(&out, "Resolve %s first, then run arise doctor all again.\n", reportCount(errors, "error"))
	} else {
		out.WriteString("Review these settings before editing. A rule can be intentional even if it matches nothing today.\n")
	}
	if inherited > 0 {
		fmt.Fprintf(&out, "Masks outside %s account for %s. Check the profile and repository before changing local policy.\n", reportText(*portageConfigRoot), reportCount(inherited, "finding"))
	}
	sources := policySources{}
	hidden := 0
	priority := map[string]int{"error": 0, "warning": 1, "notice": 2}
	slices.SortStableFunc(order, func(a, b group) int {
		if d := cmp.Compare(priority[a.severity], priority[b.severity]); d != 0 {
			return d
		}
		if a.family != b.family {
			if a.family == "Inherited package.mask" {
				return 1
			}
			if b.family == "Inherited package.mask" {
				return -1
			}
		}
		return 0
	})
	for _, key := range order {
		level := key.severity
		items := groups[key]
		fmt.Fprintf(&out, "\n%s  |  %s\n", reportText(key.family), reportCount(len(items), reportText(level)))
		fmt.Fprintf(&out, "  %s\n", reportText(configMessage(key.kind, key.message)))
		if !*verbose && level != "error" && len(items) > 4 {
			hidden += len(items) - 4
			items = items[:4]
		}
		for _, f := range items {
			location := sources.location(config, f)
			if location == "" || *verbose {
				location += fmt.Sprintf(" (rule %d, %s)", f.Rule, reportText(f.Kind))
			}
			if f.Related != 0 {
				location += fmt.Sprintf("  |  related rule %d", f.Related)
			}
			name := f.Atom
			if f.Flag != "" {
				name += "  USE flag " + f.Flag
			}
			fmt.Fprintf(&out, "    %s  %s\n", reportText(name), location)
		}
		if n := len(groups[key]) - len(items); n > 0 {
			fmt.Fprintf(&out, "    and %d more\n", n)
		}
	}
	if hidden > 0 {
		out.WriteString("\nRun arise --verbose doctor all for the full list of rules.\n")
	}
	_, err := io.WriteString(writer, out.String())
	return err
}

// Effective rules can come from profiles, and the world set is sorted.
// Never treat an effective rule number as a physical line number.
type policySources map[string][]portage.ConfigLine

func (s policySources) location(config *portage.Config, f configdoctor.Finding) string {
	if config == nil || f.Rule < 1 {
		return ""
	}
	path := filepath.Join(*portageConfigRoot, f.Family)
	switch f.Family {
	case "package.mask":
		if f.Rule > len(config.PackageMaskRules) {
			return ""
		}
		rule := config.PackageMaskRules[f.Rule-1]
		if rule.Atom != f.Atom || rule.Source == "" {
			return ""
		}
		path = rule.Source
	case "world":
		path = *worldFile
	case "package.unmask":
		// These rules may be inherited, without source information.
		return ""
	case "package.use", "package.accept_keywords", "package.license", "package.env":
	default:
		return ""
	}
	lines, ok := s[path]
	if !ok {
		lines, _ = portage.ReadConfigLines(path)
		s[path] = lines
	}
	if f.Family != "world" && f.Family != "package.mask" {
		if f.Rule > len(lines) {
			return ""
		}
		lines = lines[f.Rule-1 : f.Rule]
	}
	var found string
	for _, line := range lines {
		if strings.Fields(line.Text)[0] != f.Atom {
			continue
		}
		if found != "" {
			return ""
		}
		found = fmt.Sprintf("%s:%d", reportText(line.Path), line.Number)
	}
	return found
}

func configMessage(kind, fallback string) string {
	switch kind {
	case "stale-atom", "obsolete-target":
		return "No installed or visible package has this name. Check for a rename or a missing repository."
	case "stale-version-atom", "obsolete-version-target":
		return "The package exists, but no installed or visible version matches this rule."
	case "unknown-use-flag":
		return "None of the matching versions declares this USE flag."
	default:
		return fallback
	}
}
