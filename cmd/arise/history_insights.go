package main

import (
	"cmp"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/airencracken/arise/internal/mergehistory"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/transactionlog"
	"github.com/airencracken/arise/internal/vdb"
)

func recordBuildSettings(log *transactionlog.Log, index int, a resolve.PkgAction, cfg *portage.Config) {
	if cfg == nil || a.Atom == nil {
		return
	}
	env, err := cfg.PackageExecutionEnvironmentFor(a.Atom.CPV(), a.Slot, a.Repository, nil)
	if err != nil {
		return
	}
	var flags []string
	for flag, on := range a.UseFlags {
		if on {
			flags = append(flags, flag)
		}
	}
	log.RecordSettings(index, buildFlags(flags), compilerSettings(env))
}

func buildFlags(flags []string) string {
	flags = slices.Clone(flags)
	slices.Sort(flags)
	return strings.Join(flags, " ")
}

func compilerSettings(env map[string]string) string {
	var settings []string
	for _, name := range []string{"CHOST", "ABI", "CFLAGS", "CXXFLAGS", "LDFLAGS", "RUSTFLAGS"} {
		settings = append(settings, name+"="+env[name])
	}
	return strings.Join(settings, "\x00")
}

type buildVariant struct {
	InstalledUse       bool    `json:"matches_installed_use"`
	ConfiguredCompiler *bool   `json:"matches_configured_compiler,omitempty"`
	Use                string  `json:"use_id"`
	Compiler           string  `json:"compiler_id"`
	Samples            int     `json:"samples"`
	Seconds            float64 `json:"median_compile_seconds"`
}

func (o worldAuditOptions) buildVariants(report transactionlog.Report, installed map[string]vdb.Package) map[string][]buildVariant {
	type key struct{ cpv, use, compiler string }
	samples := map[key][]float64{}
	for _, tx := range report.Transactions {
		for _, p := range tx.Packages {
			local, ok := installed[p.CPV]
			if !ok || p.MergeType != "source" || p.UseID == "" || p.CompilerID == "" || p.CompileMillis == nil || p.Repository != local.Repository || !o.includes(p.Completed, p.Repository, local.Repository) {
				continue
			}
			k := key{p.CPV, p.UseID, p.CompilerID}
			samples[k] = append(samples[k], float64(*p.CompileMillis)/1000)
		}
	}
	result := map[string][]buildVariant{}
	for k, times := range samples {
		result[k.cpv] = append(result[k.cpv], buildVariant{Use: k.use, Compiler: k.compiler, Samples: len(times), Seconds: medianMerge(times), InstalledUse: k.use == transactionlog.SettingsID(buildFlags(installed[k.cpv].Use))})
	}
	for _, rows := range result {
		slices.SortFunc(rows, func(a, b buildVariant) int {
			return cmp.Or(cmp.Compare(a.Seconds, b.Seconds), strings.Compare(a.Use, b.Use), strings.Compare(a.Compiler, b.Compiler))
		})
	}
	return result
}

type buildInsight struct {
	CPV      string                `json:"cpv"`
	Merge    *mergehistory.Insight `json:"merge,omitempty"`
	Compile  float64               `json:"median_compile_seconds,omitempty"`
	Variants []buildVariant        `json:"variants,omitempty"`
	Binaries []auditBinary         `json:"binaries,omitempty"`
}
type insightReport struct {
	machine  bool
	Schema   string         `json:"schema"`
	Rows     []buildInsight `json:"rows"`
	Warnings []string       `json:"warnings,omitempty"`
}

func (x buildInsight) label() string {
	if x.Merge == nil {
		return "no merge timing"
	}
	t := auditSeconds(float64(x.Merge.Seconds))
	if x.Merge.Slow {
		return "slow · " + t
	}
	return t
}

func (x buildInsight) text() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s   %s\n", x.CPV, x.label())
	if m := x.Merge; m != nil {
		fmt.Fprintf(&b, "  Last completed merge   %s\n", m.Latest)
		if m.Prior.Samples > 0 {
			fmt.Fprintf(&b, "  Prior median   %s (%d samples, %s)\n", auditSeconds(m.Prior.Seconds), m.Prior.Samples, m.Prior.Basis)
		}
		if i := m.Median95; i != nil {
			fmt.Fprintf(&b, "  95%% interval for the prior median   %s to %s\n", auditSeconds(float64(i.Low)), auditSeconds(float64(i.High)))
		} else {
			fmt.Fprintln(&b, "  Fewer than six prior samples for a median interval.")
		}
	}
	if x.Compile > 0 {
		fmt.Fprintf(&b, "  Median compile   %s\n", auditSeconds(x.Compile))
	}
	use, compiler := map[string]int{}, map[string]int{}
	for _, v := range x.Variants {
		u, c := groupLabel(use, v.Use), groupLabel(compiler, v.Compiler)
		if v.InstalledUse {
			u += " (installed)"
		}
		if v.ConfiguredCompiler != nil && *v.ConfiguredCompiler {
			c += " (configured)"
		}
		fmt.Fprintf(&b, "  USE %s   compiler settings %s   %s median compile (%s)\n", u, c, auditSeconds(v.Seconds), reportCount(v.Samples, "sample"))
	}
	for _, c := range x.Binaries {
		c.write(&b)
	}
	return strings.TrimSpace(b.String())
}

