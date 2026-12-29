package main

import (
	"bufio"
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/airencracken/arise/internal/contents"
	"github.com/airencracken/arise/internal/vdb"
)

// Read only the installed records, never invoking a target program or ldd.
func walkInventoryFile(ctx context.Context, root *os.Root, path string, visit func(string) bool) error {
	f, err := root.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("not a regular file")
	}
	s := bufio.NewScanner(f)
	s.Buffer(nil, 1<<20)
	invalid := false
	for s.Scan() {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if len(s.Bytes()) > 0 && !visit(s.Text()) {
			invalid = true
		}
	}
	if err := s.Err(); err != nil {
		return err
	}
	if invalid {
		return fmt.Errorf("invalid record")
	}
	return nil
}

type fileEvidence struct {
	Package string `json:"package"`
	Path    string `json:"path"`
	Target  string `json:"target,omitempty"`
}

func (e fileEvidence) String() string {
	line := e.Package + "   " + e.Path
	if e.Target != "" {
		line += " → " + e.Target
	}
	return line
}

type libraryID struct{ name, abi string }
type libraryEvidence struct{ providers, consumers []fileEvidence }
type libraryMap map[libraryID]*libraryEvidence

func (m libraryMap) add(cpv, line string) bool {
	f := strings.Split(line, ";")
	if len(f) < 5 || len(f) > 6 || !filepath.IsAbs(f[1]) || f[0] == "" || strings.ContainsRune(line, 0) {
		return false
	}
	abi := f[0]
	if len(f) == 6 && f[5] != "" {
		abi = f[5]
	}
	e := fileEvidence{Package: cpv, Path: f[1]}
	item := func(name string) *libraryEvidence {
		id := libraryID{name, abi}
		if m[id] == nil {
			m[id] = &libraryEvidence{}
		}
		return m[id]
	}
	if f[2] != "" {
		l := item(f[2])
		l.providers = append(l.providers, e)
	}
	for name := range strings.SplitSeq(f[4], ",") {
		if name = strings.TrimSpace(name); name != "" {
			l := item(name)
			l.consumers = append(l.consumers, e)
		}
	}
	return true
}

func (m libraryMap) report(p *browseList, scope string, selected map[string]bool) {
	keys := slices.SortedFunc(maps.Keys(m), func(a, b libraryID) int {
		if a.name == b.name {
			return strings.Compare(a.abi, b.abi)
		}
		return strings.Compare(a.name, b.name)
	})
	for _, id := range keys {
		l := m[id]
		match := func(e fileEvidence) bool { return selected[e.Package] }
		if scope != "" && !slices.ContainsFunc(l.providers, match) && !slices.ContainsFunc(l.consumers, match) {
			continue
		}
		l.addRow(p, id)
	}
}

func commandEntry(prefix, cpv, line string, entries map[string][]fileEvidence) bool {
	if !strings.HasPrefix(line, "obj ") && !strings.HasPrefix(line, "sym ") {
		return true
	}
	e, ok := contents.ParseLine(line)
	if !ok {
		return false
	}
	path := e.Path
	if prefix != "" {
		if !strings.HasPrefix(path, prefix+"/") {
			return true
		}
		path = strings.TrimPrefix(path, prefix)
	}
	switch filepath.Dir(path) {
	case "/bin", "/sbin", "/usr/bin", "/usr/sbin", "/usr/local/bin", "/usr/local/sbin", "/usr/games/bin", "/opt/bin":
		name := filepath.Base(path)
		entries[name] = append(entries[name], fileEvidence{cpv, e.Path, e.LinkTarget})
	}
	return true
}

func browseFiles(ctx context.Context, cmd, scope string) (browseList, error) {
	p := browseList{title: "COMMANDS", column: "Package"}
	root, err := os.OpenRoot(*vdbDir)
	if err != nil {
		return p, err
	}
	defer root.Close()
	pkgs, issues, err := vdb.ScanWithIssues(ctx, *vdbDir, false)
	if err != nil {
		return p, err
	}
	entries := map[string][]fileEvidence{}
	libs := libraryMap{}
	incomplete := len(issues)
	prefix := targetPrefix()
	selected := map[string]bool{}
	for _, pkg := range pkgs {
		if ctx.Err() != nil {
			return p, ctx.Err()
		}
		cpv := pkg.CPV()
		if pkg.CP() == scope {
			selected[cpv] = true
		} else if scope != "" && cmd == "commands" {
			continue
		}
		if cmd == "libraries" {
			err = walkInventoryFile(ctx, root, cpv+"/NEEDED.ELF.2", func(line string) bool { return libs.add(cpv, line) })
			if os.IsNotExist(err) {
				continue
			}
		} else {
			err = walkInventoryFile(ctx, root, cpv+"/CONTENTS", func(line string) bool { return commandEntry(prefix, cpv, line, entries) })
		}
		if err != nil {
			incomplete++
		}
	}
	if cmd == "libraries" {
		p.title, p.column = "LIBRARIES", "ABI / pkgs"
		libs.report(&p, scope, selected)
		p.summary = fmt.Sprintf("%d libraries   Direct consumer packages by ABI   Recorded ELF data only", len(p.rows))
	} else {
		addCommands(&p, entries)
		p.summary = fmt.Sprintf("%d names in standard command directories   Based on CONTENTS", len(p.rows))
	}
	if scope != "" {
		p.title += "  /  " + scope
		p.summary = scope + "   " + p.summary
	}
	if incomplete > 0 {
		p.incomplete = true
		p.summary = fmt.Sprintf("Partial inventory (%d issues). Check arise doctor vdb.   %s", incomplete, p.summary)
	}
	return p, ctx.Err()
}

func addCommands(p *browseList, entries map[string][]fileEvidence) {
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		list := entries[name]
		var lines []string
		for _, e := range list {
			lines = append(lines, e.String())
		}
		tag := list[0].Package
		if len(list) > 1 {
			tag = reportCount(len(list), "path")
		}
		r := p.add(name, tag, "# Recorded command paths\n"+strings.Join(lines, "\n"), map[string]any{"paths": list})
		if len(list) == 1 {
			r.owner = list[0].Package
		}
	}
}

func (l *libraryEvidence) addRow(p *browseList, id libraryID) {
	seen := make(map[string]bool)
	var text strings.Builder
	fmt.Fprintf(&text, "# Providers   %s\n", id.abi)
	if len(l.providers) == 0 {
		text.WriteString("! No provider recorded. Check arise doctor linkage.\n")
	}
	for _, e := range l.providers {
		fmt.Fprintln(&text, e)
	}
	fmt.Fprintf(&text, "\n# Direct consumers   %d objects\n", len(l.consumers))
	for _, e := range l.consumers {
		seen[e.Package] = true
		fmt.Fprintln(&text, e)
	}
	tag := fmt.Sprintf("%s  %d", id.abi, len(seen))
	r := p.add(id.name, tag, text.String(), map[string]any{"abi": id.abi, "providers": l.providers, "consumers": l.consumers, "consumer_packages": len(seen)})
	if len(l.providers) == 1 {
		r.owner = l.providers[0].Package
	}
}
