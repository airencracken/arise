package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/resolve"
	"github.com/airencracken/arise/internal/vdb"
	"github.com/airencracken/arise/internal/world"
)

var setName = regexp.MustCompile(`^@[a-zA-Z0-9_+][a-zA-Z0-9_.+-]*$`)

type setInfo struct{ name, description string }

var packageSets = []setInfo{
	{"@world", "System, profile, and selected packages"},
	{"@system", "Core packages required by the active profile"},
	{"@profile", "Additional packages from profiles using profile-set"},
	{"@selected", "Explicit selections and saved sets"},
	{"@selected-packages", "Explicit entries in the world file"},
	{"@selected-sets", "Members of the sets saved in world_sets"},
	{"@installed", "Every installed package, by slot"},
	{"@preserved-rebuild", "Consumers of preserved libraries"},
	{"@module-rebuild", "Installed out-of-tree kernel modules"},
	{"@live-rebuild", "Installed live versions"},
	{"@x11-module-rebuild", "Owners of X11 modules, excluding the X server"},
	{"@golang-rebuild", "Installed slots with a default BDEPEND on Go"},
	{"@rust-rebuild", "Installed slots with a default BDEPEND on Rust"},
	{"@changed-subslot", "Installed slots whose best visible recipe has a different subslot"},
	{"@changed-deps", "Exact installed versions with changed runtime, install-time, or post-merge dependencies"},
	{"@downgrade", "Installed slots newer than the best visible recipe"},
	{"@unavailable", "Installed slots with no visible recipe in this index. Review before considering removal."},
}

// One expansion snapshot per solve. Nested sets may form a DAG. Reject
// cycles before resolving anything and keep first occurrence order.
type setCatalog struct {
	mu              sync.Mutex
	index           *setIndex
	staticRoots     bool
	system, profile []string
	worldPath       string
	policy          *portage.Config
	installed       []vdb.Package
	cache           map[string][]string
}

func newSetCatalog(policy *portage.Config) *setCatalog {
	c := &setCatalog{policy: policy, worldPath: *worldFile, cache: map[string][]string{}}
	if policy != nil {
		c.system, c.profile = policy.SystemSet, policy.ProfileSet
	}
	return c
}

func (c *setCatalog) expand(name string) ([]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.visit(name, nil)
}

func (c *setCatalog) visit(name string, path []string) ([]string, error) {
	if !setName.MatchString(name) {
		return nil, fmt.Errorf("invalid package set %q", name)
	}
	if slices.Contains(path, name) {
		return nil, fmt.Errorf("package set cycle %s", strings.Join(append(path, name), " -> "))
	}
	if len(path) >= 64 {
		return nil, fmt.Errorf("package sets nested too deeply at %s", name)
	}
	if cached, ok := c.cache[name]; ok {
		return cached, nil
	}
	entries, err := c.entries(name)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	seen := map[string]bool{}
	result := []string{}
	for _, entry := range entries {
		items := []string{entry}
		if strings.HasPrefix(entry, "@") {
			items, err = c.visit(entry, append(path, name))
			if err != nil {
				return nil, fmt.Errorf("%s: %w", name, err)
			}
		}
		for _, item := range items {
			if !seen[item] {
				seen[item] = true
				result = append(result, item)
			}
		}
	}
	c.cache[name] = result
	return result, nil
}

func (c *setCatalog) entries(name string) ([]string, error) {
	switch name {
	case "@world":
		return []string{"@system", "@profile", "@selected"}, nil
	case "@system":
		return c.system, nil
	case "@profile":
		return c.profile, nil
	case "@selected":
		return []string{"@selected-packages", "@selected-sets"}, nil
	case "@selected-packages":
		w, err := world.LoadWorld(c.worldPath)
		if err != nil {
			return nil, err
		}
		for _, entry := range w.Atoms {
			if strings.HasPrefix(entry, "@") {
				return nil, fmt.Errorf("set reference %q belongs in world_sets", entry)
			}
		}
		return w.Atoms, nil
	case "@selected-sets":
		w, err := world.LoadWorld(savedSetsPath(c.worldPath))
		if err != nil {
			return nil, err
		}
		for _, ref := range w.Atoms {
			if !setName.MatchString(ref) {
				return nil, fmt.Errorf("invalid world_sets entry %q", ref)
			}
		}
		return w.Atoms, nil
	case "@installed", "@live-rebuild", "@module-rebuild", "@x11-module-rebuild", "@golang-rebuild", "@rust-rebuild", "@changed-subslot", "@changed-deps", "@downgrade", "@unavailable":
		if c.staticRoots {
			return nil, fmt.Errorf("dynamic set cannot establish stable cleanup roots")
		}
		return c.generated(name)
	case "@preserved-rebuild":
		if c.staticRoots {
			return nil, fmt.Errorf("dynamic set cannot establish stable cleanup roots")
		}
		entries, err := world.ExpandSet(name, commandEnv("ROOT", "/"), *vdbDir)
		if err != nil {
			return nil, err
		}
		for i, s := range entries {
			if a, e := atom.Parse(s); e == nil && a.Version != nil && a.Op == atom.OpNone {
				entries[i] = "=" + s
			}
		}
		return entries, nil
	default:
		return readLocalSet(name)
	}
}

