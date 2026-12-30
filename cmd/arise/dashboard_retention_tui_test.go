//go:build tui

package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDeskRetentionMatchesRecheck(t *testing.T) {
	db := sharedCleanupFixture(t)
	healthWrite(t, filepath.Join(db, "cat/second-1/RDEPEND"), "")
	healthWrite(t, filepath.Join(db, "cat/second-1/NEEDED.ELF.2"), "X86_64;/usr/bin/second;;;libdemo.so\n")
	healthWrite(t, filepath.Join(db, "cat/old-1/NEEDED.ELF.2"), "X86_64;/lib64/libdemo.so;libdemo.so;;;x86_64\n")
	p, err := deskDepclean(t.Context(), "")
	if err != nil || p.retention == nil {
		t.Fatal(err, p.summary)
	}
	p.request = screenRequest{name: "depclean"}
	m := dashboard{page: p, ctx: t.Context(), width: 90, height: 24}
	m.sortPage(deskOrder{key: "Status"})
	for _, id := range []string{"cat/client-1", "cat/second-1", "cat/client-1", "cat/second-1", "cat/old-1", "cat/base-1"} {
		page := &m.page
		page.filter = id
		page.refilter()
		for pos, idx := range page.visible {
			if page.rows[idx].name == id {
				page.cursor = pos
				break
			}
		}
		if page.current() == nil || page.current().name != id {
			t.Fatal("missing fixture", id)
		}
		m.key("space")
		if page.current() == nil || page.current().name != id {
			t.Fatal("lost selection", m.render())
		}
		if id == "cat/base-1" && page.retention.pins[id] {
			t.Fatal("changed a system protection")
		}
		command := page.retention.command()
		cli, _, _, err := reviewCleanup(t.Context(), strings.Fields(command)[3:])
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range page.rows {
			if (r.tag == "uninstall") != slices.Contains(cli.Targets, "="+r.name) {
				t.Fatal(command, r, cli.Targets)
			}
		}
		if len(page.retention.pins) > 0 && !strings.Contains(m.render(), "--keep") {
			t.Fatal(m.render())
		}
	}
	m.key("u")
	if len(m.page.retention.pins) != 0 || m.page.summary != p.retention.summary {
		t.Fatal("reset failed")
	}
}

func TestDeskRetentionCycle(t *testing.T) {
	c := cleanupRetention{pins: map[string]bool{"a": true}, edges: map[string][]graphEdge{
		"a": {{"a", "b", "recipe"}}, "b": {{"b", "a", "installed"}, {"b", "c", "ELF"}},
	}}
	if kept := c.closure(); len(kept) != 3 || !strings.Contains(kept["b"], "recipe") || !strings.Contains(kept["c"], "ELF") {
		t.Fatal(kept)
	}
}

func BenchmarkRetentionToggle(b *testing.B) {
	for _, n := range []int{400, 1600} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			var p deskPage
			var plan cleanupPreview
			for i := 0; i < n; i++ {
				id := fmt.Sprintf("cat/pkg%d-1", i)
				p.add(id, "uninstall", "candidate")
				if i > 0 {
					plan.edges = append(plan.edges, graphEdge{p.rows[(i-1)/2].name, id, "installed"})
				}
			}
			p.retention = newCleanupRetention(&p, plan, nil)
			p.refilter()
			for b.Loop() {
				p.toggleRetention(false)
			}
		})
	}
}

func TestDeskRetentionIncompleteSize(t *testing.T) {
	var p deskPage
	p.add("cat/a-1", "uninstall", "a")
	p.add("cat/b-1", "uninstall", "b")
	p.retention = newCleanupRetention(&p, cleanupPreview{}, map[string]cleanupCost{
		"cat/a-1": {Bytes: 2048}, "cat/b-1": {Skipped: 2},
	})
	p.refilter()
	if !p.toggleRetention(false) || !strings.Contains(p.summary, "partial") {
		t.Fatal(p.summary)
	}
	p.cursor = 1
	if !p.toggleRetention(false) || strings.Contains(p.summary, "partial") {
		t.Fatal(p.summary)
	}
}
