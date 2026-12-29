package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/journal"
)

type journalContext struct {
	journal.Summary
	updated         time.Time
	packages, paths []string
}

// Old journals record filesystem snapshots, not the command or its intent.
// Only identify packages from installed database paths.
func describeJournal(j *journal.Journal, vdb string, verbose bool) journalContext {
	row := journalContext{Summary: j.Summary(), updated: j.Updated()}
	dir, err := filepath.Rel(row.Root, vdb)
	if err != nil || !filepath.IsLocal(dir) {
		dir = "var/db/pkg"
	}
	seen := make(map[string]bool)
	for path := range j.Paths {
		if verbose || len(row.paths) < 2 {
			row.paths = append(row.paths, path)
		}
		rest, ok := strings.CutPrefix(path, dir+"/")
		if !ok {
			continue
		}
		category, rest, ok := strings.Cut(rest, "/")
		if !ok {
			continue
		}
		pkg, _, _ := strings.Cut(rest, "/")
		cpv := category + "/" + pkg
		if seen[cpv] {
			continue
		}
		seen[cpv] = true
		if _, _, version, err := atom.SplitCPV(cpv); err == nil && version != "" {
			row.packages = append(row.packages, cpv)
		}
	}
	slices.Sort(row.packages)
	return row
}

func writeJournalContext(w io.Writer, row journalContext, verbose bool) {
	if len(row.packages) > 0 {
		fmt.Fprintf(w, "  Package records  %s\n", reportText(strings.Join(row.packages, ", ")))
	}
	fmt.Fprintf(w, "  %s under %s", reportCount(row.Entries, "recorded path"), reportText(row.Root))
	if !row.updated.IsZero() {
		fmt.Fprintf(w, "  |  Journal updated %s", row.updated.Local().Format("2006-01-02 15:04 MST"))
	}
	fmt.Fprintln(w)
	if verbose || len(row.packages) == 0 {
		for _, path := range row.paths {
			fmt.Fprintf(w, "    %s\n", reportText(path))
		}
		if n := row.Entries - len(row.paths); n > 0 {
			fmt.Fprintf(w, "    and %s more\n", formatIndexCount(n))
		}
	}
}

func writeRecoveryStatus(w io.Writer, base, vdb string, verbose bool) error {
	var rows []journalContext
	active := 0
	if err := journal.Visit(base, func(j *journal.Journal) {
		rows = append(rows, describeJournal(j, vdb, verbose))
		if j.Status() == "active" {
			active++
		}
	}); err != nil {
		if errors.Is(err, os.ErrPermission) {
			return fmt.Errorf("cannot inspect the recovery journals in %s. Run arise recover status as the account that performed the operation, with the same root and journal directory. Keep the journals private. %w", reportText(base), err)
		}
		return err
	}
	if len(rows) == 0 {
		_, err := fmt.Fprintln(w, "No operation journals found.")
		return err
	}
	slices.SortStableFunc(rows, func(a, b journalContext) int {
		if (a.Status == "active") != (b.Status == "active") {
			if a.Status == "active" {
				return -1
			}
			return 1
		}
		return b.updated.Compare(a.updated)
	})
	var out strings.Builder
	if active == 0 {
		out.WriteString("No active journals. No rollback needed.\n")
	} else {
		fmt.Fprintf(&out, "%s. Let any running operation finish.\nOnly preview a rollback if the operation stopped before it finished.\n", reportCount(active, "active journal"))
	}
	labels := map[string]string{"active": "Active", "committed": "Completed (committed)", "rolled-back": "Rolled back"}
	const recentFinished = 3
	if !verbose && len(rows) > active+recentFinished {
		hidden := len(rows) - active - recentFinished
		fmt.Fprintf(&out, "Showing the %d most recent finished operations. Use arise --json recover status to include %s.\n", recentFinished, reportCount(hidden, "older journal"))
		rows = rows[:active+recentFinished]
	}
	for _, row := range rows {
		label := labels[row.Status]
		fmt.Fprintf(&out, "\n%s  |  %s\n", label, reportText(row.ID))
		writeJournalContext(&out, row, verbose)
		if row.Status == "active" {
			fmt.Fprintf(&out, "  Use the original root and journal directory to preview the rollback.\n    %s\n", journal.RollbackPreviewCommand(row.ID))
		}
	}
	if !verbose {
		out.WriteString("\nRun arise --verbose recover status to list every journal and recorded path.\n")
	}
	_, err := io.WriteString(w, out.String())
	return err
}
