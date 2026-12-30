//go:build tui

package main

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/airencracken/gentooling"
)

// Keep browsing local by default. The hosted shortcut adds configured
// indexes to the local review, never enables package-specific inspection.
func deskBinaries(ctx context.Context, req screenRequest) (deskPage, error) {
	var args []string
	if req.arg != "" {
		args = strings.Split(req.arg, "\x00")
	}
	kind := "plan"
	if req.name == "binary-check" {
		kind = "binary"
	}
	var msg strings.Builder
	review, _ := parseBinaryReview(kind, args, &msg)
	if review == nil || review.machine {
		return deskPage{}, fmt.Errorf("invalid binary review. %s", msg.String())
	}
	var p deskPage
	if kind == "binary" {
		r, err := loadBinaryAudit(ctx, review.filters, review.targets)
		if err != nil {
			return p, err
		}
		p = binaryCheckPage(r)
	} else {
		if *resolverTimeout > 0 {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, *resolverTimeout)
			defer cancel()
		}
		r, err := auditUpdatePlan(ctx, review.targets, review.filters)
		if err != nil {
			return p, err
		}
		p = binaryPlanPage(r)
	}
	if len(review.filters.binaries.hosts) == 0 {
		hosted := req
		hosted.arg = strings.Join(append([]string{"--binaries", "--binhost", "configured"}, args...), "\x00")
		for i := range p.rows {
			p.rows[i].action("H", "fetch configured indexes", hosted)
		}
		p.summary += "   Local cache"
	}
	return p, ctx.Err()
}

func binaryBars(source, other float64, label string) string {
	if source <= 0 || other <= 0 {
		return ""
	}
	peak := max(source, other)
	bar := func(v float64) string {
		n := max(1, int(18*v/peak+0.5))
		return strings.Repeat("█", n) + strings.Repeat("░", 18-n) + "  " + auditSeconds(v)
	}
	return "Source  " + bar(source) + "\n" + label + "  " + bar(other) + "\n"
}

func binaryPlanPage(r planComparison) deskPage {
	p := deskPage{title: "BINARY PLAN", column: "Decision", summary: fmt.Sprintf("%d builds   %d switches   %d removals   %d timed", len(r.Rows), r.Switches, r.Removals, r.SourceTimed)}
	var b strings.Builder
	fmt.Fprintln(&b, "# "+strings.Join(r.Targets, " ")+"   Source vs mixed")
	if r.Deferred != nil {
		fmt.Fprintln(&b, "! Partial update. Deferred actions are excluded.")
	}
	if r.Elapsed != nil {
		b.WriteString(binaryBars(r.Elapsed.Source, r.Elapsed.Mixed, "Mixed "))
	}
	if len(r.Rows) == 0 {
		fmt.Fprintln(&b, "No source builds to compare.")
	} else {
		r.writeSummary(&b)
	}
	fmt.Fprintln(&b, "\nRead only. Check exact builds and signatures before installing.")
	for _, w := range r.Warnings {
		fmt.Fprintln(&b, "!", reportText(w))
	}
	p.add("Update comparison", "summary", b.String())
	columns := newBinaryColumns(&p)
	// Group recommendations first, then near misses, then source-only builds.
	rows := slices.Clone(r.Rows)
	rank := func(x planChoice) int {
		if x.Switch {
			return 0
		}
		if x.Candidate != nil {
			return 1
		}
		return 2
	}
	slices.SortStableFunc(rows, func(a, b planChoice) int { return rank(a) - rank(b) })
	for _, x := range rows {
		tag := "source"
		switch {
		case x.Omitted:
			tag = "omitted"
		case x.Switch:
			tag = "binary"
		case x.Candidate != nil:
			tag = "review"
		}
		b.Reset()
		fmt.Fprintf(&b, "# %s:%s::%s\n%s\n", x.CPV, x.Slot, x.Repository, reportText(x.Reason))
		if x.TimingCPV != "" && x.TimingCPV != x.CPV {
			fmt.Fprintln(&b, "Source estimate from", x.TimingCPV)
		}
		if x.Candidate != nil {
			writeBinaryDetail(&b, *x.Candidate)
		} else if x.SourceSeconds > 0 {
			fmt.Fprintln(&b, "Source estimate  ", auditSeconds(x.SourceSeconds))
		}
		row := p.add(x.CPV, tag, b.String())
		row.local = x.Candidate != nil
		columns.record(len(p.rows)-1, x.Candidate, x.SourceSeconds)
	}
	return p
}

