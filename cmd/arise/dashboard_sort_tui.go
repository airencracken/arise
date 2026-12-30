//go:build tui

package main

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/airencracken/arise/internal/vdb"
)

// Keys refer to the original row indices. Sorting only the indices keeps
// previews, actions, and selection identities attached to their source records.
type deskOrder struct {
	key  string
	desc bool
}

type sortValue struct {
	number int64
	label  string
	detail string
}

type sortColumn struct {
	deskOrder
	values  map[int]sortValue
	warning string
}

func (p *deskPage) sortColumn(key string, desc bool) map[int]sortValue {
	values := make(map[int]sortValue)
	p.columns = append(p.columns, sortColumn{deskOrder: deskOrder{key, desc}, values: values})
	return values
}

func (p *deskPage) sortable() bool {
	switch p.request.name {
	case "bugs", "sets", "set-members", "retirement", "slots", "binaries", "binary-check", "overlay-plan", "tui", "search", "use", "flag", "commands", "libraries", "library-members", "overlays", "alternatives", "profile", "doctor", "news", "depclean", "recover", "clean", "dispatch-conf", "versions", "why":
		return p.request.name != "dispatch-conf" || p.request.arg == ""
	}
	return false
}

func (p *deskPage) orders() []deskOrder {
	orders := []deskOrder{{}, {key: "Name"}}
	switch p.request.name {
	case "tui":
		orders = append(orders, deskOrder{key: "Area"})
	case "search":
		orders = append(orders, deskOrder{"Category", false}, deskOrder{"Installed", true})
	case "sets", "set-members", "retirement", "slots", "binaries", "binary-check", "overlay-plan", "flag", "library-members", "depclean":
		orders = append(orders, deskOrder{"Category", false}, deskOrder{"Status", false})
	case "bugs", "news", "overlays", "alternatives", "doctor", "profile", "why", "recover", "versions":
		if p.request.name != "recover" || p.request.arg == "" {
			orders = append(orders, deskOrder{"Status", false})
		}
	}
	for _, col := range p.columns {
		orders = append(orders, col.deskOrder)
	}
	return orders
}

func (o deskOrder) label() string {
	if o.key == "" {
		return "Default order"
	}
	if o.desc {
		return o.key + " ↓"
	}
	return o.key + " ↑"
}

func (p *deskPage) sortOptions() []deskOption {
	var items []deskOption
	for _, o := range p.orders() {
		hint := "A to Z"
		switch o.key {
		case "":
			hint = "Original / best match"
		case "Installed":
			hint = "Installed first"
		case "Built", "Updated", "Date":
			hint = "Newest first"
		case "Compile time":
			hint = "Median · longest first"
		case "Rebuild ETA":
			hint = "Estimate · longest first"
		case "USE flags":
			hint = "Most enabled first"
		case "CFLAGS":
			hint = "Recorded flags A to Z"
		default:
			if o.desc {
				hint = "Largest first"
			}
		}
		if o.key == p.order.key {
			o = p.order
			hint = "Active"
		}
		items = append(items, deskOption{name: o.label(), hint: hint, order: o})
	}
	return items
}

func (p *deskPage) activeColumn() *sortColumn {
	for i := range p.columns {
		if p.columns[i].key == p.order.key {
			return &p.columns[i]
		}
	}
	return nil
}

func (p *deskPage) applyOrder() {
	p.ranked = nil
	if p.order.key == "" {
		return
	}
	column := p.activeColumn()
	// Compute text keys once per row, outside the comparison loop.
	keys := make([]sortValue, len(p.rows))
	p.ranked = make([]int, len(p.rows))
	for i := range p.rows {
		p.ranked[i] = i
		r := &p.rows[i]
		switch p.order.key {
		case "Name":
			name := r.name
			switch p.request.name {
			case "search", "flag", "library-members", "depclean":
				if _, pkg, ok := strings.Cut(name, "/"); ok {
					name = pkg
				}
			}
			keys[i].label = strings.ToLower(name)
		case "Category":
			keys[i].label = strings.ToLower(r.name)
		case "Status", "Area":
			keys[i].label = strings.ToLower(r.tag)
		case "Installed":
			keys[i].label = "no"
			if r.local {
				keys[i].label = "yes"
			}
		default:
			if column != nil {
				keys[i] = column.values[i]
			}
		}
	}
	slices.SortStableFunc(p.ranked, func(i, j int) int {
		if i < p.pinned || j < p.pinned {
			return cmp.Compare(i, j)
		}
		a, b := keys[i], keys[j]
		if (a.label == "") != (b.label == "") {
			if a.label == "" {
				return 1
			}
			return -1
		}
		d := cmp.Compare(a.number, b.number)
		if d == 0 && a.number == 0 && b.number == 0 {
			d = cmp.Compare(a.label, b.label)
		}
		if p.order.desc {
			d = -d
		}
		return cmp.Or(d, cmp.Compare(p.rows[i].name, p.rows[j].name))
	})
}

func (m *dashboard) sortPage(order deskOrder) tea.Cmd {
	p := &m.page
	p.focus = false
	for _, col := range p.columns {
		if col.key == order.key && col.values == nil {
			return m.loadOrdered(p.request, false, order)
		}
	}
	p.order = order
	p.applyOrder()
	p.refilter()
	return nil
}

