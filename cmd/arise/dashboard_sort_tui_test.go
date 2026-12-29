//go:build tui

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/airencracken/arise/internal/transactionlog"
	"github.com/airencracken/arise/internal/vdb"
	"github.com/charmbracelet/x/ansi"
)

func selectSort(t *testing.T, m *dashboard, key string) {
	t.Helper()
	m.key("s")
	if m.menu == nil || !m.menu.sorting {
		t.Fatal("no sort menu")
	}
	m.key("home")
	for _, option := range m.options() {
		if option.order.key == key {
			if cmd := m.key("enter"); cmd != nil {
				m.update(cmd())
			}
			if m.page.order.key != key || m.loading {
				t.Fatalf("choosing %q failed: %s", key, m.notice)
			}
			return
		}
		m.key("down")
	}
	t.Fatalf("missing order %q", key)
}

func TestDeskSort(t *testing.T) {
	m := &dashboard{ctx: t.Context(), page: deskPage{title: "PACKAGES", request: screenRequest{name: "search"}}}
	p := &m.page
	p.add("z/alpha", "installed", "", screenRequest{name: "versions", arg: "z/alpha"}).local = true
	p.add("a/zebra", "", "")
	p.add("m/gamma", "installed", "").local = true
	p.refilter()
	m.key("s")
	for _, w := range []int{42, 80, 120} {
		m.width, m.height = w, 13
		view := m.render()
		if !strings.Contains(ansi.Strip(view), "Sort by") || strings.Count(view, "\n") >= m.height {
			t.Fatal(view)
		}
		for _, line := range strings.Split(view, "\n") {
			if ansi.StringWidth(line) > w {
				t.Fatal(view)
			}
		}
	}
	m.update(tea.PasteMsg{Content: "S\n"})
	m.key("esc")
	if p.order.key != "" || p.current().name != "z/alpha" {
		t.Fatal("cancel changed order")
	}
	selectSort(t, m, "Category")
	if !slices.Equal(p.visible, []int{1, 2, 0}) {
		t.Fatal(p.visible)
	}
	selectSort(t, m, "Name")
	if !slices.Equal(p.visible, []int{0, 2, 1}) || p.previewTarget().arg != "z/alpha" {
		t.Fatal(p.visible)
	}
	selectSort(t, m, "Installed")
	if !slices.Equal(p.visible, []int{2, 0, 1}) {
		t.Fatal(p.visible)
	}
	m.key("S")
	if p.current().name != "a/zebra" {
		t.Fatal(p.visible)
	}
	m.key("i")
	m.key("/")
	m.key("s")
	if p.filter != "s" || m.menu != nil {
		t.Fatal("sort intercepted query input")
	}
	m.key("esc")
	if len(p.visible) != 2 || p.order.desc {
		t.Fatal("lost scope or order")
	}
	selectSort(t, m, "")
	if !slices.Equal(p.visible, []int{0, 2}) {
		t.Fatal("lost original order")
	}
}

