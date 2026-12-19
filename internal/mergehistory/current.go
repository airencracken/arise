package mergehistory

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Current struct {
	Package    string           `json:"package"`
	CPV        string           `json:"cpv"`
	Repository string           `json:"repository,omitempty"`
	Root       string           `json:"root"`
	Position   int              `json:"position,omitempty"`
	Total      int              `json:"total,omitempty"`
	Started    time.Time        `json:"started_at"`
	Elapsed    int64            `json:"elapsed_seconds"`
	Remaining  *int64           `json:"remaining_seconds"`
	Prediction *Prediction      `json:"prediction,omitempty"`
	Overdue    bool             `json:"overdue"`
	Minimum    int64            `json:"minimum_seconds,omitempty"`
	Maximum    int64            `json:"maximum_seconds,omitempty"`
	Details    *EstimateDetails `json:"details,omitempty"`
}

func mergePosition(body string) (int, int) {
	value, _, ok := strings.Cut(strings.TrimPrefix(body, ">>> emerge ("), ") ")
	if !ok {
		return 0, 0
	}
	left, right, ok := strings.Cut(value, " of ")
	if !ok {
		return 0, 0
	}
	n, err := strconv.Atoi(left)
	total, err2 := strconv.Atoi(right)
	if err != nil || err2 != nil || n < 1 || total < n {
		return 0, 0
	}
	return n, total
}

// Match only writers, not stale .active files or a user tailing a log.
func writing(path string) bool {
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if flags, ok := strings.CutPrefix(line, "flags:"); ok {
			value, err := strconv.ParseUint(strings.TrimSpace(flags), 8, 64)
			return err == nil && (value&3 == 1 || value&3 == 2)
		}
	}
	return false
}

func buildLogCPV(path string) string {
	if strings.HasSuffix(path, "/temp/build.log") {
		dir := filepath.Dir(filepath.Dir(path))
		return filepath.Base(filepath.Dir(dir)) + "/" + filepath.Base(dir)
	}
	if !strings.HasSuffix(path, ".log") && !strings.HasSuffix(path, ".log.gz") {
		return ""
	}
	parts := strings.Split(filepath.Base(path), ":")
	switch len(parts) {
	case 3:
		return parts[0] + "/" + parts[1]
	case 2:
		return filepath.Base(filepath.Dir(path)) + "/" + parts[0]
	}
	return ""
}

func logWriters(ctx context.Context, proc string) (map[string]bool, bool, error) {
	entries, err := os.ReadDir(proc)
	if err != nil {
		return nil, false, err
	}
	live := map[string]bool{}
	limited := false
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		if _, err := strconv.Atoi(entry.Name()); err != nil {
			continue
		}
		dir := filepath.Join(proc, entry.Name())
		if collectWriters(dir, live) {
			limited = true
		}
	}
	return live, limited, nil
}

func collectWriters(dir string, live map[string]bool) bool {
	fds, err := os.ReadDir(filepath.Join(dir, "fd"))
	limited := os.IsPermission(err)
	for _, fd := range fds {
		path, err := os.Readlink(filepath.Join(dir, "fd", fd.Name()))
		if os.IsPermission(err) {
			limited = true
		}
		if err != nil {
			continue
		}
		cpv := buildLogCPV(path)
		if cpv != "" && writing(filepath.Join(dir, "fdinfo", fd.Name())) {
			live[cpv] = true
		}
	}
	return limited
}

func currentEstimate(events []Event, e Event, now time.Time, opts EstimateOptions) Current {
	job := Current{Package: e.Package, CPV: e.CPV, Repository: e.Repository, Root: e.Root, Position: e.Position, Total: e.Total, Started: *e.StartedAt, Elapsed: now.Unix() - e.StartedAt.Unix()}
	p, values := predictionSamples(events, e.Package, e.CPV, e.Repository, e.Root)
	if p.Samples == 0 {
		return job
	}
	job.Minimum, job.Maximum = values[0], values[len(values)-1]
	job.Prediction = &p
	if opts.Details || opts.WithinSeconds > 0 {
		job.Details = estimateDetails(values, p.Seconds, job.Elapsed, opts.WithinSeconds)
	}
	left := int64(math.Ceil(p.Seconds)) - job.Elapsed
	if left > 0 {
		job.Remaining = &left
	} else {
		job.Overdue = true
	}
	return job
}

// CurrentMerges checks the newest start per package against Linux process
// evidence. A newer completion or interruption invalidates older open starts.
func CurrentMerges(ctx context.Context, proc string, events []Event, now time.Time, opts EstimateOptions) ([]Current, bool, error) {
	live, limited, err := logWriters(ctx, proc)
	if err != nil {
		return nil, false, fmt.Errorf("inspect build processes: %w", err)
	}
	jobs := []Current{}
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if e.Kind != "merge" || !live[e.CPV] {
			continue
		}
		delete(live, e.CPV)
		if e.Status != "incomplete" || e.StartedAt == nil || e.StartedAt.After(now) {
			continue
		}
		jobs = append(jobs, currentEstimate(events[:i], e, now, opts))
	}
	slices.Reverse(jobs)
	return jobs, limited, nil
}
