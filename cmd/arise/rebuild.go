package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/eapi"
	"github.com/airencracken/arise/internal/ebuild"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/preserved"
	"github.com/airencracken/arise/internal/vdb"
)

type preservedRepair struct {
	Package   string   `json:"package"`
	Action    string   `json:"action"`
	Reason    string   `json:"reason"`
	Command   string   `json:"plan_command,omitempty"`
	Consumers []string `json:"elf_consumers,omitempty"`
	Closure   []string `json:"removal_closure,omitempty"`
}

func runPreservedRebuild() {
	if *jsonOutput && !*pretend {
		fmt.Fprintln(os.Stderr, "preserved-rebuild: --json requires --pretend")
		os.Exit(1)
	}
	if *pretend && !*jsonOutput {
		fmt.Println("(pretend mode: no actions will be performed)")
	}

	if !*jsonOutput {
		fmt.Println("Scanning for preserved-rebuild packages...")
	}

	reasons, err := preserved.RebuildReasons(commandRootPath("/"), *vdbDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "preserved-rebuild: %v\n", err)
		os.Exit(1)
	}

	packages := uniqueRebuildPackages(reasons)
	repairs := unavailablePreservedRepairs(packages)
	if *jsonOutput {
		document := map[string]any{"schema": 1, "operation": "preserved-rebuild-scan", "complete": true, "packages": packages, "reasons": reasons, "repair_proposals": repairs}
		if err := json.NewEncoder(os.Stdout).Encode(document); err != nil {
			fmt.Fprintf(os.Stderr, "preserved-rebuild: encode JSON: %v\n", err)
			os.Exit(1)
		}
		return
	}
	if len(packages) == 0 {
		fmt.Println("No packages need to be rebuilt (no broken preserved links).")
		return
	}

	fmt.Printf("\nThe following %d package(s) need to be rebuilt:\n", len(packages))
	for _, pkg := range packages {
		fmt.Printf("  %s\n", pkg)
	}
	if len(repairs) > 0 {
		fmt.Println("\nUnavailable preserved consumers require an explicit repair before rebuilding:")
		for _, repair := range repairs {
			fmt.Printf("  %s: %s\n", repair.Package, repair.Reason)
			if repair.Command != "" {
				fmt.Printf("    verify and freeze removal: %s\n", repair.Command)
			} else if len(repair.Consumers) > 0 {
				fmt.Printf("    removal blocked by ELF consumers: %s\n", strings.Join(repair.Consumers, ", "))
			}
		}
		fmt.Println("Removal remains disabled until the verified plan SHA-256 is explicitly approved.")
	}

	if *pretend {
		return
	}
	fmt.Fprintln(os.Stderr, unsupportedRebuildMessage("preserved-rebuild"))
	os.Exit(1)
}

func unavailablePreservedRepairs(packages []string) []preservedRepair {
	var repairs []preservedRepair
	for _, installedCPV := range packages {
		category, packageName, version, err := metadata.ParseCPV(installedCPV)
		if err != nil || version == "" {
			continue
		}
		slot, err := preservedInstalledSlot(installedCPV)
		if err != nil || repositoryHasSlot(category, packageName, slot) {
			continue
		}
		exact := "=" + installedCPV
		consumers, consumerErr := preserved.ReverseELFConsumers(*vdbDir, installedCPV)
		if consumerErr != nil {
			repairs = append(repairs, preservedRepair{Package: installedCPV, Action: "inspection-required", Reason: consumerErr.Error()})
			continue
		}
		if len(consumers) > 0 {
			closure, closureErr := preserved.ReverseELFRemovalClosure(*vdbDir, installedCPV)
			if closureErr == nil && removableUnavailableClosure(closure) {
				targets := make([]string, 0, len(closure))
				for _, cpv := range closure {
					targets = append(targets, "="+cpv)
				}
				repairs = append(repairs, preservedRepair{
					Package: installedCPV, Action: "evaluate-removal-closure",
					Reason:    "no ebuild for the installed slot and all native ELF consumers are unselected and unavailable",
					Consumers: consumers, Closure: closure,
					Command: "arise --pretend --json uninstall " + strings.Join(targets, " "),
				})
				continue
			}
			repairs = append(repairs, preservedRepair{
				Package: installedCPV, Action: "replacement-required",
				Reason: "removing the unavailable slot would break installed ELF consumers", Consumers: consumers,
			})
			continue
		}
		repairs = append(repairs, preservedRepair{
			Package: installedCPV,
			Action:  "evaluate-removal",
			Reason:  "installed preserved-library consumer has no supported ebuild for its installed slot",
			Command: "arise --pretend --json uninstall " + exact,
		})
	}
	sort.Slice(repairs, func(i, j int) bool { return strings.Compare(repairs[i].Package, repairs[j].Package) < 0 })
	return repairs
}

