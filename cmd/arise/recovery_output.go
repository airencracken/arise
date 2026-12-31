package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/airencracken/arise/internal/vdbrepair"
)

func reportCount(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return formatIndexCount(n) + " " + noun
}

// Preserve readable package names without letting a damaged record insert
// new lines or terminal controls into the report.
func reportText(value string) string {
	for _, r := range value {
		if !unicode.IsPrint(r) {
			return strconv.Quote(value)
		}
	}
	return value
}

type fieldRow struct {
	cpv    string
	fields []string
}

func writeFieldRows(out *strings.Builder, rows []fieldRow) {
	width := 0
	for _, row := range rows {
		width = max(width, len(row.cpv))
	}
	for _, row := range rows {
		slices.Sort(row.fields)
		fmt.Fprintf(out, "  %-*s  %s\n", min(width, 42), reportText(row.cpv), reportText(strings.Join(row.fields, ", ")))
	}
}

// Only dependency findings have a guaranteed category/package/file path.
// Preserve the original paths for unreadable directories and other issues.
func dependencyRows(findings []vdbFinding) ([]fieldRow, int) {
	var rows []fieldRow
	indexes := map[string]int{}
	count := 0
	for _, f := range findings {
		if f.Code != "invalid_dependency" {
			continue
		}
		dir := filepath.Dir(f.Path)
		i, ok := indexes[dir]
		if !ok {
			i = len(rows)
			indexes[dir] = i
			rows = append(rows, fieldRow{cpv: filepath.Base(filepath.Dir(dir)) + "/" + filepath.Base(dir)})
		}
		rows[i].fields = append(rows[i].fields, filepath.Base(f.Path))
		count++
	}
	return rows, count
}

func vdbSummary(r vdbReport, detail bool) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Installed database  |  %s checked\n", reportCount(r.Records, "record"))
	rows, n := dependencyRows(r.Findings)
	if n > 0 {
		fmt.Fprintf(&out, "\n%s in %s\n", reportCount(n, "invalid dependency field"), reportCount(len(rows), "package"))
		if !detail {
			writeFieldRows(&out, rows)
			out.WriteString("\nRun arise --verbose doctor vdb for paths, errors and rebuild candidates.\n")
		}
	}
	for _, f := range r.Findings {
		if f.Code == "invalid_dependency" && !detail {
			continue
		}
		fmt.Fprintf(&out, "  %s\n    %s\n", reportText(f.Path), reportText(f.Message))
	}
	switch {
	case len(r.Findings) > 0:
		out.WriteString("\nBefore repair, back up the installed database and check for interrupted work.\n  arise recover status\n  arise maintain merges --check\n")
		if n > 0 {
			out.WriteString("\nPreview repairs from a matching backup or a trusted repository snapshot.\n  arise maintain vdb --check --from-vdb DIR\n  arise maintain vdb --check --from-repo DIR\n")
		}
	case r.Records == 0:
		out.WriteString("No installed records found. Check ROOT and --vdb-dir.\n")
	default:
		out.WriteString("No invalid records found.\n")
	}
	if len(r.Rebuilds) > 0 {
		fmt.Fprintf(&out, "\nAdvisory  |  %s with older Arise build markers\n", reportCount(len(r.Rebuilds), "rebuild candidate"))
		if detail {
			for _, cpv := range r.Rebuilds {
				fmt.Fprintf(&out, "  %s\n", reportText(cpv))
			}
		} else if n == 0 {
			out.WriteString("Run arise --verbose doctor vdb for the package list.\n")
		}
	}
	return out.String()
}

func vdbRepairSummary(doc vdbrepair.Document, check, preview, detail bool) string {
	var out strings.Builder
	if len(doc.Actions) == 0 {
		return "No metadata repairs proposed. No files changed.\n"
	}
	label := "Applying metadata repairs"
	if check {
		label = "Metadata check (read-only)"
	} else if preview {
		label = "Repair preview (no changes made)"
	}
	var rows []fieldRow
	total := 0
	for _, a := range doc.Actions {
		fields := make([]string, 0, len(a.Files))
		for key := range a.Files {
			fields = append(fields, key)
		}
		total += len(fields)
		rows = append(rows, fieldRow{a.CPV, fields})
	}
	fmt.Fprintf(&out, "%s\n%s across %s\n", label, reportCount(total, "field"), reportCount(len(rows), "package"))
	if doc.Backup != "" {
		fmt.Fprintf(&out, "Backup      %s\n", reportText(doc.Backup))
	} else {
		fmt.Fprintf(&out, "Repository  %s\n", reportText(doc.Repo))
	}
	out.WriteString("\n")
	if detail {
		for _, a := range doc.Actions {
			fmt.Fprintf(&out, "  %s\n", reportText(a.CPV))
			for _, reason := range a.Reasons {
				fmt.Fprintf(&out, "    %s\n", reportText(reason))
			}
		}
	} else {
		writeFieldRows(&out, rows)
		if check || preview {
			out.WriteString("\nUse --verbose for reasons or --json for the proposed values.\n")
		}
	}
	if doc.Warning != "" {
		fmt.Fprintf(&out, "\n%s\n", reportText(doc.Warning))
	}
	fmt.Fprintf(&out, "\nPlan SHA-256\n  %s\n", doc.PlanSHA256)
	return out.String()
}

