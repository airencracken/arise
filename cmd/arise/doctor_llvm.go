package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/llvmtargets"
	"github.com/airencracken/arise/internal/vdb"
)

type llvmReport struct {
	Schema   int          `json:"schema"`
	Checked  []string     `json:"checked"`
	Findings []vdbFinding `json:"findings"`
	Rebuild  []string     `json:"rebuild_preview_targets,omitempty"`
}

func runLLVMDoctor(w io.Writer, root, db string, machine bool) int {
	pkgs, issues, err := vdb.ScanWithIssues(commandContext, db, false)
	if err != nil {
		fmt.Fprintf(os.Stderr, "doctor llvm: %v\n", err)
		return 1
	}
	report := llvmReport{Schema: 1, Checked: []string{}, Findings: []vdbFinding{}}
	for _, issue := range issues {
		report.Findings = append(report.Findings, vdbFinding{string(issue.Code), issue.Path, issue.Message})
	}
	for _, pkg := range pkgs {
		if !llvmtargets.Applies(pkg.Category, pkg.Package) {
			continue
		}
		report.Checked = append(report.Checked, pkg.CPV())
		if err := llvmtargets.Check(root, pkg.Package, pkg.Slot, pkg.Use); err != nil {
			report.Findings = append(report.Findings, vdbFinding{"llvm_targets", pkg.CPV(), err.Error()})
			var mismatch *llvmtargets.TargetMismatch
			if errors.As(err, &mismatch) {
				report.Rebuild = append(report.Rebuild, pkg.CP()+":"+pkg.Slot)
			}
		}
	}
	slices.Sort(report.Rebuild)
	report.Rebuild = slices.Compact(report.Rebuild)
	if machine {
		if err := json.NewEncoder(w).Encode(report); err != nil {
			fmt.Fprintf(os.Stderr, "doctor llvm: %v\n", err)
			return 1
		}
	} else {
		fmt.Fprintf(w, "Checked %d LLVM and Clang packages.\n", len(report.Checked))
		for _, issue := range report.Findings {
			fmt.Fprintf(w, "%s: %s\n", reportText(issue.Path), reportText(issue.Message))
		}
		if len(report.Rebuild) > 0 {
			fmt.Fprintln(w, "Check LLVM_TARGETS and source availability on the affected system. Restoring metadata cannot add missing backends.")
			fmt.Fprintf(w, "Preview a rebuild with arise --pretend --oneshot %s\n", strings.Join(report.Rebuild, " "))
		}
	}
	if len(report.Findings) > 0 {
		return 1
	}
	return 0
}
