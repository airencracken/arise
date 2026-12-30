package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/airencracken/arise/internal/color"
	"github.com/airencracken/arise/internal/mergehistory"
)

type historyPaths []string

func (p *historyPaths) String() string { return strings.Join(*p, ", ") }
func (p *historyPaths) Set(value string) error {
	if value == "" {
		return fmt.Errorf("log path cannot be empty")
	}
	*p = append(*p, value)
	return nil
}

type historyDocument struct {
	Schema         string                    `json:"schema"`
	Mode           string                    `json:"mode"`
	Logs           []string                  `json:"logs"`
	Matched        int                       `json:"matched"`
	Events         []mergehistory.Event      `json:"events"`
	Statistics     []mergehistory.Statistics `json:"statistics"`
	RecoveredLines int                       `json:"recovered_lines"`
	MalformedLines int                       `json:"malformed_lines"`
}

func runHistory(args []string) int {
	return runHistoryWithWriters(commandContext, args, os.Stdout, os.Stderr, time.Now())
}

func runHistoryWithWriters(ctx context.Context, args []string, stdout, stderr io.Writer, now time.Time) int {
	if len(args) > 0 && args[0] == "insights" {
		return runInsights(ctx, args[1:], stdout, stderr, now)
	}
	if len(args) > 0 && args[0] == "--tui" {
		return runHistoryCurrent(ctx, args, stdout, stderr, now, "/proc")
	}
	if len(args) > 0 && (args[0] == "current" || args[0] == "-c") {
		return runHistoryCurrent(ctx, args[1:], stdout, stderr, now, "/proc")
	}
	if len(args) > 0 && args[0] == "changes" {
		return runHistoryChanges(ctx, args[1:], stdout, stderr)
	}
	return runLoggedHistory(ctx, args, stdout, stderr, now)
}

