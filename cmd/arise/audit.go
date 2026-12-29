package main

import (
	"fmt"
	"os"
	"time"

	"github.com/airencracken/arise/internal/audit"
)

func runAudit(args []string, repoDir string) {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "Usage: arise audit <cleanup|dependencies|plan|world|binary|python|perl> [options]")
		os.Exit(1)
	}

	auditType := args[0]
	auditArgs := args[1:]
	if auditType == "cleanup" || auditType == "dependencies" {
		if err := auditCleanup(commandContext, auditType, auditArgs); err != nil {
			fmt.Fprintf(os.Stderr, "audit %s: %v\n", auditType, err)
			os.Exit(1)
		}
		return
	}
	if auditType == "plan" {
		if code := runPlanAudit(commandContext, auditArgs, os.Stdout, os.Stderr); code != 0 {
			os.Exit(code)
		}
		return
	}
	if auditType == "binary" {
		if code := runBinaryAudit(commandContext, auditArgs, os.Stdout, os.Stderr); code != 0 {
			os.Exit(code)
		}
		return
	}
	if auditType == "world" {
		if code := runWorldAudit(commandContext, auditArgs, os.Stdout, os.Stderr, time.Now()); code != 0 {
			os.Exit(code)
		}
		return
	}

	fix := false
	dryRun := *pretend
	jobs := 0

	for i := 0; i < len(auditArgs); i++ {
		switch auditArgs[i] {
		case "--fix":
			fix = true
		case "--pretend":
			dryRun = true
		case "--jobs":
			if i+1 < len(auditArgs) {
				fmt.Sscanf(auditArgs[i+1], "%d", &jobs)
				i++
			}
		}
	}

	vdbPath := *vdbDir

	var results []audit.VdbAuditResult
	var err error

	switch auditType {
	case "python":
		results, err = audit.AuditPython(vdbPath)
	case "perl":
		results, err = audit.AuditPerl(vdbPath)
	default:
		fmt.Fprintf(os.Stderr, "audit: unknown subcommand %q. Expected plan, world, binary, python, or perl\n", auditType)
		os.Exit(1)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "audit %s: %v\n", auditType, err)
		os.Exit(1)
	}

	if *jsonOutput {
		if fix && !dryRun {
			fmt.Fprintln(os.Stderr, "audit --fix: --json requires --pretend")
			os.Exit(2)
		}
		var rows []resultFields
		for _, r := range results {
			row := resultFields{"package_path": r.PackagePath, "old_versions": nonNilRows(r.OldVersions), "affected_contents": nonNilRows(r.AffectedContents)}
			if fix {
				row["rebuild"] = nonNilRows(vdbPathToAtoms(r.PackagePath))
			}
			rows = append(rows, row)
		}
		mustEmitResults("audit", auditType, rows)
		return
	}
	if len(results) == 0 {
		fmt.Printf("No outdated %s paths found.\n", auditType)
		return
	}

	var packages []string
	for _, r := range results {
		fmt.Printf("\nPackage: %s\n", r.PackagePath)
		fmt.Printf("  Old versions: %v\n", r.OldVersions)
		for _, c := range r.AffectedContents {
			fmt.Printf("    %s\n", c)
		}
		if fix {
			atoms := vdbPathToAtoms(r.PackagePath)
			packages = append(packages, atoms...)
		}
	}

	if fix {
		fmt.Printf("\nRebuilding %d packages...\n", len(packages))
		_ = jobs // retained for CLI compatibility while execution is gated
		if dryRun {
			fmt.Println("(pretend mode: would rebuild these packages)")
			return
		}
		fmt.Fprintln(os.Stderr, unsupportedRebuildMessage("audit --fix"))
		os.Exit(1)
	}
}
