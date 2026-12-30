//go:build tui

package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// The original proposal already excludes dependencies of retained consumers.
// Keeping additional consumers can therefore only shrink that proposal.
// Walk the very same installed, recipe and ELF edges used by cleanup.Select.
// This projection has no approval digest. A fresh CLI check orders removals.
type cleanupRetention struct {
	pins       map[string]bool
	edges      map[string][]graphEdge
	candidates map[string]int
	original   []deskRow
	summary    string
	costs      map[string]cleanupCost
}

func newCleanupRetention(p *deskPage, plan cleanupPreview, costs map[string]cleanupCost) *cleanupRetention {
	c := &cleanupRetention{pins: map[string]bool{}, edges: map[string][]graphEdge{}, candidates: map[string]int{}, original: slices.Clone(p.rows), summary: p.summary, costs: costs}
	for i, r := range p.rows {
		if r.tag == "uninstall" {
			c.candidates[r.name] = i
		}
	}
	for _, e := range plan.edges {
		if _, ok := c.candidates[e.to]; ok {
			c.edges[e.from] = append(c.edges[e.from], e)
		}
	}
	return c
}

func (c *cleanupRetention) command() string {
	var b strings.Builder
	b.WriteString("arise --pretend depclean")
	for _, cpv := range slices.Sorted(maps.Keys(c.pins)) {
		b.WriteString(" --keep =" + cpv)
	}
	return b.String()
}

func (c *cleanupRetention) closure() map[string]string {
	reasons := map[string]string{}
	queue := slices.Sorted(maps.Keys(c.pins))
	for _, id := range queue {
		reasons[id] = "Kept by request"
	}
	for i := 0; i < len(queue); i++ {
		for _, e := range c.edges[queue[i]] {
			if _, seen := reasons[e.to]; seen {
				continue
			}
			reasons[e.to] = "Needed by " + e.from + " (" + e.kind + ")"
			queue = append(queue, e.to)
		}
	}
	return reasons
}

func cleanupLogicalSize(bytes int64, skipped int) string {
	if skipped != 0 {
		return formatSize(bytes) + " logical (partial)"
	}
	return formatSize(bytes) + " logical"
}

func (p *deskPage) toggleRetention(reset bool) bool {
	c, r := p.retention, p.current()
	switch {
	case reset:
		clear(c.pins)
	case r == nil:
		return false
	case c.pins[r.name]:
		delete(c.pins, r.name)
	default:
		if _, ok := c.candidates[r.name]; !ok {
			return false
		}
		c.pins[r.name] = true
	}
	kept := c.closure()
	var bytes int64
	var skipped int
	for id, idx := range c.candidates {
		row := &p.rows[idx]
		*row = c.original[idx]
		why, ok := kept[id]
		if !ok {
			cost := c.costs[id]
			bytes += cost.Bytes
			skipped += cost.Skipped
			continue
		}
		row.tag = "needed"
		if c.pins[id] {
			row.tag = "pinned"
		}
		_, details, _ := strings.Cut(row.text, "\n\n")
		row.text = "# " + id + "   keep\n+ " + why + "\n\n" + details
	}
	p.summary = c.summary
	if len(c.pins) > 0 {
		p.summary = fmt.Sprintf("%d proposed   %d pinned   %d needed   ~%s   Preview only", len(c.candidates)-len(kept), len(c.pins), len(kept)-len(c.pins), cleanupLogicalSize(bytes, skipped))
	}
	if p.order.key == "Status" {
		p.applyOrder()
	}
	p.refilterKeeping(r)
	return true
}
