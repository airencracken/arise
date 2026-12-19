package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/executor"
	"github.com/airencracken/arise/internal/mergehistory"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/transactionlog"
)

// Optional history never cancels package work or substitutes for a checkpoint.
func beginHistory(operation string, total int) *transactionlog.Log {
	l, err := transactionlog.Begin(commandEnv("ROOT", "/"), targetPrefix(), operation, total)
	if err != nil {
		fmt.Fprintf(os.Stderr, "arise: warning: cannot record transaction history: %v\n", err)
	}
	return l
}

func beginInstallHistory(cfg resolve.ResolveConfig, total int) *transactionlog.Log {
	switch {
	case cfg.BuildPkgOnly:
		return nil
	case cfg.Resume:
		return beginHistory("resume", total)
	case cfg.Update:
		return beginHistory("update", total)
	default:
		return beginHistory("install", total)
	}
}

func finishHistory(l *transactionlog.Log, err error) {
	status := "completed"
	if executor.OnlyCanceled(err) {
		status = "interrupted"
	} else if err != nil {
		status = "failed"
	}
	if logErr := l.Finish(status); logErr != nil {
		fmt.Fprintf(os.Stderr, "arise: warning: transaction history is incomplete: %v\n", logErr)
	}
}

func transactionMatches(tx *transactionlog.Transaction, patterns []string) bool {
	if len(patterns) == 0 {
		return true
	}
	for _, pkg := range tx.Packages {
		if matchesHistoryPackage(pkg.CPV, patterns) {
			return true
		}
	}
	return false
}

func matchesHistoryPackage(cpv string, patterns []string) bool {
	category, name, _, _ := atom.SplitCPV(cpv)
	return historyMatches(mergehistory.Event{Package: category + "/" + name, CPV: cpv}, patterns)
}

func writeTransactions(ctx context.Context, w io.Writer, logs, patterns []string, from, to time.Time, loc *time.Location, limit int, machine, detail bool) error {
	report, err := transactionlog.Read(ctx, commandEnv("ROOT", "/"), targetPrefix(), logs)
	if err != nil {
		return err
	}
	rows := report.Transactions[:0]
	for _, tx := range report.Transactions {
		if !from.IsZero() && tx.Started.Before(from) || !to.IsZero() && !tx.Started.Before(to) {
			continue
		}
		if transactionMatches(tx, patterns) {
			rows = append(rows, tx)
		}
	}
	report.Matched = len(rows)
	if limit > 0 && len(rows) > limit {
		rows = rows[:limit]
	}
	report.Transactions = rows
	if machine {
		return json.NewEncoder(w).Encode(report)
	}
	var out bytes.Buffer
	if len(rows) == 0 {
		fmt.Fprintln(&out, "No matching Arise transactions. Use arise history for Portage-compatible package timings.")
	}
	for _, tx := range rows {
		fmt.Fprintf(&out, "%s  %s  |  %s  |  %d of %d completed", tx.Started.In(loc).Format("2006-01-02 15:04:05 MST"), tx.Operation, tx.Status, tx.Completed, tx.Total)
		if tx.Finished != nil {
			fmt.Fprintf(&out, "  |  %s", historyDuration(int64(tx.Finished.Sub(tx.Started).Seconds())))
		}
		fmt.Fprintln(&out)
		if detail {
			fmt.Fprintf(&out, "  Transaction %s\n", tx.ID)
		}
		shown := 0
		for _, pkg := range tx.Packages {
			if !detail && shown >= 3 && pkg.Completed != nil && (len(patterns) == 0 || !matchesHistoryPackage(pkg.CPV, patterns)) {
				continue
			}
			shown++
			fmt.Fprintf(&out, "  %s %s", pkg.Action, pkg.CPV)
			if pkg.Completed == nil {
				fmt.Fprint(&out, "  (completion not recorded)")
			} else {
				if pkg.MergeType != "" {
					fmt.Fprintf(&out, "  (%s, %s)", pkg.MergeType, transactionDuration(pkg))
				}
				if detail && pkg.CompileMillis != nil {
					fmt.Fprintf(&out, "  (src_compile %s)", time.Duration(*pkg.CompileMillis)*time.Millisecond)
				}
			}
			fmt.Fprintln(&out)
		}
		if shown < len(tx.Packages) {
			fmt.Fprintf(&out, "  %d more. Use --verbose for all packages.\n", len(tx.Packages)-shown)
		}
		if tx.Status != "completed" {
			fmt.Fprintln(&out, "  Check for running work, then use arise doctor health before retrying.")
		}
	}
	if report.Malformed > 0 {
		fmt.Fprintf(&out, "Skipped %d incomplete or invalid transaction log lines. Check rotated logs.\n", report.Malformed)
	}
	_, err = out.WriteTo(w)
	return err
}

func transactionDuration(pkg transactionlog.Package) string {
	d := pkg.Completed.Sub(pkg.Started)
	if d < 0 {
		return "unknown duration"
	}
	if d < time.Second {
		return "under 1 second"
	}
	return historyDuration(int64(d.Round(time.Second) / time.Second))
}