func runLoggedHistory(ctx context.Context, args []string, stdout, stderr io.Writer, now time.Time) int {
	mode := "list"
	if len(args) > 0 && slices.Contains([]string{"list", "stats", "incomplete", "transactions"}, args[0]) {
		mode, args = args[0], args[1:]
	}
	flags := flag.NewFlagSet("history", flag.ContinueOnError)
	flags.SetOutput(stderr)
	var logs historyPaths
	flags.Var(&logs, "log", "log file, repeat oldest first (gzip/bzip2 for Portage logs only)")
	jsonMode := flags.Bool("json", *jsonOutput, "emit versioned JSON")
	var format historyFormat
	var explicitFormat bool
	kind := "all"
	if mode != "transactions" {
		flags.StringVar(&kind, "kind", "all", "all, merge, unmerge, or sync")
		flags.Func("format", "choose default, compact, or a pattern of <fields>", func(pattern string) error {
			explicitFormat = true
			var err error
			format, err = parseHistoryFormat(pattern, mode)
			return err
		})
	}
	utc := flags.Bool("utc", false, "display dates in UTC")
	since := flags.String("since", "", "include actions started at/after DATE or DURATION ago (e.g. 7d)")
	until := flags.String("until", "", "include actions through DATE, or before RFC3339 timestamp")
	limit := flags.Int("limit", 20, "maximum displayed rows; 0 shows all")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: "+commandHelp["history"].Usage)
		writeTransactionHelp(stderr)
		flags.PrintDefaults()
		if mode != "transactions" {
			writeHistoryFormatHelp(stderr)
		}
		fmt.Fprintln(stderr, "Examples")
		for _, example := range commandExamples["history"] {
			fmt.Fprintln(stderr, "  "+example)
		}
	}
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if explicitFormat && *jsonMode {
		fmt.Fprintln(stderr, "history: choose either --format or --json")
		return 2
	}
	if *limit < 0 || !slices.Contains([]string{"all", "merge", "unmerge", "sync"}, kind) {
		fmt.Fprintln(stderr, "history: invalid --limit or --kind")
		return 2
	}
	location := time.Local
	if *utc {
		location = time.UTC
	}
	from, err := historyDate(*since, now, location, false)
	if err != nil {
		fmt.Fprintf(stderr, "history: --since: %v\n", err)
		return 2
	}
	to, err := historyDate(*until, now, location, true)
	if err != nil {
		fmt.Fprintf(stderr, "history: --until: %v\n", err)
		return 2
	}
	if !from.IsZero() && !to.IsZero() && !from.Before(to) {
		fmt.Fprintln(stderr, "history: --since must be before --until")
		return 2
	}
	patterns := flags.Args()
	for _, pattern := range patterns {
		if _, err := path.Match(pattern, ""); err != nil {
			fmt.Fprintf(stderr, "history: invalid package glob %q\n", pattern)
			return 2
		}
	}
	if mode == "transactions" {
		if err := writeTransactions(ctx, stdout, logs, patterns, from, to, location, *limit, *jsonMode, *verbose); err != nil {
			fmt.Fprintln(stderr, "history transactions:", err)
			return 1
		}
		return 0
	}
	if !explicitFormat && !*jsonMode {
		format, err = configuredHistoryFormat(mode)
		if err != nil {
			fmt.Fprintf(stderr, "history: %v\nUse --format default to ignore saved formats.\n", err)
			return 2
		}
	}
	if len(logs) == 0 {
		logs = historyPaths{*emergeLog}
	}
	report, err := mergehistory.ReadPackages(ctx, logs, func(pkg, cpv string) bool {
		return historyMatches(mergehistory.Event{Package: pkg, CPV: cpv}, patterns)
	})
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	selected := make([]mergehistory.Event, 0)
	for _, event := range report.Events {
		if kind != "all" && event.Kind != kind {
			continue
		}
		if mode == "incomplete" && event.Status == "completed" {
			continue
		}
		stamp := mergehistory.EventTime(event)
		if !from.IsZero() && stamp.Before(from) || !to.IsZero() && !stamp.Before(to) {
			continue
		}
		if event.Kind == "sync" && !historyMatches(event, patterns) {
			continue
		}
		selected = append(selected, event)
	}
	sort.SliceStable(selected, func(i, j int) bool {
		return mergehistory.EventTime(selected[i]).After(mergehistory.EventTime(selected[j]))
	})
	document := historyDocument{Schema: "arise.history.v1", Mode: mode, Logs: logs, Matched: len(selected), Events: []mergehistory.Event{}, Statistics: []mergehistory.Statistics{}, RecoveredLines: report.RecoveredLines, MalformedLines: report.MalformedLines}
	if mode == "stats" {
		document.Statistics = mergehistory.Summarize(selected)
		if *limit > 0 && len(document.Statistics) > *limit {
			document.Statistics = document.Statistics[:*limit]
		}
	} else {
		document.Events = selected
		if *limit > 0 && len(document.Events) > *limit {
			document.Events = document.Events[:*limit]
		}
	}
	var output bytes.Buffer
	if *jsonMode {
		encoder := json.NewEncoder(&output)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(document); err != nil {
			fmt.Fprintf(stderr, "history: encode: %v\n", err)
			return 1
		}
	} else if format != nil {
		format.write(&output, document, location)
	} else {
		writeHistoryReport(&output, document, location)
	}
	if _, err := io.Copy(stdout, &output); err != nil {
		fmt.Fprintf(stderr, "history: write: %v\n", err)
		return 1
	}
	return 0
}

func historyMatches(event mergehistory.Event, patterns []string) bool {
	if len(patterns) == 0 {
		return true
	}
	for _, pattern := range patterns {
		if !strings.ContainsAny(pattern, "*?[\\") {
			if pattern == event.Package || pattern == event.CPV || pattern == path.Base(event.Package) || pattern == path.Base(event.CPV) {
				return true
			}
			continue
		}
		for _, candidate := range []string{event.Package, event.CPV, path.Base(event.Package), path.Base(event.CPV)} {
			if match, _ := path.Match(pattern, candidate); match {
				return true
			}
		}
	}
	return false
}