func binaryCheckPage(r worldAuditReport) deskPage {
	p := deskPage{title: "BINARY PACKAGES", column: "Metadata", summary: "Compared with installed builds   Preview dependencies separately"}
	columns := newBinaryColumns(&p)
	for _, item := range r.Rows {
		for _, c := range item.Binaries {
			tag := "review"
			switch {
			case c.CPV == "":
				tag = "missing"
			case len(c.Blockers) > 0:
				tag = "blocked"
			case len(c.USE) > 0:
				tag = "USE diff"
			case c.Verification == "index":
				tag = "index only"
			}
			var b strings.Builder
			fmt.Fprintln(&b, "# Installed   "+item.CPV)
			writeBinaryDetail(&b, c)
			for _, w := range r.Warnings {
				fmt.Fprintln(&b, "!", reportText(w))
			}
			row := p.add(item.CPV+"   "+reportText(c.Source), tag, b.String())
			row.local = c.CPV != ""
			columns.record(len(p.rows)-1, &c, 0)
		}
	}
	return p
}

type binaryColumns struct{ source, savings, size, use map[int]sortValue }

func newBinaryColumns(p *deskPage) binaryColumns {
	return binaryColumns{p.sortColumn("Source time", true), p.sortColumn("Savings", true), p.sortColumn("Binary size", true), p.sortColumn("USE changes", true)}
}

func (cols binaryColumns) record(i int, c *auditBinary, source float64) {
	if c != nil && c.CPV != "" {
		if c.Size > 0 {
			cols.size[i] = sortValue{number: c.Size, label: formatSize(c.Size)}
		}
		cols.use[i] = sortCount(len(c.USE))
		if t := c.Timing; t != nil {
			if source <= 0 {
				source = t.Source
			}
			if t.Saved != nil && *t.Saved > 0 {
				cols.savings[i] = sortSeconds(*t.Saved)
			}
		}
	}
	if source > 0 {
		cols.source[i] = sortSeconds(source)
	}
}

func writeBinaryDetail(b *strings.Builder, c auditBinary) {
	if c.CPV == "" {
		fmt.Fprintln(b, "No readable same-slot binary at this version or newer from", reportText(c.Source))
		return
	}
	fmt.Fprintf(b, "# Binary   %s\n%s", reportText(c.CPV), reportText(c.Source))
	if c.BuildID != "" {
		fmt.Fprint(b, "   Build ", reportText(c.BuildID))
	}
	if c.Size > 0 {
		fmt.Fprint(b, "   ", formatSize(c.Size))
	}
	fmt.Fprintln(b)
	if t := c.Timing; t != nil && t.SourceSamples > 0 && t.BinarySamples > 0 {
		fmt.Fprintln(b, "\n# Median merge time before downloads")
		b.WriteString(binaryBars(t.Source, t.Binary, "Binary"))
	}
	fmt.Fprintln(b, "\n# USE")
	if len(c.USE) == 0 {
		fmt.Fprintln(b, "Enabled flags match.")
	}
	for _, sign := range []string{"+", "-"} {
		var names []string
		for _, f := range c.USE {
			if strings.HasPrefix(f, sign) {
				names = append(names, strings.TrimPrefix(f, sign))
			}
		}
		if len(names) > 0 {
			fmt.Fprintln(b, sign, reportText(strings.Join(names, " ")))
		}
	}
	fmt.Fprintln(b, "\n# Build settings")
	for _, s := range c.displaySettings() {
		switch s.Status {
		case gentooling.BuildChanged:
			fmt.Fprintf(b, "%s (%s)\n- %q\n+ %q\n", s.Name, s.Basis, s.Local, s.Binary)
		case gentooling.BuildUnknown:
			fmt.Fprintln(b, "! Missing metadata  ", s.Name)
		default:
			fmt.Fprintln(b, "Match  ", s.Name)
		}
	}
	fmt.Fprintln(b, "\n# Evidence")
	c.writeEvidence(b)
	for _, reason := range c.Blockers {
		fmt.Fprintln(b, "!", reportText(reason))
	}
	if c.Preview != "" {
		fmt.Fprintln(b, "\n$ "+reportText(c.Preview))
	}
}
