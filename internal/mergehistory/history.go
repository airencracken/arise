// Package mergehistory reads Portage-compatible logs without changing them.
package mergehistory

import (
	"bufio"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/airencracken/arise/internal/atom"
)

type Event struct {
	Position, Total int        `json:"-"`
	Kind            string     `json:"kind"`
	Package         string     `json:"package"`
	CPV             string     `json:"cpv,omitempty"`
	Repository      string     `json:"repository,omitempty"`
	Root            string     `json:"root,omitempty"`
	StartedAt       *time.Time `json:"started_at,omitempty"`
	FinishedAt      *time.Time `json:"finished_at,omitempty"`
	DurationSeconds *int64     `json:"duration_seconds,omitempty"`
	Status          string     `json:"status"`
}

type Report struct {
	Events         []Event `json:"events"`
	RecoveredLines int     `json:"recovered_lines"`
	MalformedLines int     `json:"malformed_lines"`
}

type entry struct {
	stamp     time.Time
	event     Event
	key       string
	finish    bool
	terminate bool
}

// Read accepts explicitly selected plain, gzip and bzip2 logs. Records are
// ordered across rotated files and overlapping copies are deduplicated.
// Failure returns no partial report, including decompression/scanner failures.
func Read(ctx context.Context, paths []string) (Report, error) {
	return ReadPackages(ctx, paths, nil)
}

// ReadPackages filters package identities before retaining events. Sync and
// termination records stay in the stream to preserve pairing and interruption.
// Malformed and recovered lines are counted across the entire input.
func ReadPackages(ctx context.Context, paths []string, match func(pkg, cpv string) bool) (Report, error) {
	var entries []entry
	report := Report{Events: []Event{}}
	scan := logScan{packages: make(map[string]identity), match: match}
	if len(paths) > 1 {
		scan.seen = make(map[string]occurrences)
	}
	for i, path := range paths {
		scan.file = i + 1
		if err := scan.readFile(ctx, path, &entries, &report); err != nil {
			return Report{}, err
		}
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].stamp.Equal(entries[j].stamp) {
			return syncOrder(entries[i]) < syncOrder(entries[j])
		}
		return entries[i].stamp.Before(entries[j].stamp)
	})
	pending := make(map[string][]int)
	activeSyncs := 0
	var syncEnd time.Time
	for _, record := range entries {
		if err := ctx.Err(); err != nil {
			return Report{}, err
		}
		if record.terminate {
			for _, indexes := range pending {
				for _, index := range indexes {
					report.Events[index].Status = "interrupted"
				}
			}
			clear(pending)
			activeSyncs = 0
			continue
		}
		// Portage may log a repository sync and its nested rsync transport.
		// The input is ordered, so only open syncs and this second's finishes matter.
		order := syncOrder(record)
		if order == 2 && (activeSyncs > 0 || record.stamp.Equal(syncEnd)) {
			continue
		}
		if !record.finish {
			if order == 0 {
				activeSyncs++
			}
			report.Events = append(report.Events, record.event)
			pending[record.key] = append(pending[record.key], len(report.Events)-1)
			continue
		}
		queue := pending[record.key]
		if len(queue) == 0 {
			// A rotated log may begin with a completion whose start is missing.
			// Preserve the successful event without inventing its duration.
			event := record.event
			event.StartedAt = nil
			event.Status, event.FinishedAt = "completed", &record.stamp
			report.Events = append(report.Events, event)
			continue
		}
		if order == 0 {
			activeSyncs--
			syncEnd = record.stamp
		}
		index := queue[len(queue)-1]
		pending[record.key] = queue[:len(queue)-1]
		event := &report.Events[index]
		event.Status, event.FinishedAt = "completed", &record.stamp
		duration := record.stamp.Unix() - event.StartedAt.Unix()
		event.DurationSeconds = &duration
	}
	return report, nil
}

func syncOrder(record entry) int {
	if record.event.Kind != "sync" {
		return 1
	}
	if strings.Contains(record.event.Package, "://") {
		return 2
	}
	return 0
}

type identity struct {
	pkg, cpv, repo string
	excluded       bool
}

type occurrences struct{ file, count, max int }
type logScan struct {
	packages map[string]identity
	match    func(pkg, cpv string) bool
	seen     map[string]occurrences
	file     int
}

// Deduplicate copies across rotations, never distinct identical records
// within a single log. Portage timestamps only have second precision.
func (s *logScan) duplicate(line string) bool {
	if s.seen == nil {
		return false
	}
	o := s.seen[line]
	if o.file != s.file {
		o.file = s.file
		o.count = 0
	}
	o.count++
	duplicate := o.count <= o.max
	if !duplicate {
		o.max = o.count
	}
	s.seen[line] = o
	return duplicate
}

func (s *logScan) readFile(ctx context.Context, path string, entries *[]entry, report *Report) error {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("history: %w", err)
	}
	defer file.Close()
	var reader io.Reader = file
	switch {
	case strings.HasSuffix(path, ".gz"):
		compressed, err := gzip.NewReader(file)
		if err != nil {
			return fmt.Errorf("history: read %s: %w", path, err)
		}
		defer compressed.Close()
		reader = compressed
	case strings.HasSuffix(path, ".bz2"):
		reader = bzip2.NewReader(file)
	}
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		if s.match != nil && s.seen == nil && s.excludedMerge(scanner.Bytes()) {
			continue
		}
		original := scanner.Text()
		line := strings.TrimLeft(original, "\x00")
		record, recognized, err := s.parseLine(line)
		if !recognized {
			continue
		}
		if s.duplicate(line) {
			continue
		}
		if line != original {
			report.RecoveredLines++
		}
		if err != nil {
			report.MalformedLines++
			continue
		}
		if record.terminate || record.event.Kind != "" {
			*entries = append(*entries, record)
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("history: read %s: %w", path, err)
	}
	return nil
}