func historyDate(value string, now time.Time, location *time.Location, end bool) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}
	if value == "today" || value == "yesterday" {
		y, m, d := now.In(location).Date()
		date := time.Date(y, m, d, 0, 0, 0, 0, location)
		if value == "yesterday" {
			date = date.AddDate(0, 0, -1)
		}
		if end {
			date = date.AddDate(0, 0, 1)
		}
		return date, nil
	}
	if date, err := time.ParseInLocation("2006-01-02", value, location); err == nil {
		if end {
			date = date.AddDate(0, 0, 1)
		}
		return date, nil
	}
	if date, err := time.Parse(time.RFC3339, value); err == nil {
		return date, nil
	}
	if strings.HasSuffix(value, "d") || strings.HasSuffix(value, "w") {
		n, err := strconv.Atoi(value[:len(value)-1])
		if err == nil && n > 0 && n <= 36500 {
			days := n
			if strings.HasSuffix(value, "w") {
				days *= 7
			}
			return now.In(location).AddDate(0, 0, -days), nil
		}
	}
	if duration, err := time.ParseDuration(value); err == nil && duration > 0 {
		return now.Add(-duration), nil
	}
	return time.Time{}, fmt.Errorf("invalid date %q; use YYYY-MM-DD, RFC3339, today, yesterday, or a positive duration", value)
}

func historyText(value string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '?'
		}
		return r
	}, value)
}

func historyDuration(seconds int64) string {
	if seconds < 0 {
		return "unknown"
	}
	if seconds == 0 {
		return "0 seconds"
	}
	parts := make([]string, 0, 4)
	for _, unit := range []struct {
		size int64
		name string
	}{{86400, "day"}, {3600, "hour"}, {60, "minute"}, {1, "second"}} {
		n := seconds / unit.size
		seconds %= unit.size
		if n == 0 {
			continue
		}
		name := unit.name
		if n != 1 {
			name += "s"
		}
		parts = append(parts, strconv.FormatInt(n, 10)+" "+name)
	}
	if len(parts) == 1 {
		return parts[0]
	}
	last := len(parts) - 1
	return strings.Join(parts[:last], ", ") + " and " + parts[last]
}

func compactHistoryDuration(seconds int64) string {
	if seconds < 0 {
		return "unknown"
	}
	days := seconds / 86400
	hours := seconds / 3600 % 24
	minutes := seconds / 60 % 60
	rest := seconds % 60
	if days > 0 {
		return fmt.Sprintf("%dd %02dh %02dm %02ds", days, hours, minutes, rest)
	}
	if hours > 0 {
		return fmt.Sprintf("%dh %02dm %02ds", hours, minutes, rest)
	}
	if minutes > 0 {
		return fmt.Sprintf("%dm %02ds", minutes, rest)
	}
	return fmt.Sprintf("%ds", rest)
}

func historyAtom(event mergehistory.Event) string {
	subject := event.CPV
	if subject == "" {
		subject = event.Package
	}
	if event.Repository != "" {
		subject += "::" + event.Repository
	}
	return historyText(subject)
}

func historySubject(event mergehistory.Event) string {
	row := historyAtom(event)
	if event.Root != "" && event.Root != "/" {
		row += "  [root " + historyText(event.Root) + "]"
	}
	if event.Status != "completed" {
		row += "  [" + event.Status + "]"
	}
	return row
}

func writeHistoryReport(writer io.Writer, document historyDocument, location *time.Location) {
	if document.Mode == "stats" {
		writeHistoryStatistics(writer, document, location)
		return
	}
	title := "Package history"
	if document.Mode == "incomplete" {
		title = "Unfinished actions"
	}
	fmt.Fprintf(writer, "%s  %d shown of %d matching actions\n\n", color.Bold(title), len(document.Events), document.Matched)
	if len(document.Events) == 0 {
		fmt.Fprintln(writer, "  No matching history.")
	} else {
		for _, event := range document.Events {
			duration := "unknown"
			if event.DurationSeconds != nil {
				duration = historyDuration(*event.DurationSeconds)
			}
			fmt.Fprintf(writer, "  %s  %s\n", mergehistory.EventTime(event).In(location).Format(time.DateTime), historySubject(event))
			fmt.Fprintf(writer, "       %s time: %s\n", event.Kind, duration)
		}
	}
	writeHistoryNotes(writer, document, location)
}

