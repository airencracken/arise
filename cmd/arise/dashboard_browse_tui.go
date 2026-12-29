//go:build tui

package main

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
)

func deskBrowse(b browseList) deskPage {
	p := deskPage{title: b.title, summary: b.summary, column: b.column}
	p.browseColumns(b)
	for _, item := range b.rows {
		r := p.add(item.Name, item.Status, item.text)
		if abi, ok := item.Data["abi"].(string); ok {
			r.next = screenRequest{name: "library-members", arg: item.Name, flag: abi}
			continue
		}
		if item.owner != "" {
			if cat, pkg, _, err := atom.SplitCPV(item.owner); err == nil {
				r.next = screenRequest{name: "search", arg: cat + "/" + pkg}
				r.action("w", "why", screenRequest{name: "why", arg: "=" + item.owner})
			}
		}
	}
	return p
}

func deskUse(ctx context.Context, flag string) (deskPage, error) {
	b, err := browseUse(ctx, flag)
	p := deskBrowse(b)
	if flag == "" && !b.incomplete {
		p.summary = strings.Replace(p.summary, "--flag NAME", "Enter", 1)
	}
	for i := range p.rows {
		r := &p.rows[i]
		if flag != "" {
			data := b.rows[i].Data
			r.action("p", "preview", screenRequest{name: "explore", arg: data["package"].(string) + ":" + data["slot"].(string), flag: flag})
			r.action("w", "why", screenRequest{name: "why", arg: "=" + r.name})
		} else {
			r.next = screenRequest{name: "flag", arg: r.name}
			r.action("+", "world on", screenRequest{name: "world-flag", arg: r.name, flag: "+"})
			r.action("-", "world off", screenRequest{name: "world-flag", arg: r.name, flag: "-"})
		}
	}
	return p, err
}
func deskAlternatives() (deskPage, error) {
	b, err := browseAlternatives()
	p := deskBrowse(b)
	p.add("Repository profiles", "browse", "Compare profile settings.", screenRequest{name: "profile"})
	return p, err
}
func deskOverlays(ctx context.Context, catalog *overlayCatalog) (deskPage, error) {
	b, err := browseOverlays(ctx, catalog)
	p := deskBrowse(b)
	for i := range p.rows {
		r := &p.rows[i]
		if r.tag != "listed" {
			r.local = true
			r.next = screenRequest{name: "search", flag: r.name}
		}
	}
	return p, err
}

// Resolve the complete provider and consumer list even when the parent was
// opened from a single package. Group many object paths under one CPV.
func deskLibraryMembers(ctx context.Context, req screenRequest) (deskPage, error) {
	b, err := browseFiles(ctx, "libraries", "")
	p := deskPage{title: "LIBRARY  /  " + req.arg, column: "Role", summary: req.flag + "   Enter opens a package   w explains why it is installed"}
	if err != nil {
		return p, err
	}
	if b.incomplete {
		p.summary = b.summary
	}
	for _, r := range b.rows {
		if r.Name != req.arg || r.Data["abi"] != req.flag {
			continue
		}
		roles := map[string]string{}
		files := map[string][]string{}
		for _, group := range []struct{ field, label string }{{"providers", "provider"}, {"consumers", "consumer"}} {
			items, _ := r.Data[group.field].([]fileEvidence)
			for _, e := range items {
				if roles[e.Package] == "" {
					roles[e.Package] = group.label
				} else if roles[e.Package] != group.label {
					roles[e.Package] = "both"
				}
				files[e.Package] = append(files[e.Package], group.label+"   "+e.Path)
			}
		}
		names := slices.Sorted(maps.Keys(files))
		for _, role := range []string{"provider", "both", "consumer"} {
			for _, cpv := range names {
				if roles[cpv] != role {
					continue
				}
				row := p.add(cpv, role, "# "+req.arg+"   "+req.flag+"\n"+strings.Join(files[cpv], "\n"))
				if cat, pkg, _, err := atom.SplitCPV(cpv); err == nil {
					row.next = screenRequest{name: "search", arg: cat + "/" + pkg}
					row.action("w", "why", screenRequest{name: "why", arg: "=" + cpv})
				}
			}
		}
		return p, nil
	}
	return p, fmt.Errorf("%s (%s) is no longer in the installed records. Refresh the list", req.arg, req.flag)
}

// Sort the typed report data, never the truncated labels in the list.
func (p *deskPage) browseColumns(b browseList) {
	if len(b.rows) == 0 {
		return
	}
	data := b.rows[0].Data
	switch {
	case data["consumer_packages"] != nil:
		consumers, abi := p.sortColumn("Consumers", true), p.sortColumn("ABI", false)
		for i, r := range b.rows {
			consumers[i] = sortCount(r.Data["consumer_packages"].(int))
			abi[i] = sortValue{label: r.Data["abi"].(string)}
		}
	case data["paths"] != nil:
		owners, paths := p.sortColumn("Owner", false), p.sortColumn("Paths", true)
		for i, r := range b.rows {
			if r.owner != "" {
				owners[i] = sortValue{label: r.owner}
			}
			paths[i] = sortCount(len(r.Data["paths"].([]fileEvidence)))
		}
	case data["enabled"] != nil:
		packages, enabled, disabled := p.sortColumn("Packages", true), p.sortColumn("Enabled", true), p.sortColumn("Disabled", true)
		for i, r := range b.rows {
			on, off, unknown := r.Data["enabled"].(int), r.Data["disabled"].(int), r.Data["unknown"].(int)
			packages[i] = sortCount(on + off + unknown)
			enabled[i], disabled[i] = sortCount(on), sortCount(off)
		}
	case data["installed"] != nil:
		totals := p.sortColumn("Packages", true)
		for i, r := range b.rows {
			totals[i] = sortCount(len(r.Data["installed"].([]string)))
		}
	}
}