// A common filtered query reads thousands of repeated package names. Avoid
// allocating the whole line for known misses. Recovery, unusual timestamps,
// rotations and unknown subjects still go through the accounting path.
func (s *logScan) excludedMerge(line []byte) bool {
	if len(line) <= 11 || line[10] != ':' {
		return false
	}
	for _, digit := range line[:10] {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	body := line[11:]
	for len(body) > 0 && body[0] == ' ' {
		body = body[1:]
	}
	if !bytes.HasPrefix(body, []byte(">>> emerge (")) && !bytes.HasPrefix(body, []byte("::: completed emerge (")) {
		return false
	}
	end := bytes.IndexByte(body, ')')
	if end < 0 || end+2 >= len(body) || body[end+1] != ' ' {
		return false
	}
	subject := body[end+2:]
	if i := bytes.IndexByte(subject, ' '); i >= 0 {
		subject = subject[:i]
	}
	return s.packages[string(subject)].excluded
}

func (s *logScan) parseLine(line string) (entry, bool, error) {
	rawStamp, body, ok := strings.Cut(line, ":")
	if !ok {
		return entry{}, false, nil
	}
	body = strings.TrimSpace(body)
	kind, subject, root, finish := "", "", "", false
	switch {
	case strings.HasPrefix(body, "*** exiting "), strings.HasPrefix(body, "*** terminating."):
		kind = "terminate"
	case strings.HasPrefix(body, ">>> emerge ("), strings.HasPrefix(body, "::: completed emerge ("),
		strings.HasPrefix(body, ">>> unmerge ("), strings.HasPrefix(body, "::: completed unmerge ("):
		kind = "merge"
		if strings.Contains(body, "unmerge (") {
			kind = "unmerge"
		}
		finish = strings.HasPrefix(body, ":::")
		_, rest, found := strings.Cut(body, ") ")
		if !found {
			return entry{}, true, fmt.Errorf("missing package")
		}
		for field := range strings.FieldsSeq(rest) {
			subject = field
			break
		}
		if subject == "" {
			return entry{}, true, fmt.Errorf("missing package")
		}
		if _, value, found := strings.Cut(rest, " to "); found {
			root = strings.TrimSpace(value)
		}
	case strings.HasPrefix(body, "=== Unmerging... ("):
		kind, subject = "unmerge", strings.TrimSuffix(strings.TrimPrefix(body, "=== Unmerging... ("), ")")
	case strings.HasPrefix(body, ">>> unmerge success: "):
		kind, subject, finish = "unmerge", strings.TrimPrefix(body, ">>> unmerge success: "), true
	case strings.HasPrefix(body, ">>> Syncing repository '"):
		kind = "sync"
		subject, _, _ = strings.Cut(strings.TrimPrefix(body, ">>> Syncing repository '"), "'")
	case strings.HasPrefix(body, "=== Sync completed for "):
		kind, subject, finish = "sync", strings.TrimSpace(strings.TrimPrefix(body, "=== Sync completed for ")), true
	case len(body) >= len(">>> starting rsync with ") && strings.EqualFold(body[:len(">>> starting rsync with ")], ">>> starting rsync with "):
		kind, subject = "sync", strings.TrimSpace(body[len(">>> starting rsync with "):])
	case strings.HasPrefix(body, "=== Sync completed with "):
		kind, subject, finish = "sync", strings.TrimSpace(strings.TrimPrefix(body, "=== Sync completed with ")), true
	default:
		return entry{}, false, nil
	}
	unix, err := strconv.ParseInt(strings.TrimSpace(rawStamp), 10, 64)
	if err != nil || unix < 0 || unix > 253402300799 {
		return entry{}, true, fmt.Errorf("invalid timestamp")
	}
	if kind == "terminate" {
		return entry{stamp: time.Unix(unix, 0).UTC(), terminate: true}, true, nil
	}
	event := Event{Kind: kind, Package: subject, Root: root, Status: "incomplete"}
	if kind == "merge" && !finish {
		event.Position, event.Total = mergePosition(body)
	}
	if kind != "sync" {
		id, ok := s.packages[subject]
		if !ok {
			parsed, err := atom.Parse(subject)
			if err != nil || parsed.Version == nil {
				return entry{}, true, fmt.Errorf("invalid package")
			}
			id = identity{pkg: parsed.CP(), cpv: parsed.CPV(), repo: parsed.Repo}
			id.excluded = s.match != nil && !s.match(id.pkg, id.cpv)
			if len(s.packages) < 65536 {
				s.packages[strings.Clone(subject)] = id
			}
		}
		if id.excluded {
			return entry{}, true, nil
		}
		event.Package, event.CPV, event.Repository = id.pkg, id.cpv, id.repo
	}
	if subject == "" {
		return entry{}, true, fmt.Errorf("missing subject")
	}
	stamp := time.Unix(unix, 0).UTC()
	if !finish {
		event.StartedAt = &stamp
	}
	key := strings.Join([]string{kind, event.CPV, event.Package, event.Repository, root}, "\x00")
	return entry{stamp: stamp, event: event, key: key, finish: finish}, true, nil
}

// EventTime uses the completion time only when the start was outside the log.
func EventTime(event Event) time.Time {
	if event.StartedAt != nil {
		return *event.StartedAt
	}
	if event.FinishedAt != nil {
		return *event.FinishedAt
	}
	return time.Time{}
}
