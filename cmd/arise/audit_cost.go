package main

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/airencracken/arise/internal/mergehistory"
	"github.com/airencracken/arise/internal/transactionlog"
	"github.com/airencracken/arise/internal/vdb"
)

const slowBuildSeconds = 15 * 60

type worldTime struct {
	insight    *mergehistory.Insight
	total      int64
	prediction mergehistory.Prediction
}

type worldEstimate struct {
	Seconds      float64 `json:"seconds"`
	Dependencies float64 `json:"dependency_seconds"`
	Packages     int     `json:"packages"`
}

func (e *worldEstimate) add(seconds float64, dependency bool) {
	e.Seconds += seconds
	e.Packages++
	if dependency {
		e.Dependencies += seconds
	}
}

func (e worldEstimate) score() int64 {
	if e.Packages == 0 {
		return -1
	}
	return int64(math.Round(e.Seconds * 1000))
}

func (e worldEstimate) display(total int) string {
	if e.Packages == 0 {
		return "unknown"
	}
	value := formatEstimate(time.Duration(e.Seconds * float64(time.Second)))
	if e.Seconds < 1 {
		value = "<1s"
	}
	if e.Packages < total {
		value += fmt.Sprintf(" (%d/%d)", e.Packages, total)
	}
	return value
}

// Keep phase measurements independent from emerge.log. A supplied merge
// log may belong to another system, so don't mix in private host history.
func (r *worldAuditReport) readCompile(ctx context.Context, o worldAuditOptions, installed map[string]vdb.Package) (map[string]float64, error) {
	if len(o.transactions) == 0 && (len(o.logs) > 0 || !o.binaries.local && len(o.binaries.hosts) == 0 && !slices.Contains([]string{"review", "compile", "rebuild"}, o.sort)) {
		return nil, nil
	}
	report, err := transactionlog.Read(ctx, commandRootPath("/"), targetPrefix(), o.transactions)
	if err != nil {
		if len(o.transactions) > 0 || ctx.Err() != nil {
			return nil, err
		}
		r.Warnings = append(r.Warnings, "Compile timings unavailable. Check access to the Arise transaction log.")
		return nil, nil
	}
	if report.Malformed > 0 {
		r.Warnings = append(r.Warnings, fmt.Sprintf("Skipped %d malformed transaction records.", report.Malformed))
	}
	if o.insights {
		r.variants = o.buildVariants(report, installed)
	}
	if o.binaries.local || len(o.binaries.hosts) > 0 {
		r.durations = o.mergeDurations(report, installed)
	}
	return o.compileMedians(report, installed), nil
}

func (o worldAuditOptions) compileMedians(report transactionlog.Report, installed map[string]vdb.Package) map[string]float64 {
	samples := map[string][]int64{}
	for _, tx := range report.Transactions {
		for _, p := range tx.Packages {
			current, ok := installed[p.CPV]
			if !ok || p.CompileMillis == nil || !o.includes(p.Completed, p.Repository, current.Repository) {
				continue
			}
			samples[p.CPV] = append(samples[p.CPV], *p.CompileMillis)
		}
	}
	medians := map[string]float64{}
	for id, list := range samples {
		slices.Sort(list)
		medians[id] = float64(list[(len(list)-1)/2]+list[len(list)/2]) / 2000
	}
	return medians
}

func (o worldAuditOptions) includes(completed *time.Time, repo, installedRepo string) bool {
	return completed != nil && !completed.Before(o.from) && !completed.After(o.now) &&
		(repo == "" || installedRepo == "" || repo == installedRepo)
}

func (row *worldAuditRow) review() {
	if row.Bytes >= 1<<30 {
		row.Review = append(row.Review, "at least 1 GiB")
	}
	if row.Direct == 0 {
		row.Review = append(row.Review, "no recorded installed dependencies")
	}
	switch {
	case row.Compile.Seconds >= slowBuildSeconds:
		row.Review = append(row.Review, "at least 15 min compiling")
	case row.Rebuild.Seconds >= slowBuildSeconds:
		row.Review = append(row.Review, "at least 15 min estimated rebuild")
	}
}

func (r worldAuditReport) renderTable(b *strings.Builder) error {
	if !slices.Contains([]string{"review", "compile", "rebuild"}, r.Sort) {
		return r.table(b)
	}
	w := tabwriter.NewWriter(b, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "\nPackage\tCompile\tRebuild est.\tDirect deps\tExclusive deps\tSize")
	partial := false
	for _, row := range r.Rows {
		size := formatSize(row.Bytes)
		if row.Skipped > 0 {
			size += "*"
			partial = true
		}
		n := len(row.Deps) + 1
		fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%d\t%s\n", row.CPV, row.Compile.display(n), row.Rebuild.display(n), row.Direct, len(row.Deps), size)
	}
	if err := w.Flush(); err != nil {
		return err
	}
	if partial {
		fmt.Fprintln(b, "* Partial size. Some recorded files were missing or unreadable.")
	}
	fmt.Fprintf(b, "\nMedians since %s, summed once per package. Fractions show partial coverage.\n", r.From.Format("2006-01-02"))
	fmt.Fprintln(b, "Compile measures src_compile. Rebuild estimates use whole merges and may include binary installs.")
	return nil
}
