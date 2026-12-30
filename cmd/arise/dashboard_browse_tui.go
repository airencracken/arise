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
func deskOverlays(ctx context.Context, catalog *overlayCatalog, set string) (deskPage, error) {
	b, err := browseOverlays(ctx, catalog)
	p := deskBrowse(b)
	if set != "" {
		p.summary = "p previews " + set + " without the selected repository"
	}
	for i := range p.rows {
		r := &p.rows[i]
		if r.tag == "configured" {
			r.action("p", "preview without", screenRequest{name: "overlay-plan", arg: r.name, flag: set})
		}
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
	case data["installed"] != nil && data["slots"] == nil:
		totals := p.sortColumn("Packages", true)
		for i, r := range b.rows {
			totals[i] = sortCount(len(r.Data["installed"].([]string)))
		}
	}
}

func deskOverlayPlan(ctx context.Context, name, set string) (deskPage, error) {
	if set == "" {
		set = "@world"
	}
	p := deskPage{title: "OVERLAY  /  " + name, summary: "Preview " + set + " without " + name + "   Read only"}
	r, err := compareOverlayPlans(ctx, name, set)
	if err != nil {
		return p, err
	}
	p.overview = r.overview()
	p.add("Impact summary", set, p.overview)
	for _, x := range r.Installed {
		tag := x.Status
		if x.Downgrade {
			tag = "downgrade"
		} else if x.Rebuild != "" {
			tag = "rebuild"
		}
		row := p.add(x.CPV, tag, x.CPV+":"+x.Slot+"::"+name+"\n\n"+x.detail())
		row.action("w", "why installed", screenRequest{name: "why", arg: "=" + x.CPV})
	}
	for _, row := range r.changes() {
		p.add(row.name, row.kind, row.kind+"   "+row.name+"\n"+row.detail)
	}
	return p, nil
}

func deskSetsAndSlots(ctx context.Context, req screenRequest) (deskPage, error) {
	var b browseList
	var err error
	if req.name == "retirement" {
		b, err = browseRetirement(ctx, req.arg)
		if err != nil {
			return deskPage{}, err
		}
		return retirementPage(b), nil
	}
	if req.name == "sets" || req.name == "set-members" {
		b, err = browseSets(req.arg)
		if err == nil && req.name == "set-members" {
			return memberPage(b.rows[0]), nil
		}
	} else {
		b, err = browseSlots(ctx, req.arg)
	}
	if err != nil {
		return deskPage{}, err
	}
	p := deskBrowse(b)
	if req.name == "slots" && req.arg != "" {
		return slotDetailPage(b), nil
	}
	if req.name == "sets" {
		sizes := p.sortColumn("Targets", true)
		for i, item := range b.rows {
			members, ok := item.Data["members"].([]string)
			if !ok {
				continue
			}
			sizes[i] = sortCount(len(members))
			row := &p.rows[i]
			if len(members) > 0 {
				row.action("m", "members", screenRequest{name: "set-members", arg: item.Name})
			}
			if reviewSetMembers(item.Name) {
				row.next = screenRequest{name: "set-members", arg: item.Name}
				continue
			}
			row.next = screenRequest{name: "explore", arg: item.Name}
			row.action("b", "binaries", screenRequest{name: "binaries", arg: item.Name})
			row.action("o", "overlays", screenRequest{name: "overlays", flag: item.Name})
		}
	} else {
		counts, users := p.sortColumn("Slots", true), p.sortColumn("Bound consumers", true)
		for i, item := range b.rows {
			counts[i] = sortCount(item.Data["slots"].(int))
			users[i] = sortCount(item.Data["bound_consumers"].(int))
			row := &p.rows[i]
			row.next = screenRequest{name: "slots", arg: item.Name}

			if len(item.Data["installed"].([]slotRecord)) > 0 {
				row.action("w", "why", screenRequest{name: "why", arg: item.Name})
			}
		}
	}
	return p, nil
}

// A slot change is easier to judge beside the matching installed version.
func slotDetailPage(b browseList) deskPage {
	p := deskPage{title: "SLOTS  /  " + b.rows[0].Name, summary: b.summary, column: "Effect"}
	item := b.rows[0]
	records := item.Data["installed"].([]slotRecord)
	recipes, _ := item.Data["recipes"].([]slotRecipe)
	for _, record := range records {
		text, _, _ := describeSlots([]slotRecord{record}, nil)
		row := p.add(record.CPV, "installed", text, screenRequest{name: "why", arg: "=" + record.CPV})
		row.local = true
		row.action("d", "retirement", screenRequest{name: "retirement", arg: "=" + record.CPV})
		row.action("b", "binaries", screenRequest{name: "binary-check", arg: item.Name})
	}
	for _, recipe := range recipes {
		if recipe.Effect == "installed" {
			continue
		}
		var affected []slotRecord
		for _, record := range records {
			if record.Slot == recipe.Slot {
				affected = append(affected, record)
			}
		}
		text, _, _ := describeSlots(affected, nil)
		hint := "Shares a slot with the installed version. The subslot stays the same."
		switch recipe.Effect {
		case "new slot":
			hint = "No installed version occupies this slot. Check the preview for blockers."
		case "subslot change":
			hint = "Replaces the installed version in this slot. Bound consumers may need rebuilds."
		}
		label := recipe.CPV + "::" + recipe.Repository
		p.add(label, recipe.Effect, "# "+label+"\nSlot "+recipe.Slot+"   Subslot "+recipe.Subslot+"\n"+hint+"\n\n"+text, screenRequest{name: "explore", arg: "=" + label})
	}
	return p
}

// These sets describe slots that need investigation. An ordinary update
// can legitimately keep the installed version, even for @downgrade.
func reviewSetMembers(name string) bool { return name == "@downgrade" || name == "@unavailable" }

func memberPage(item browseRow) deskPage {
	p := deskPage{title: "MEMBERS  /  " + item.Name, summary: item.Data["description"].(string), column: "Slot"}
	if item.Name == "@downgrade" {
		p.summary = "Press v to compare slots, then Enter on the exact lower version to preview the downgrade."
	}
	for _, member := range item.Data["members"].([]string) {
		a, err := atom.ParsePackageAtom(member)
		if err != nil {
			p.add(member, "invalid", err.Error())
			continue
		}
		slot := a.Slot
		if slot == "" {
			slot = "any"
		}
		row := p.add(member, slot, "# "+member+"\nCompare all slots with v or press Enter for versions.", screenRequest{name: "versions", arg: a.CP(), flag: a.Repo})
		row.action("v", "slots", screenRequest{name: "slots", arg: a.CP()})
		row.action("w", "why", screenRequest{name: "why", arg: member})
		if !reviewSetMembers(item.Name) {
			row.action("p", "preview", screenRequest{name: "explore", arg: member})
		}
	}
	return p
}

func retirementPage(b browseList) deskPage {
	p := deskBrowse(b)
	item := b.rows[0]
	review := item.Data["retirement"].(keepReview)
	p.rows[0].next = screenRequest{name: "why", arg: item.Name}
	for _, c := range review.Consumers {
		reasons := c.reasons()
		if len(reasons) == 0 {
			continue
		}
		row := p.add(c.CPV, "consumer", strings.Join(reasons, "\n"), screenRequest{name: "why", arg: "=" + c.CPV})
		if c.Candidate != "" {
			row.action("p", "preview rebuild", screenRequest{name: "explore", arg: "=" + c.Candidate})
		}
	}
	return p
}