func readInsights(ctx context.Context, args []string, now time.Time, diag io.Writer) (insightReport, error) {
	o := worldAuditOptions{insights: true, sort: "review", now: now}
	result := insightReport{Schema: "arise.history-insights.v1", Rows: []buildInsight{}}
	if err := o.parseInsights(args, diag, &result.machine); err != nil {
		return result, err
	}
	pkgs, err := vdb.ScanResolverState(*vdbDir)
	if err != nil {
		return result, err
	}
	installed := map[string]vdb.Package{}
	for _, p := range pkgs {
		installed[p.CPV()] = p
	}
	var report worldAuditReport
	times, err := report.readTimes(ctx, o, installed)
	if err != nil {
		return result, err
	}
	compile, err := report.readCompile(ctx, o, installed)
	if err != nil {
		return result, err
	}
	for id, p := range installed {
		if !historyMatches(mergehistory.Event{Package: p.CP(), CPV: id}, o.include) {
			continue
		}
		x := buildInsight{CPV: id, Merge: times[id].insight, Compile: compile[id], Variants: report.variants[id]}
		if x.Merge != nil || x.Compile > 0 || len(o.include) > 0 {
			result.Rows = append(result.Rows, x)
		}
	}
	slices.SortFunc(result.Rows, func(a, b buildInsight) int {
		return cmp.Or(cmp.Compare(b.priority(), a.priority()), cmp.Compare(b.Compile, a.Compile), strings.Compare(a.CPV, b.CPV))
	})
	if o.limit > 0 && len(result.Rows) > o.limit {
		result.Rows = result.Rows[:o.limit]
	}
	binaries := o.binaries.local || len(o.binaries.hosts) > 0
	var cfg *portage.Config
	if binaries || len(report.variants) > 0 {
		cfg, err = portage.LoadEffectiveConfig(*portageConfigRoot)
		if err != nil && binaries {
			return result, err
		}
		if err != nil {
			report.Warnings = append(report.Warnings, "Cannot compare current compiler settings. Check the active profile.")
		} else {
			result.matchSettings(cfg, installed)
		}
	}
	if binaries {
		for _, row := range result.Rows {
			report.Rows = append(report.Rows, worldAuditRow{CPV: row.CPV})
		}
		if err := report.compareBinaries(ctx, o.binaries, cfg, installed, times, compile); err != nil {
			return result, err
		}
		for i, row := range report.Rows {
			result.Rows[i].Binaries = row.Binaries
		}
	}
	result.Warnings = report.Warnings
	return result, ctx.Err()
}

const insightNote = "Merge logs may mix binary and source installs. Compile groups use recorded settings, and timing differences alone cannot establish cause."

func runInsights(ctx context.Context, args []string, out, diag io.Writer, now time.Time) int {
	if len(args) > 0 && args[0] == "--tui" {
		return runDashboard(ctx, "insights", args)
	}
	r, err := readInsights(ctx, args, now, diag)
	if err == flag.ErrHelp {
		return 0
	}
	if err == nil {
		if r.machine {
			err = json.NewEncoder(out).Encode(r)
		} else {
			_, err = fmt.Fprintln(out, r.text())
		}
	}
	if err != nil {
		fmt.Fprintln(diag, "history insights:", reportText(err.Error()))
		return 1
	}
	return 0
}

func (o *worldAuditOptions) parseInsights(args []string, diag io.Writer, machine *bool) error {
	f := flag.NewFlagSet("history insights", flag.ContinueOnError)
	f.SetOutput(diag)
	f.BoolVar(machine, "json", *jsonOutput, "emit versioned JSON")
	f.Var(&o.logs, "log", "merge log, repeat oldest first")
	f.Var(&o.transactions, "transaction-log", "Arise transaction log, repeat oldest first")
	o.binaries.flags(f)
	since := f.String("since", "180d", "use history since a date or duration ago")
	f.IntVar(&o.limit, "limit", 20, "maximum results, 0 for all")
	if err := f.Parse(args); err != nil {
		return err
	}
	o.include = f.Args()
	if err := o.validate(*since); err != nil {
		return err
	}
	return nil
}

func (x buildInsight) priority() int64 {
	if x.Merge == nil {
		return 0
	}
	if x.Merge.Slow {
		return x.Merge.Seconds + 7*86400
	}
	return x.Merge.Seconds
}

func (r insightReport) text() string {
	lines := []string{insightNote}
	for _, w := range r.Warnings {
		lines = append(lines, reportText(w))
	}
	for _, row := range r.Rows {
		lines = append(lines, row.text())
	}
	if len(r.Rows) == 0 {
		lines = append(lines, "No matching installed packages with timings. Try --since 365d or --log FILE.")
	}
	return strings.Join(lines, "\n\n")
}

func groupLabel(groups map[string]int, id string) string {
	if groups[id] == 0 {
		groups[id] = len(groups) + 1
	}
	return fmt.Sprintf("group %d", groups[id])
}

func (r insightReport) matchSettings(cfg *portage.Config, installed map[string]vdb.Package) {
	for _, x := range r.Rows {
		if len(x.Variants) == 0 {
			continue
		}
		p := installed[x.CPV]
		env, err := cfg.PackageExecutionEnvironmentFor(x.CPV, p.Slot, p.Repository, nil)
		if err != nil {
			continue
		}
		id := transactionlog.SettingsID(compilerSettings(env))
		for i, v := range x.Variants {
			same := id == v.Compiler
			x.Variants[i].ConfiguredCompiler = &same
		}
	}
}
