//go:build tui

package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/bugzilla"
)

func (r *deskRow) bugAction(cpv string) {
	// Keep the version for local ranking and show exactly what leaves the host.
	cat, pn, _, err := atom.SplitCPV(cpv)
	if err == nil {
		r.action("B", "bugs", screenRequest{name: "bugs", arg: cpv, flag: cat + "/" + pn})
	}
}

func (p *deskPage) openBugs() bool {
	return p.request.name == "bugs" && p.request.flag != "all"
}

func deskBugs(ctx context.Context, req screenRequest) (deskPage, error) {
	q, _, err := parseBugs(strings.Split(req.arg, "\x00"))
	if err != nil {
		return deskPage{}, err
	}
	result, err := bugzilla.Search(ctx, nil, q)
	if err != nil {
		return deskPage{}, err
	}
	return bugPage(result), nil
}

func bugPage(result bugzilla.Result) deskPage {
	p := deskPage{title: "GENTOO BUGZILLA", column: "Status", summary: bugHeading(result)}
	updated := p.sortColumn("Updated", true)
	severity := p.sortColumn("Severity", false)
	for i, b := range result.Bugs {
		date := b.Changed.UTC().Format(time.DateTime) + " UTC"
		updated[i] = sortValue{number: b.Changed.Unix(), label: b.Changed.UTC().Format(time.DateOnly)}
		severity[i] = sortValue{label: b.Severity}
		title := reportText(b.Summary)
		status := bugStatus(b)
		text := fmt.Sprintf("# Bug %d\n%s\n\n%s\n%s  ·  %s\nUpdated %s\n\n%s", b.ID, title, status, reportText(b.Component), reportText(b.Severity), date, b.URL)
		p.add(fmt.Sprintf("#%d  %s", b.ID, title), status, text)
	}
	if len(p.rows) == 0 {
		p.overview = "No matching reports."
		if !result.Query.All {
			p.overview += " Press A to include closed reports."
		}
	}
	return p
}