func TestDeskSortEvidence(t *testing.T) {
	f := gitTestFixture(t)
	m := &dashboard{ctx: t.Context(), width: 100, height: 25, page: deskPage{title: "PACKAGES", request: screenRequest{name: "search"}}}
	p := &m.page
	var builds []vdb.Package
	for _, pkg := range []string{"alpha", "beta", "missing"} {
		p.add("cat/"+pkg, "installed", "").local = true
		builds = append(builds, vdb.Package{Category: "cat", Package: pkg, Version: "1", Repository: "gentoo", BuildTime: 3})
	}
	builds = append(builds, vdb.Package{Category: "cat", Package: "beta", Version: "2", BuildTime: 2}, vdb.Package{Category: "cat", Package: "beta", Version: "3", Repository: "other", BuildTime: 20})
	p.packageColumns(builds, "gentoo")
	p.refilter()
	for name, value := range map[string]string{"alpha-1/USE": "", "beta-1/USE": "foo bar foo -disabled", "beta-2/USE": "older", "alpha-1/CFLAGS": "-O3", "beta-1/CFLAGS": "-O2 -pipe"} {
		healthWrite(t, filepath.Join(*vdbDir, "cat", name), value+"\n")
	}
	if err := os.MkdirAll(filepath.Join(*vdbDir, "cat/missing-1"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../alpha-1/CFLAGS", filepath.Join(*vdbDir, "cat/missing-1/CFLAGS")); err != nil {
		t.Fatal(err)
	}
	selectSort(t, m, "USE flags")
	if !slices.Equal(p.visible, []int{1, 0, 2}) || !strings.Contains(ansi.Strip(m.render()), "bar foo") {
		t.Fatal(m.render())
	}
	m.key("S")
	if !slices.Equal(p.visible, []int{0, 1, 2}) {
		t.Fatal(p.visible)
	}
	selectSort(t, m, "CFLAGS")
	if !slices.Equal(p.visible, []int{1, 0, 2}) || !strings.Contains(ansi.Strip(m.render()), "unreadable CFLAGS") {
		t.Fatal(m.render())
	}
	m.key("S")
	if !slices.Equal(p.visible, []int{0, 1, 2}) {
		t.Fatal(p.visible)
	}
	var data string
	for i, ms := range []int{900000, 1100000, 9900000} {
		prefix := fmt.Sprintf("v=1 time=2023-11-14T22:15:00Z tx=run%d event=", i)
		data += prefix + "begin operation=update total=1\n" + prefix + "start index=1 action=install package=cat/beta-1\n" + prefix + fmt.Sprintf("complete index=1 action=install package=cat/beta-1 compile_ms=%d repository=gentoo\n", ms)
	}
	healthWrite(t, filepath.Join(f.root, transactionlog.Path), data)
	selectSort(t, m, "Compile time")
	if p.current().name != "cat/beta" || p.activeColumn().values[1].number != int64(1100*time.Second) || strings.Contains(ansi.Strip(m.render()), "unreadable CFLAGS") {
		t.Fatal(m.render())
	}
	oldLog := *emergeLog
	t.Cleanup(func() { *emergeLog = oldLog })
	*emergeLog = filepath.Join(f.root, "emerge.log")
	healthWrite(t, *emergeLog, strings.ReplaceAll("1700000000: >>> emerge (1 of 1) cat/alpha-1::gentoo to ROOT\n1700000040: ::: completed emerge (1 of 1) cat/alpha-1::gentoo to ROOT\n", "ROOT", f.root))
	selectSort(t, m, "Rebuild ETA")
	if p.current().name != "cat/alpha" || p.activeColumn().values[0].number != int64(40*time.Second) {
		t.Fatal(m.render())
	}
	m.key("/")
	m.key("a")
	m.key("enter")
	if p.current().name != "cat/alpha" || len(p.visible) != 3 {
		t.Fatal(p.visible)
	}
	selectSort(t, m, "Compile time")
	if p.current().name != "cat/beta" || p.filter != "a" {
		t.Fatal(m.render())
	}
}

func TestDeskSortConsumers(t *testing.T) {
	b := browseList{}
	for i, n := range []int{2, 10, 0} {
		b.add(fmt.Sprintf("lib%d", i), "x86", "", map[string]any{"abi": "x86", "consumer_packages": n})
	}
	m := &dashboard{page: deskBrowse(b)}
	m.page.request = screenRequest{name: "libraries"}
	m.page.refilter()
	selectSort(t, m, "Consumers")
	if !slices.Equal(m.page.visible, []int{1, 0, 2}) || m.page.current().next.arg != "lib1" {
		t.Fatal(m.page.visible)
	}
}

func TestDeskSortKeepsWarningsAndActions(t *testing.T) {
	m := &dashboard{page: deskPage{request: screenRequest{name: "depclean"}}}
	p := &m.page
	p.add("Measurement", "warning", "Partial data")
	p.pinned = len(p.rows)
	p.add("cat/first", "remove", "", screenRequest{name: "why", arg: "=cat/first"})
	p.add("cat/last", "remove", "", screenRequest{name: "why", arg: "=cat/last"})
	sizes := p.sortColumn("Size", true)
	sizes[1] = sortValue{number: 20, label: "20 B"}
	sizes[2] = sortValue{number: 1200, label: "1.2 KiB"}
	p.refilter()
	selectSort(t, m, "Size")
	if !slices.Equal(p.visible, []int{0, 2, 1}) {
		t.Fatal(p.visible)
	}
	m.key("down")
	if p.current().next.arg != "=cat/last" {
		t.Fatal("action detached from sorted row")
	}
	m.key("S")
	if !slices.Equal(p.visible, []int{0, 1, 2}) {
		t.Fatal(p.visible)
	}
	m.page = deskPage{request: screenRequest{name: "dispatch-conf", arg: "/etc/service"}}
	m.key("s")
	if m.menu != nil {
		t.Fatal("configuration draft can be reordered")
	}
}

func TestDeskSortRefreshAndCancel(t *testing.T) {
	browseFixture(t)
	m := &dashboard{ctx: t.Context(), page: deskPage{request: screenRequest{name: "search", flag: "gentoo"}}}
	m.update(m.Init()())
	m.key("i")
	m.key("/")
	m.update(tea.PasteMsg{Content: "tool"})
	m.key("enter")
	selectSort(t, m, "USE flags")
	if m.page.current() == nil || m.page.current().name != "cat/tool" {
		t.Fatal(m.notice, m.page.visible)
	}
	m.key("end")
	selected := m.page.current().name
	m.update(m.key("r")())
	if !m.page.localOnly || m.page.filter != "tool" || m.page.order.key != "USE flags" || m.page.current().name != selected {
		t.Fatal("refresh lost scope, filter, order, or selected package")
	}
	cmd := m.sortPage(deskOrder{key: "CFLAGS"})
	if cmd == nil || !m.loading {
		t.Fatal("new evidence should be loaded on demand")
	}
	late := cmd()
	m.key("esc")
	m.update(late)
	if m.page.order.key != "USE flags" || m.page.current().name != selected {
		t.Fatal("canceled sort replaced active selection")
	}
}
