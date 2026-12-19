package main

import (
	"cmp"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/airencracken/arise/internal/contents"
	"github.com/airencracken/arise/internal/mergehistory"
	"github.com/airencracken/arise/internal/planadapter"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/vdb"
)

type worldAuditOptions struct {
	sort             string
	limit            int
	logs             historyPaths
	include, exclude []string
	from, now        time.Time
}

type worldAuditReport struct {
	Schema   string          `json:"schema"`
	From     time.Time       `json:"from"`
	Until    time.Time       `json:"until"`
	Sort     string          `json:"sort"`
	Matched  int             `json:"matched"`
	Warnings []string        `json:"warnings"`
	Rows     []worldAuditRow `json:"rows"`
}

type worldAuditRow struct {
	CPV        string   `json:"cpv"`
	Deps       []string `json:"exclusive_dependencies"`
	Seconds    int64    `json:"merge_seconds"`
	DepSeconds int64    `json:"dependency_merge_seconds"`
	Timed      int      `json:"timed_packages"`
	DepTimed   int      `json:"timed_dependencies"`
	Bytes      int64    `json:"logical_bytes"`
	Skipped    int      `json:"unmeasured_files"`
}

func runWorldAudit(ctx context.Context, args []string, out, stderr io.Writer, now time.Time) int {
	o := worldAuditOptions{now: now}
	f := flag.NewFlagSet("audit world", flag.ContinueOnError)
	f.SetOutput(stderr)
	f.Usage = func() {
		fmt.Fprintln(stderr, "Usage: arise audit world [options] [NAME|GLOB ...]\nReview world selections with no recorded consumers. Read-only.")
		f.PrintDefaults()
	}
	f.StringVar(&o.sort, "sort", "time", "rank by total merge time (time), dependency time (indirect), exclusive count (deps), or logical size (size)")
	f.IntVar(&o.limit, "limit", 10, "maximum rows (0 shows all)")
	f.Var(&o.logs, "log", "merge log, repeat oldest first")
	f.Func("exclude", "hide names or globs, comma-separated or repeated", func(value string) error {
		o.exclude = append(o.exclude, strings.Split(value, ",")...)
		return nil
	})
	since := f.String("since", "180d", "count merges completed since a date or duration ago")
	machine := f.Bool("json", *jsonOutput, "emit versioned JSON")
	details := f.Bool("verbose", *verbose, "list exclusive dependencies")
	if err := f.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	o.include = f.Args()
	if err := o.validate(*since); err != nil {
		fmt.Fprintln(stderr, "audit world:", err)
		return 2
	}
	r, err := auditWorld(ctx, o)
	if err == nil {
		if *machine {
			err = json.NewEncoder(out).Encode(r)
		} else {
			err = r.write(out, *details)
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, "audit world:", err)
		return 1
	}
	return 0
}

func (o *worldAuditOptions) validate(since string) error {
	if !slices.Contains([]string{"time", "indirect", "deps", "size"}, o.sort) {
		return fmt.Errorf("--sort must be time, indirect, deps, or size")
	}
	if o.limit < 0 {
		return fmt.Errorf("--limit must be nonnegative")
	}
	for _, pattern := range slices.Concat(o.include, o.exclude) {
		if _, err := path.Match(pattern, ""); err != nil || strings.TrimSpace(pattern) == "" || strings.HasPrefix(pattern, "-") {
			return fmt.Errorf("invalid package pattern %q. Put options before names", pattern)
		}
	}
	from, err := historyDate(since, o.now, o.now.Location(), false)
	if err != nil || from.IsZero() || from.After(o.now) {
		return fmt.Errorf("invalid --since %q, use a past date or duration like 30d", since)
	}
	o.from = from
	return nil
}

