//go:build tui

package main

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/sergi/go-diff/diffmatchpatch"
)

type configPair struct {
	local, incoming string
	changed         bool
}

// Align blocks of removed and inserted lines between unchanged anchors.
// The display never supplies input to the settings parser or writer.
func configDiff(local, incoming string) []configPair {
	d := diffmatchpatch.New()
	a, b, lines := d.DiffLinesToChars(local, incoming)
	var pairs []configPair
	var old, fresh []string
	flush := func() {
		for len(old)+len(fresh) > 0 {
			row := configPair{changed: true}
			if len(old) > 0 {
				row.local, old = old[0], old[1:]
			}
			if len(fresh) > 0 {
				row.incoming, fresh = fresh[0], fresh[1:]
			}
			pairs = append(pairs, row)
		}
	}
	for _, chunk := range d.DiffCharsToLines(d.DiffMain(a, b, false), lines) {
		for s := range strings.SplitAfterSeq(chunk.Text, "\n") {
			if s == "" {
				continue
			}
			line := reportText(strings.ReplaceAll(strings.TrimSuffix(s, "\n"), "\t", "    "))
			if !strings.HasSuffix(s, "\n") {
				line += " [no newline]"
			}
			switch chunk.Type {
			case diffmatchpatch.DiffDelete:
				old = append(old, "- "+line)
			case diffmatchpatch.DiffInsert:
				fresh = append(fresh, "+ "+line)
			default:
				flush()
				pairs = append(pairs, configPair{local: "  " + line, incoming: "  " + line})
			}
		}
	}
	flush()
	return pairs
}

func configLines(pairs []configPair, width int) []string {
	if width < 48 {
		lines := []string{"- Local", "+ Incoming"}
		for _, pair := range pairs {
			if pair.local != "" {
				lines = append(lines, strings.Split(ansi.Wrap(pair.local, width, ""), "\n")...)
			}
			if pair.changed && pair.incoming != "" {
				lines = append(lines, strings.Split(ansi.Wrap(pair.incoming, width, ""), "\n")...)
			}
		}
		return lines
	}
	w := (width - 3) / 2
	lines := []string{terminalCell("  Local", w) + " │   Incoming"}
	for _, pair := range pairs {
		a, b := strings.Split(ansi.Wrap(pair.local, w, ""), "\n"), strings.Split(ansi.Wrap(pair.incoming, w, ""), "\n")
		for i := 0; i < max(len(a), len(b)); i++ {
			var l, r string
			if i < len(a) {
				l = a[i]
			}
			if i < len(b) {
				r = b[i]
			}
			lines = append(lines, terminalCell(l, w)+" │ "+r)
		}
	}
	return lines
}