func savedSetsPath(path string) string { return filepath.Join(filepath.Dir(path), "world_sets") }

func localSetDir() string { return filepath.Join(*portageConfigRoot, "sets") }

func builtinSet(name string) bool {
	return slices.ContainsFunc(packageSets, func(s setInfo) bool { return s.name == name })
}

func knownSet(name string) bool {
	if !setName.MatchString(name) {
		return false
	}
	if builtinSet(name) {
		return true
	}
	info, err := os.Lstat(filepath.Join(localSetDir(), name[1:]))
	return err == nil && info.Mode().IsRegular()
}

func readLocalSet(name string) ([]string, error) {
	unknown := fmt.Errorf("unknown package set %q. Run arise sets to see supported sets", name)
	dir, err := os.OpenRoot(localSetDir())
	if os.IsNotExist(err) {
		return nil, unknown
	}
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	file := name[1:]
	info, err := dir.Lstat(file)
	if os.IsNotExist(err) {
		return nil, unknown
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s must be a regular set file", name)
	}
	f, err := dir.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var result []string
	scan := bufio.NewScanner(f)
	for line := 1; scan.Scan(); line++ {
		value, _, _ := strings.Cut(scan.Text(), "#")
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if !setName.MatchString(value) {
			if a, err := atom.ParsePackageAtom(value); err != nil || a.Category == "" || strings.HasPrefix(value, "!") {
				return nil, fmt.Errorf("%s:%d: expected a package atom or @set, got %q", file, line, value)
			}
		}
		result = append(result, value)
	}
	return result, scan.Err()
}

func configureSets(cfg *resolve.ResolveConfig) {
	c := newSetCatalog(cfg.PortageConfig)
	cfg.PackageSetExpander = c.expand
	cfg.SystemSet = &resolve.WorldSet{Entries: c.system}
	selected, err := c.expand("@selected")
	cfg.WorldSet = &resolve.WorldSet{Entries: slices.Concat(c.profile, selected), LoadError: err}
}

func browseSets(query string) (browseList, error) {
	p := browseList{title: "PACKAGE SETS", column: "Members", summary: "Direct targets after expanding nested sets. Dependencies are resolved in the preview."}
	policy, err := portage.LoadEffectiveConfig(*portageConfigRoot)
	if err != nil {
		return p, err
	}
	c := newSetCatalog(policy)
	names := slices.Clone(packageSets)
	files, err := os.ReadDir(localSetDir())
	if err != nil && !os.IsNotExist(err) {
		return p, err
	}
	for _, file := range files {
		name := "@" + file.Name()
		if file.Type().IsRegular() && setName.MatchString(name) && !builtinSet(name) {
			names = append(names, setInfo{name, filepath.Join(localSetDir(), file.Name())})
		}
	}
	for _, s := range names {
		if query != "" && query != s.name {
			continue
		}
		members, err := c.expand(s.name)
		if err != nil {
			if query != "" {
				return p, err
			}
			p.incomplete = true
			p.add(s.name, "unavailable", err.Error(), map[string]any{"error": err.Error()})
			continue
		}
		p.add(s.name, reportCount(len(members), "target"), s.description+"\n"+strings.Join(members, "\n"), map[string]any{"description": s.description, "members": members})
	}
	if len(p.rows) == 0 {
		return p, fmt.Errorf("unknown package set %q. Run arise sets to list supported sets", query)
	}
	return p, nil
}