func auditWorld(ctx context.Context, o worldAuditOptions) (worldAuditReport, error) {
	r := worldAuditReport{Schema: "arise.audit-world.v1", From: o.from, Until: o.now, Sort: o.sort, Warnings: []string{}, Rows: []worldAuditRow{}}
	cfg, err := portage.LoadEffectiveConfig(*portageConfigRoot)
	if err != nil {
		return r, err
	}
	world, err := cleanupRoots(*worldFile, cfg)
	if err != nil {
		return r, err
	}
	pkgs, err := checkedRescueInventory(ctx, *vdbDir)
	if err != nil {
		return r, err
	}
	installed := make(map[string]vdb.Package, len(pkgs))
	ids := make([]string, 0, len(pkgs))
	for _, p := range pkgs {
		ids = append(ids, p.CPV())
		installed[p.CPV()] = p
	}
	elf, err := cleanupELF(ctx, *vdbDir, pkgs, ids)
	if err != nil {
		return r, err
	}
	groups, err := planvalidate.WorldCosts(planadapter.InstalledState(pkgs), world, cfg.SystemSet, elf)
	if err != nil {
		return r, err
	}
	times, err := r.readTimes(ctx, o, installed)
	if err != nil {
		return r, err
	}
	for id, deps := range groups {
		e := mergehistory.Event{Package: installed[id].CP(), CPV: id}
		if !historyMatches(e, o.include) || len(o.exclude) > 0 && historyMatches(e, o.exclude) {
			continue
		}
		r.Rows = append(r.Rows, worldRow(id, deps, times))
	}
	r.Matched = len(r.Rows)
	err = r.rank(ctx, o.limit, installed)
	return r, err
}

// One historical merge can contribute to at most one installed identity.
// With parallel slots, old versions cannot safely be assigned to a slot.
func (r *worldAuditReport) readTimes(ctx context.Context, o worldAuditOptions, installed map[string]vdb.Package) (map[string]int64, error) {
	only := map[string]string{}
	for id, p := range installed {
		if _, exists := only[p.CP()]; exists {
			only[p.CP()] = ""
		} else {
			only[p.CP()] = id
		}
	}
	logs := o.logs
	if len(logs) == 0 {
		logs = historyPaths{*emergeLog}
	}
	h, err := mergehistory.ReadPackages(ctx, logs, func(cp, _ string) bool { _, ok := only[cp]; return ok })
	if err != nil {
		if len(o.logs) > 0 || ctx.Err() != nil {
			return nil, err
		}
		r.Warnings = append(r.Warnings, fmt.Sprintf("Merge history unavailable (%v). Use --log FILE to supply it.", err))
		return nil, nil
	}
	if h.MalformedLines > 0 {
		r.Warnings = append(r.Warnings, fmt.Sprintf("Skipped %d malformed log lines.", h.MalformedLines))
	}
	times := map[string]int64{}
	root := commandRootPath("/")
	for _, e := range h.Events {
		if e.Kind != "merge" || e.Status != "completed" || e.DurationSeconds == nil || *e.DurationSeconds < 0 || e.FinishedAt == nil || e.FinishedAt.Before(o.from) || e.FinishedAt.After(o.now) {
			continue
		}
		if e.Root != "" && filepath.Clean(e.Root) != root {
			continue
		}
		id := only[e.Package]
		if id == "" {
			id = e.CPV
		}
		p, ok := installed[id]
		if !ok || e.Repository != "" && p.Repository != "" && e.Repository != p.Repository {
			continue
		}
		times[id] += *e.DurationSeconds
	}
	return times, nil
}

func worldRow(id string, deps []string, times map[string]int64) worldAuditRow {
	row := worldAuditRow{CPV: id, Deps: deps}
	for _, dep := range deps {
		if seconds, ok := times[dep]; ok {
			row.DepSeconds += seconds
			row.DepTimed++
		}
	}
	row.Seconds, row.Timed = row.DepSeconds, row.DepTimed
	if seconds, ok := times[id]; ok {
		row.Seconds += seconds
		row.Timed++
	}
	return row
}

func (row worldAuditRow) score(order string) int64 {
	switch order {
	case "size":
		return row.Bytes
	case "deps":
		return int64(len(row.Deps))
	case "indirect":
		if row.DepTimed == 0 {
			return -1
		}
		return row.DepSeconds
	default:
		if row.Timed == 0 {
			return -1
		}
		return row.Seconds
	}
}

func (r *worldAuditReport) rank(ctx context.Context, limit int, installed map[string]vdb.Package) error {
	if len(r.Rows) == 0 {
		return nil
	}
	if !slices.ContainsFunc(r.Rows, func(row worldAuditRow) bool { return row.score(r.Sort) >= 0 }) {
		r.Warnings = append(r.Warnings, "No matching timings for this ranking. Showing exclusive dependency counts instead.")
		r.Sort = "deps"
	}
	if r.Sort == "size" {
		if err := r.measure(ctx, installed); err != nil {
			return err
		}
	}
	slices.SortFunc(r.Rows, func(a, b worldAuditRow) int {
		return cmp.Or(cmp.Compare(b.score(r.Sort), a.score(r.Sort)), cmp.Compare(a.CPV, b.CPV))
	})
	if limit > 0 && len(r.Rows) > limit {
		r.Rows = r.Rows[:limit]
	}
	if r.Sort != "size" {
		return r.measure(ctx, installed)
	}
	return nil
}

