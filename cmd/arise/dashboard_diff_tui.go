//go:build tui

package main

import (
	"fmt"
	"strconv"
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

// Keep terminal styling out of the layout. Switching themes repaints only
// visible rows, and changes spanning several wrapped lines stay aligned.
type diffLayout struct {
	width, column, digits int
	rows                  []configPair
	starts                []int
	removed, added        int
	selected              int
}

func (p *deskPage) showingDiff() bool {
	r := p.current()
	return r != nil && r.diff != nil
}

func (p *deskPage) jumpDiff(back bool) {
	d := p.comparison
	if d == nil || len(d.starts) == 0 {
		return
	}
	i := d.selected + 1
	if back {
		i = max(0, d.selected) - 1
	}
	d.selected = (i + len(d.starts)) % len(d.starts)
	p.scroll = min(p.limit, max(0, d.starts[d.selected]-1))
}

func layoutDiff(pairs []configPair, width int) *diffLayout {
	d := &diffLayout{width: width, digits: max(2, len(strconv.Itoa(len(pairs)))), selected: -1}
	d.column = width
	if width >= 56 {
		d.column = (width - 3) / 2
	}
	before, after := 0, 0
	for i, pair := range pairs {
		if pair.changed && (i == 0 || !pairs[i-1].changed) {
			d.starts = append(d.starts, len(d.rows))
		}
		var a, b []string
		if pair.local != "" {
			before++
			a = d.wrap(pair.local, before)
			if pair.changed {
				d.removed++
			}
		}
		if pair.incoming != "" {
			after++
			b = d.wrap(pair.incoming, after)
			if pair.changed {
				d.added++
			}
		}
		if d.column == width {
			for _, line := range a {
				d.rows = append(d.rows, configPair{local: line, changed: pair.changed})
			}
			if pair.changed {
				for _, line := range b {
					d.rows = append(d.rows, configPair{incoming: line, changed: true})
				}
			}
			continue
		}
		for j := 0; j < max(len(a), len(b)); j++ {
			row := configPair{changed: pair.changed}
			if j < len(a) {
				row.local = a[j]
			}
			if j < len(b) {
				row.incoming = b[j]
			}
			d.rows = append(d.rows, row)
		}
	}
	return d
}

func (d *diffLayout) wrap(text string, number int) []string {
	parts := strings.Split(ansi.Wrap(text, d.column-d.digits-1, ""), "\n")
	parts[0] = fmt.Sprintf("%*d %s", d.digits, number, parts[0])
	for i := 1; i < len(parts); i++ {
		parts[i] = strings.Repeat(" ", d.digits+1) + parts[i]
	}
	return parts
}

func (m *dashboard) diffNotes(pairs []configPair, width, room int) []string {
	p := &m.page
	d := p.comparison
	if d == nil || d.width != width {
		next := layoutDiff(pairs, width)
		if d != nil && d.selected >= 0 {
			next.selected = d.selected
			p.scroll = max(0, next.starts[next.selected]-1)
		}
		d = next
		p.comparison = d
	}
	p.limit = max(0, len(d.rows)-room+1)
	p.scroll = min(p.limit, p.scroll)
	a, b := fmt.Sprintf("Local  −%d", d.removed), fmt.Sprintf("Incoming  +%d", d.added)
	if width == d.column && d.digits > 3 {
		a = "Local"
		b = "Incoming"
	}
	divider := m.muted(" │ ")
	if width != d.column {
		a = terminalCell(a, d.column)
	}
	header := m.danger(a) + divider + m.positive(b)
	if d.selected >= 0 {
		header += m.accent(fmt.Sprintf("  %d/%d", d.selected+1, len(d.starts)))
	}
	out := []string{header}
	for i := p.scroll; i < len(d.rows) && len(out) < room; i++ {
		row := d.rows[i]
		left, right := row.local, row.incoming
		if d.column != width {
			left = terminalCell(left, d.column)
		}
		if row.changed {
			left, right = m.danger(left), m.positive(right)
		} else {
			left, right = m.muted(left), m.muted(right)
		}
		join := ""
		if d.column != width {
			join = divider
		}
		if d.selected >= 0 && i == d.starts[d.selected] {
			if d.column != width {
				join = m.selected(" > ")
			} else {
				selected := left + right
				out = append(out, m.selected(ansi.Strip(selected)))
				continue
			}
		}
		out = append(out, left+join+right)
	}
	return out
}
