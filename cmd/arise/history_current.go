package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"path"
	"strings"
	"time"

	"github.com/airencracken/arise/internal/mergehistory"
)

type currentReport struct {
	Schema  string                 `json:"schema"`
	At      time.Time              `json:"as_of"`
	Jobs    []mergehistory.Current `json:"jobs"`
	Limited bool                   `json:"limited_process_access"`
}

func runHistoryCurrent(ctx context.Context, args []string, out, diag io.Writer, now time.Time, proc string) int {
	f := flag.NewFlagSet("history current", flag.ContinueOnError)
	f.SetOutput(diag)
	var logs historyPaths
	f.Var(&logs, "log", "Portage-compatible timing log (repeat oldest first)")
	var opts mergehistory.EstimateOptions
	f.BoolVar(&opts.Details, "details", false, "show timing statistics and time left among runs lasting this long")
	f.Func("within", "count comparable runs that finished in the next duration, e.g. 15m (implies --details)", func(value string) error {
		d, err := time.ParseDuration(value)
		if err != nil || d <= 0 || d%time.Second != 0 {
			return fmt.Errorf("expected a positive duration in whole seconds, e.g. 15m")
		}
		opts.WithinSeconds = int64(d / time.Second)
		return nil
	})
	interactive := f.Bool("tui", false, "watch current merges and recent completions (make tui)")
	machine := f.Bool("json", *jsonOutput, "emit versioned JSON")
	f.Usage = func() {
		fmt.Fprintln(diag, "Usage: arise history current [--tui] [--details] [--within DURATION] [--log FILE] [--json] [package|glob...]")
		fmt.Fprintln(diag, "Show active merges with open build logs, elapsed time, and estimated time left for each package.")
		f.PrintDefaults()
	}
	if err := f.Parse(args); err == flag.ErrHelp {
		return 0
	} else if err != nil {
		return 2
	}
	for _, p := range f.Args() {
		if _, err := path.Match(p, ""); err != nil {
			fmt.Fprintln(diag, "history current: invalid package glob")
			return 2
		}
	}
	if len(logs) == 0 {
		logs = historyPaths{*emergeLog}
	}
	if *interactive {
		if *machine {
			fmt.Fprintln(diag, "history current: choose --tui or --json")
			return 2
		}
		opts.Details = true
		return runMonitor(ctx, out, diag, proc, logs, f.Args(), opts)
	}
	events, err := mergehistory.Read(ctx, logs)
	if err != nil {
		fmt.Fprintln(diag, "history current:", err)
		return 1
	}
	jobs, limited, err := mergehistory.CurrentMerges(ctx, proc, events.Events, now, opts)
	if err != nil {
		fmt.Fprintln(diag, "history current:", err)
		return 1
	}
	r := currentReport{"arise.history-current.v1", now.UTC(), []mergehistory.Current{}, limited}
	for _, job := range jobs {
		if historyMatches(mergehistory.Event{CPV: job.CPV, Package: job.Package}, f.Args()) {
			r.Jobs = append(r.Jobs, job)
		}
	}
	if *machine {
		if err := json.NewEncoder(out).Encode(r); err != nil {
			fmt.Fprintln(diag, err)
			return 1
		}
	} else {
		r.write(out)
	}
	return 0
}

func (r currentReport) write(out io.Writer) {
	if len(r.Jobs) == 0 {
		fmt.Fprintln(out, "No active merges confirmed.")
	}
	for i, j := range r.Jobs {
		if i != 0 {
			fmt.Fprintln(out)
		}
		fmt.Fprint(out, "Currently merging")
		if j.Total > 0 {
			fmt.Fprintf(out, "  %d of %d", j.Position, j.Total)
		}
		subject := j.CPV
		if j.Repository != "" {
			subject += "::" + j.Repository
		}
		fmt.Fprintf(out, "\n  %s\n  Elapsed  %s\n", reportText(subject), historyDuration(j.Elapsed))
		if j.Root != "" && j.Root != "/" {
			fmt.Fprintln(out, "  Root     "+reportText(j.Root))
		}
		writeCurrentETA(out, r.At, j)
	}
	if r.Limited {
		fmt.Fprintln(out, "Some processes were hidden. Run as root for complete visibility.")
	}
}

func writeCurrentETA(out io.Writer, at time.Time, j mergehistory.Current) {
	switch {
	case j.Prediction == nil:
		fmt.Fprintln(out, "  ETA      No previous successful timing")
	case j.Overdue:
		fmt.Fprintln(out, "  ETA      Already past the historical median")
	default:
		fmt.Fprintf(out, "  ETA      %s left  (finish around %s)\n", historyDuration(*j.Remaining), at.Add(time.Duration(*j.Remaining)*time.Second).Local().Format("15:04:05"))
	}
	if p := j.Prediction; p != nil {
		fmt.Fprintf(out, "  Median   %s across %s for the %s\n", compactEstimate(p.Seconds), reportCount(p.Samples, "merge"), p.Basis)
		if j.Minimum != j.Maximum {
			fmt.Fprintf(out, "  Range    %s to %s\n", compactHistoryDuration(j.Minimum), compactHistoryDuration(j.Maximum))
		}
		if j.Details != nil {
			writeEstimateDetails(out, j.Details, p.Samples)
		}
	}
}

func compactEstimate(seconds float64) string {
	tenths := int64(math.Round(seconds * 10))
	value := compactHistoryDuration(tenths / 10)
	if tenths%10 == 0 {
		return value
	}
	return fmt.Sprintf("%s.%ds", strings.TrimSuffix(value, "s"), tenths%10)
}

func writeEstimateDetails(out io.Writer, d *mergehistory.EstimateDetails, samples int) {
	fmt.Fprintf(out, "  Mean     %s\n", compactEstimate(d.MeanSeconds))
	switch {
	case d.ModeSeconds != nil:
		fmt.Fprintf(out, "  Mode     %s (%d of %d merges)\n", compactHistoryDuration(*d.ModeSeconds), d.ModeCount, samples)
	case d.ModeCount > 1:
		fmt.Fprintf(out, "  Mode     Tied at %d merges each\n", d.ModeCount)
	default:
		fmt.Fprintln(out, "  Mode     No repeated duration")
	}
	fmt.Fprintf(out, "  Spread   %s median absolute deviation, %s 90th percentile\n", compactEstimate(d.MADSeconds), compactHistoryDuration(d.P90Seconds))
	switch d.LongerRuns {
	case 0:
		fmt.Fprintln(out, "  No previous merge lasted longer. Time left is unknown.")
		return
	case 1:
		fmt.Fprintf(out, "  Only one merge lasted longer. It took another %s.\n", compactEstimate(*d.MedianLeft))
	default:
		fmt.Fprintf(out, "  %d of %d merges were still running at this point.\n", d.LongerRuns, samples)
		fmt.Fprintf(out, "  Time left in those runs   %s median, %s 90th percentile\n", compactEstimate(*d.MedianLeft), compactHistoryDuration(*d.P90Left))
	}
	if d.FinishedWithin != nil {
		fmt.Fprintf(out, "  %d of %d finished within the next %s.\n", *d.FinishedWithin, d.LongerRuns, historyDuration(d.WithinSeconds))
	}
}