func removableUnavailableClosure(closure []string) bool {
	worldData, err := os.ReadFile(*worldFile)
	if err != nil {
		return false
	}
	selected := make(map[string]bool)
	for _, line := range strings.Split(string(worldData), "\n") {
		selected[strings.TrimSpace(line)] = true
	}
	for _, cpv := range closure {
		category, packageName, _, err := metadata.ParseCPV(cpv)
		if err != nil || selected[category+"/"+packageName] {
			return false
		}
		installedSlot, err := preservedInstalledSlot(cpv)
		if err != nil {
			return false
		}
		if repositoryHasSlot(category, packageName, installedSlot) {
			return false
		}
	}
	return true
}

func preservedInstalledSlot(cpv string) (string, error) {
	dir := filepath.Join(*vdbDir, filepath.FromSlash(cpv))
	if err := vdb.RequireKnownEAPI(dir); err != nil {
		return "", err
	}
	raw, err := os.ReadFile(filepath.Join(dir, "SLOT"))
	if err != nil {
		return "", err
	}
	value := strings.TrimSpace(string(raw))
	if err := atom.ValidateSlot(value); err != nil {
		return "", err
	}
	slot, _, _ := strings.Cut(value, "/")
	return slot, nil
}

// Inspect headers before using SLOT. Unverified cache data can belong to
// an older ebuild, so an inconclusive static parse withholds removal advice.
func repositoryHasSlot(category, packageName, installedSlot string) bool {
	patterns := []string{filepath.Join(*repoPath, category, packageName, "*.ebuild"), filepath.Join("/var/db/repos", "*", category, packageName, "*.ebuild")}
	seen := make(map[string]bool)
	for _, pattern := range patterns {
		matches, _ := filepath.Glob(pattern)
		for _, path := range matches {
			if seen[path] {
				continue
			}
			seen[path] = true
			if st, err := os.Stat(path); err != nil || !st.Mode().IsRegular() {
				return true
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return true
			}
			source := string(data)
			if !eapi.Lookup(ebuild.HeaderEAPI(source)).Executable {
				continue
			}
			parsed, err := ebuild.ParseSource(path, source)
			if err != nil {
				return true
			}
			raw, ok := parsed.Variables["SLOT"]
			if !ok {
				return true
			}
			slot := strings.SplitN(strings.Trim(strings.TrimSpace(raw), "\"'"), "/", 2)[0]
			if atom.ValidateSlot(slot) != nil {
				return true
			}
			if slot == installedSlot {
				return true
			}
		}
	}
	return false
}

func uniqueRebuildPackages(reasons []preserved.RebuildReason) []string {
	seen := make(map[string]bool)
	packages := make([]string, 0)
	for _, reason := range reasons {
		if !seen[reason.Package] {
			seen[reason.Package] = true
			packages = append(packages, reason.Package)
		}
	}
	return packages
}

func runRevdepRebuild() {
	if *pretend && !*jsonOutput {
		fmt.Println("(pretend mode: no actions will be performed)")
	}

	if !*jsonOutput {
		fmt.Println("Scanning for broken reverse dependencies...")
	}

	packages, err := preserved.RevdepRebuild(commandRootPath("/"), *vdbDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "revdep-rebuild: %v\n", err)
		os.Exit(1)
	}

	if *jsonOutput {
		var rows []resultFields
		for _, pkg := range packages {
			rows = append(rows, resultFields{"package": pkg})
		}
		mustEmitResults("revdep-rebuild", "preview", rows)
		return
	}
	if len(packages) == 0 {
		fmt.Println("No packages with broken dependencies found.")
		return
	}

	fmt.Printf("\nThe following %d package(s) have broken dependencies:\n", len(packages))
	for _, pkg := range packages {
		fmt.Printf("  %s\n", pkg)
	}

	if *pretend {
		return
	}
	fmt.Fprintln(os.Stderr, unsupportedRebuildMessage("revdep-rebuild"))
	os.Exit(1)
}

func unsupportedRebuildMessage(command string) string {
	return fmt.Sprintf("arise: %s execution is experimental and unavailable; rerun with --pretend (live rebuild remains gated on the P4/P6 transaction engine)", command)
}