func sortSeconds(seconds float64) sortValue {
	d := time.Duration(seconds * float64(time.Second))
	return sortValue{number: int64(d), label: (worldEstimate{Seconds: seconds, Packages: 1}).display(1)}
}

func sortCount(n int) sortValue {
	return sortValue{number: int64(n), label: strconv.Itoa(n)}
}

func sortDate(t time.Time) sortValue {
	return sortValue{number: t.Unix(), label: t.Local().Format("2006-01-02")}
}

const (
	sortCompile = "Compile time"
	sortRebuild = "Rebuild ETA"
	sortCFlags  = "CFLAGS"
	sortUse     = "USE flags"
)

// Package rows represent a CP. Use a single recorded build for all its
// settings, even when several slots or repositories are installed.
func (p *deskPage) packageColumns(pkgs []vdb.Package, repo string) {
	p.builds = map[string]vdb.Package{}
	for _, pkg := range pkgs {
		if repo != "" && pkg.Repository != repo {
			continue
		}
		cp := pkg.CP()
		prev, ok := p.builds[cp]
		if ok && (prev.BuildTime > pkg.BuildTime || prev.BuildTime == pkg.BuildTime && prev.Counter > pkg.Counter) {
			continue
		}
		p.builds[cp] = vdb.Package{Category: pkg.Category, Package: pkg.Package, Version: pkg.Version, Repository: pkg.Repository, BuildTime: pkg.BuildTime, Counter: pkg.Counter}
	}
	built := p.sortColumn("Built", true)
	origin := p.sortColumn("Repository", false)
	for i, r := range p.rows {
		if pkg, ok := p.builds[r.name]; ok {
			if pkg.BuildTime > 0 {
				built[i] = sortDate(time.Unix(pkg.BuildTime, 0))
			}
			if pkg.Repository != "" {
				origin[i] = sortValue{label: pkg.Repository}
			}
		}
	}
	for _, o := range []deskOrder{{sortCompile, true}, {sortRebuild, true}, {sortUse, true}, {sortCFlags, false}} {
		p.columns = append(p.columns, sortColumn{deskOrder: o})
	}
}

func (p *deskPage) prepareOrder(ctx context.Context) error {
	col := p.activeColumn()
	if col == nil || col.values != nil {
		return nil
	}
	col.values = map[int]sortValue{}
	if col.key == sortCFlags || col.key == sortUse {
		return p.readSortFlags(ctx, col)
	}
	installed := map[string]vdb.Package{}
	for _, pkg := range p.builds {
		installed[pkg.CPV()] = pkg
	}
	o := worldAuditOptions{sort: "compile", now: time.Now()}
	var report worldAuditReport
	if col.key == sortCompile {
		times, err := report.readCompile(ctx, o, installed)
		if err != nil {
			return err
		}
		for i, r := range p.rows {
			if s, ok := times[p.builds[r.name].CPV()]; ok {
				col.values[i] = sortSeconds(s)
			}
		}
	} else {
		times, err := report.readTimes(ctx, o, installed)
		if err != nil {
			return err
		}
		for i, r := range p.rows {
			if t := times[p.builds[r.name].CPV()].prediction; t.Samples > 0 {
				col.values[i] = sortSeconds(t.Seconds)
			}
		}
	}
	if len(report.Warnings) > 0 {
		col.warning = strings.Join(report.Warnings, " ")
	}
	return nil
}

func (p *deskPage) readSortFlags(ctx context.Context, col *sortColumn) error {
	db, err := os.OpenRoot(*vdbDir)
	if err != nil {
		return err
	}
	defer db.Close()
	field := "CFLAGS"
	if col.key == sortUse {
		field = "USE"
	}
	invalid := 0
	for i, r := range p.rows {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		pkg, ok := p.builds[r.name]
		if !ok {
			continue
		}
		value, err := installedSetting(db, pkg.CPV(), field)
		if err != nil {
			if !os.IsNotExist(err) {
				invalid++
			}
			continue
		}
		flags := strings.Fields(value)
		if field == "USE" {
			flags = slices.DeleteFunc(flags, func(f string) bool { return strings.HasPrefix(f, "-") })
			slices.Sort(flags)
			flags = slices.Compact(flags)
			v := sortCount(len(flags))
			v.detail = strings.Join(flags, " ")
			col.values[i] = v
		} else if len(flags) > 0 {
			col.values[i] = sortValue{label: strings.Join(flags, " ")}
		}
	}
	if invalid > 0 {
		col.warning = fmt.Sprintf("%d unreadable %s records.", invalid, field)
	}
	return nil
}

func (p *deskPage) sortDetail(r *deskRow) string {
	col := p.activeColumn()
	if col == nil || p.visible[p.cursor] < p.pinned {
		return ""
	}
	v, ok := col.values[p.visible[p.cursor]]
	if !ok {
		v.label = "unknown"
	}
	line := col.key + "   " + v.label
	if v.detail != "" {
		line += "   " + v.detail
	}
	if pkg, ok := p.builds[r.name]; ok {
		line += "   " + pkg.CPV()
	}
	if col.warning != "" {
		line += "\n! " + col.warning
	}
	return line + "\n"
}