// Read metadata only. Count a hard-linked inode once per group. These are
// logical file lengths, not estimates of blocks freed by removal.
func (r *worldAuditReport) measure(ctx context.Context, installed map[string]vdb.Package) error {
	root, err := os.OpenRoot(commandRootPath("/"))
	if err != nil {
		return err
	}
	defer root.Close()
	for i := range r.Rows {
		row := &r.Rows[i]
		seen := map[[2]uint64]bool{}
		for _, id := range append(slices.Clone(row.Deps), row.CPV) {
			if err := ctx.Err(); err != nil {
				return err
			}
			err := contents.Walk(installed[id].Contents, func(e contents.Entry) {
				if e.Type != "obj" || ctx.Err() != nil {
					return
				}
				info, err := root.Lstat(strings.TrimPrefix(e.Path, "/"))
				if err != nil || !info.Mode().IsRegular() {
					row.Skipped++
					return
				}
				stat := info.Sys().(*syscall.Stat_t)
				key := [2]uint64{uint64(stat.Dev), stat.Ino}
				if !seen[key] {
					seen[key] = true
					row.Bytes += info.Size()
				}
			})
			if err != nil {
				return fmt.Errorf("%s: %w", id, err)
			}
		}
	}
	return ctx.Err()
}

func (r worldAuditReport) table(b *strings.Builder) error {
	timed := slices.ContainsFunc(r.Rows, func(row worldAuditRow) bool { return row.Timed > 0 })
	w := tabwriter.NewWriter(b, 0, 0, 2, ' ', 0)
	fmt.Fprint(w, "\nPackage\t")
	if timed {
		fmt.Fprint(w, "Total time\tDep time\tTimed\t")
	}
	fmt.Fprintln(w, "Exclusive deps\tSize")
	partial := false
	for _, row := range r.Rows {
		size := formatSize(row.Bytes)
		if row.Skipped > 0 {
			size += "*"
			partial = true
		}
		fmt.Fprintf(w, "%s\t", row.CPV)
		if timed {
			depTime := compactHistoryDuration(row.score("indirect"))
			if len(row.Deps) == 0 {
				depTime = "-"
			}
			fmt.Fprintf(w, "%s\t%s\t%d/%d\t", compactHistoryDuration(row.score("time")), depTime, row.Timed, 1+len(row.Deps))
		}
		fmt.Fprintf(w, "%d\t%s\n", len(row.Deps), size)
	}
	if err := w.Flush(); err != nil {
		return err
	}
	if partial {
		fmt.Fprintln(b, "* Partial size. Some recorded files were missing or unreadable.")
	}
	if timed {
		fmt.Fprintf(b, "\nTimed shows how many packages had completed merges since %s.\n", r.From.Format("2006-01-02 15:04 MST"))
	}
	return nil
}

func (r worldAuditReport) write(out io.Writer, details bool) error {
	var b strings.Builder
	label := map[string]string{"time": "total merge time", "indirect": "dependency merge time", "size": "logical size", "deps": "exclusive dependency count"}
	fmt.Fprintf(&b, "World selections with no recorded consumers  |  %d of %d shown\n", len(r.Rows), r.Matched)
	for _, warning := range r.Warnings {
		fmt.Fprintln(&b, warning)
	}
	if len(r.Rows) > 0 {
		fmt.Fprintf(&b, "Ranked by %s. Totals include exclusive dependencies.\n", label[r.Sort])
		if err := r.table(&b); err != nil {
			return err
		}
		fmt.Fprintln(&b, "These figures do not measure usage or predict savings.")
		if details {
			for _, row := range r.Rows {
				if len(row.Deps) > 0 {
					fmt.Fprintf(&b, "\nExclusive dependencies of %s\n  %s\n", row.CPV, strings.Join(row.Deps, "\n  "))
				}
			}
		}
	}
	_, err := io.WriteString(out, b.String())
	return err
}
