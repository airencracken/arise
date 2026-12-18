package main

import (
	"bytes"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/airencracken/arise/internal/mergehistory"
)

const (
	historyCommonFields = "<kind> <package> <repo> <root>"
	historyEventFields  = "<date> <start> <end> <subject> <atom> <cpv> <status>"
	historyTimingFields = "<duration> <compact> <seconds>"
	historyStatsFields  = "<runs> <samples> <incomplete> <median> <average> <p90> <total>"
)

type historyPiece struct {
	literal string
	field   string
}

type historyFormat []historyPiece

// Parse once, before opening any logs. Values read from the logs are always
// data, even when they look like placeholders or backslash escapes.
func parseHistoryFormat(pattern, mode string) (historyFormat, error) {
	if pattern == "default" {
		return nil, nil
	}
	if pattern == "" {
		return nil, fmt.Errorf("--format requires a nonempty pattern")
	}
	fields := historyEventFields + " " + historyTimingFields
	if mode == "stats" {
		if pattern == "compact" {
			return nil, fmt.Errorf("--format compact is for list and incomplete. For stats try --format '<package> <median> <total>'")
		}
		fields = historyStatsFields
	} else if pattern == "compact" {
		pattern = "<date>  <kind>  <compact>  <subject>"
	}
	allowed := strings.Fields(historyCommonFields + " " + fields)
	var parts historyFormat
	var literal strings.Builder
	for len(pattern) > 0 {
		switch {
		case strings.HasPrefix(pattern, "<<"):
			literal.WriteByte('<')
			pattern = pattern[2:]
		case pattern[0] == '<':
			end := strings.IndexByte(pattern, '>')
			if end < 0 {
				return nil, fmt.Errorf("--format: unterminated field %q", pattern)
			}
			field := pattern[:end+1]
			if !slices.Contains(allowed, field) {
				return nil, fmt.Errorf("--format: invalid %s field %q (choose from %s)", mode, field, strings.Join(allowed, " "))
			}
			parts = append(parts, historyPiece{literal.String(), field})
			literal.Reset()
			pattern = pattern[end+1:]
		case strings.HasPrefix(pattern, `\n`):
			literal.WriteByte('\n')
			pattern = pattern[2:]
		case strings.HasPrefix(pattern, `\t`):
			literal.WriteByte('\t')
			pattern = pattern[2:]
		case strings.HasPrefix(pattern, `\\`):
			literal.WriteByte('\\')
			pattern = pattern[2:]
		default:
			literal.WriteByte(pattern[0])
			pattern = pattern[1:]
		}
	}
	tail := literal.String()
	if !strings.HasSuffix(tail, "\n") {
		tail += "\n"
	}
	return append(parts, historyPiece{literal: tail}), nil
}

func (format historyFormat) write(out *bytes.Buffer, doc historyDocument, loc *time.Location) {
	for i := range doc.Events {
		e := &doc.Events[i]
		for _, part := range format {
			out.WriteString(part.literal)
			switch part.field {
			case "<date>":
				out.WriteString(mergehistory.EventTime(*e).In(loc).Format(time.DateTime))
			case "<start>":
				if e.StartedAt != nil {
					out.WriteString(e.StartedAt.In(loc).Format(time.DateTime))
				}
			case "<end>":
				if e.FinishedAt != nil {
					out.WriteString(e.FinishedAt.In(loc).Format(time.DateTime))
				}
			case "<atom>":
				out.WriteString(historyAtom(*e))
			case "<subject>":
				out.WriteString(historySubject(*e))
			case "<cpv>":
				out.WriteString(historyText(e.CPV))
			case "<status>":
				out.WriteString(e.Status)
			case "<seconds>":
				if e.DurationSeconds != nil {
					out.WriteString(strconv.FormatInt(*e.DurationSeconds, 10))
				}
			case "<duration>", "<compact>":
				if e.DurationSeconds == nil {
					out.WriteString("unknown")
				} else if part.field == "<duration>" {
					out.WriteString(historyDuration(*e.DurationSeconds))
				} else {
					out.WriteString(compactHistoryDuration(*e.DurationSeconds))
				}
			default:
				out.WriteString(historyCommonField(part.field, e.Kind, e.Package, e.Repository, e.Root))
			}
		}
	}
	for i := range doc.Statistics {
		s := &doc.Statistics[i]
		for _, part := range format {
			out.WriteString(part.literal)
			switch part.field {
			case "<runs>":
				out.WriteString(strconv.Itoa(s.Completed))
			case "<samples>":
				out.WriteString(strconv.Itoa(s.Samples))
			case "<incomplete>":
				out.WriteString(strconv.Itoa(s.Incomplete))
			case "<median>":
				out.WriteString(historyStatistic(s.Samples, s.MedianSeconds))
			case "<average>":
				out.WriteString(historyStatistic(s.Samples, s.MeanSeconds))
			case "<p90>":
				out.WriteString(historyStatistic(s.Samples, float64(s.P90Seconds)))
			case "<total>":
				out.WriteString(historyStatistic(s.Samples, float64(s.TotalSeconds)))
			default:
				out.WriteString(historyCommonField(part.field, s.Kind, s.Package, s.Repository, s.Root))
			}
		}
	}
}

func historyCommonField(field, kind, pkg, repo, root string) string {
	switch field {
	case "<kind>":
		return kind
	case "<package>":
		return historyText(pkg)
	case "<repo>":
		return historyText(repo)
	case "<root>":
		return historyText(root)
	}
	return ""
}