var rescueAreas = map[string]string{
	"journal": "Operation journals", "checkpoint": "Arise checkpoint", "config": "Protected configuration", "storage": "Build space",
	"vdb": "Installed database", "portage": "Portage queue", "llvm": "LLVM targets", "python": "Python runtime", "launcher": "Runtime files",
	"kernel-source": "Kernel self-tests", "elf": "ELF files", "unreadable": "Unreadable files", "linkage": "Library providers", "deps": "Installed dependencies",
}

func rescueSummary(r rescueReport, detail bool) string {
	return r.summary(detail, r.prefix == "")
}

func (r rescueReport) summary(detail, suggestPlan bool) string {
	var out strings.Builder
	fmt.Fprintf(&out, "Rescue check  |  %s  |  %s\n", reportCount(r.Records, "installed record"), reportCount(len(r.Findings), "finding"))
	if r.ERoot != "" && (r.ERoot != "/" || r.VDBPath != "/var/db/pkg") {
		fmt.Fprintf(&out, "Target %q  |  Installed database %q\n", r.ERoot, r.VDBPath)
	}
	if r.prefix != "" {
		fmt.Fprintf(&out, "Gentoo Prefix %q. Paths in package checks are relative to the Prefix. Keep ROOT and EPREFIX set for follow-up commands.\n", r.prefix)
	}
	order, groups := r.groupedFindings()
	switch {
	case !r.DependenciesChecked:
		next := "arise doctor vdb"
		if issues := groups["vdb"]; len(issues) > 0 && issues[0].Next != "" {
			next = issues[0].Next
		}
		fmt.Fprintf(&out, "Start with %s. Dependency checks were skipped until the installed database is readable.\n", reportText(next))
	case len(groups["portage"]) > 0:
		out.WriteString("Review pending work with arise doctor portage before planning repairs.\n")
	case len(r.Findings) == 0:
		out.WriteString("No problems found by these checks. Installed programs were not run.\n")
	case r.manualOnly():
		out.WriteString("Review the files below before deciding whether to rebuild anything.\n")
	case suggestPlan:
		out.WriteString("Preview repairs with arise rescue plan. No packages will be changed.\n")
	}
	for _, key := range order {
		writeRescueGroup(&out, key, groups[key], detail)
	}
	writeProviderGaps(&out, r.FlagGaps, detail)
	writeProviderConflicts(&out, r.ProviderConflicts, detail)
	if !detail && len(order) < len(r.Findings) {
		out.WriteString("\nShowing one example per group. Run arise --verbose doctor rescue for all findings.\n")
	}
	return out.String()
}

func (r rescueReport) groupedFindings() ([]string, map[string][]rescueFinding) {
	groups := map[string][]rescueFinding{}
	var order []string
	for _, f := range r.Findings {
		if len(groups[f.Area]) == 0 {
			order = append(order, f.Area)
		}
		groups[f.Area] = append(groups[f.Area], f)
	}
	return order, groups
}

func writeRescueGroup(out *strings.Builder, key string, items []rescueFinding, detail bool) {
	label := rescueAreas[key]
	if label == "" {
		label = reportText(key)
	}
	fmt.Fprintf(out, "\n%s (%s)\n", label, reportCount(len(items), "finding"))
	switch key {
	case "unreadable":
		out.WriteString("  Arise could not read these files. Check permissions before treating them as missing.\n")
	case "kernel-source":
		out.WriteString("  These are test files in the kernel sources. Check the source tree before rebuilding.\n")
	}
	if !detail {
		items = items[:1]
	}
	for _, f := range items {
		problem := f.Problem
		if !detail && (key == "elf" || key == "unreadable" || key == "kernel-source") {
			// os.PathError repeats the path and includes the syscall name.
			if path, raw, ok := strings.Cut(problem, " (openat "); ok {
				if reason, ok := strings.CutPrefix(raw, strings.TrimPrefix(path, "/")+": "); ok {
					problem = path + " (" + reason
				}
			}
		}
		fmt.Fprintf(out, "  %s\n    %s\n    Try %s\n", reportText(f.Subject), reportText(problem), reportText(f.Next))
	}
}