func writeHistoryStatistics(writer io.Writer, document historyDocument, location *time.Location) {
	fmt.Fprintf(writer, "%s  %d matching actions\n\n", color.Bold("Timing summary"), document.Matched)
	width := 24
	var longest int64
	for _, stats := range document.Statistics {
		width = max(width, len(historyText(stats.Package)))
		// Total work bounds the other durations in the same row.
		longest = max(longest, stats.TotalSeconds)
	}
	timingWidth := max(7, len(compactHistoryDuration(longest)))
	row := func(pkg, action, runs, median, p90, average, total string) {
		fmt.Fprintf(writer, "  %-*s  %-7s %6s  %*s  %*s  %*s  %*s\n", width, pkg, action, runs,
			timingWidth, median, timingWidth, p90, timingWidth, average, max(10, timingWidth), total)
	}
	row("PACKAGE / REPOSITORY", "ACTION", "RUNS", "MEDIAN", "P90", "AVERAGE", "TOTAL WORK")
	for _, stats := range document.Statistics {
		row(historyText(stats.Package), stats.Kind, strconv.Itoa(stats.Completed),
			historyStatistic(stats.Samples, stats.MedianSeconds), historyStatistic(stats.Samples, float64(stats.P90Seconds)),
			historyStatistic(stats.Samples, stats.MeanSeconds), historyStatistic(stats.Samples, float64(stats.TotalSeconds)))
		sampleLabel := "samples"
		if stats.Samples == 1 {
			sampleLabel = "sample"
		}
		details := []string{fmt.Sprintf("%d timed %s", stats.Samples, sampleLabel)}
		if stats.Repository != "" {
			details = append(details, historyText(stats.Repository))
		}
		if stats.Root != "" {
			details = append(details, "root "+historyText(stats.Root))
		}
		if stats.Incomplete > 0 {
			details = append(details, fmt.Sprintf("%d unfinished", stats.Incomplete))
		}
		fmt.Fprintf(writer, "    %s\n", strings.Join(details, " | "))
	}
	if len(document.Statistics) == 0 {
		fmt.Fprintln(writer, "  No matching history.")
	}
	writeHistoryNotes(writer, document, location)
}

func historyStatistic(samples int, value float64) string {
	if samples == 0 {
		return "unknown"
	}
	if value >= float64(math.MaxInt64) {
		return compactHistoryDuration(math.MaxInt64)
	}
	return compactHistoryDuration(int64(math.Round(value)))
}

func writeHistoryNotes(writer io.Writer, document historyDocument, location *time.Location) {
	fmt.Fprintf(writer, "\n  Dates: %s (start, or completion when the start is missing).\n", location)
	fmt.Fprintln(writer, "  Durations are recorded work, not parallel wall time.")
	if document.Mode == "incomplete" {
		fmt.Fprintln(writer, "  An unfinished log entry does not prove a process is still running.")
	}
	if document.RecoveredLines > 0 || document.MalformedLines > 0 {
		fmt.Fprintf(writer, "  Log quality: %d NUL-padded records recovered; %d malformed records skipped.\n", document.RecoveredLines, document.MalformedLines)
	}
}

func writeHistoryFormatHelp(w io.Writer) {
	fmt.Fprintln(w, "\nFormat fields (quote the pattern to protect angle brackets)")
	fmt.Fprintln(w, "  All modes        "+historyCommonFields)
	fmt.Fprintln(w, "  List/incomplete  "+historyEventFields)
	fmt.Fprintln(w, "  Event timings    "+historyTimingFields)
	fmt.Fprintln(w, "  Stats            "+historyStatsFields)
	fmt.Fprintln(w, "  Use --format compact for one line per event.")
	fmt.Fprintln(w, "  Use \\t for tabs, \\n for newlines, and << for <.")
	fmt.Fprintln(w, "  Use --format default to ignore saved formats for this run.")
	fmt.Fprintln(w, "  Save unquoted patterns in $XDG_CONFIG_HOME/arise/arise.conf")
	fmt.Fprintln(w, "  (normally ~/.config/arise/arise.conf) or /etc/arise/arise.conf.")
	fmt.Fprintln(w, "  Keys: history.format, history.incomplete.format, history.stats.format")
}
