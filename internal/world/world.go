package world

import (
	"bufio"
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/contents"
	"github.com/airencracken/arise/internal/oplock"
	"github.com/airencracken/arise/internal/preserved"
	"github.com/airencracken/gentooling"
)

type WorldSet struct {
	Atoms []string
}

// Update holds Portage's world-file lock across load, mutation and atomic save,
// preventing concurrent package-manager operations from losing entries.
func Update(path string, mutate func(*WorldSet) error) (returnErr error) {
	if mutate == nil {
		return fmt.Errorf("world: update callback is required")
	}
	lock, err := oplock.TryAcquirePath(path)
	if err != nil {
		return fmt.Errorf("world: %w", err)
	}
	defer func() {
		if releaseErr := lock.Release(); releaseErr != nil && returnErr == nil {
			returnErr = fmt.Errorf("world: %w", releaseErr)
		}
	}()
	set, err := LoadWorld(path)
	if err != nil {
		return err
	}
	before := append([]string(nil), set.Atoms...)
	if err := mutate(set); err != nil {
		return err
	}
	if equalAtoms(before, set.Atoms) {
		return nil
	}
	return set.Save(path)
}

func equalAtoms(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func LoadWorld(path string) (*WorldSet, error) {
	return loadFile(path)
}

func LoadSystem(path string) (*WorldSet, error) {
	return loadFile(path)
}

func loadFile(path string) (*WorldSet, error) {
	entries, err := ReadEntries(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &WorldSet{}, nil
		}
		return nil, fmt.Errorf("world: could not read file %s: %w", path, err)
	}
	ws := &WorldSet{Atoms: entries}
	ws.dedup()
	return ws, nil
}

// ReadEntries keeps the original order and duplicates for maintenance.
// Unlike LoadWorld, it reports a missing file to the caller.
func ReadEntries(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var entries []string
	scanner := bufio.NewScanner(f)
	// A single atom may contain an arbitrarily long slot or version.
	scanner.Buffer(nil, math.MaxInt)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		entries = append(entries, line)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return entries, nil
}

func (ws *WorldSet) dedup() {
	if len(ws.Atoms) <= 1 {
		return
	}
	seen := make(map[string]bool, len(ws.Atoms))
	uniq := make([]string, 0, len(ws.Atoms))
	for _, a := range ws.Atoms {
		if seen[a] {
			continue
		}
		seen[a] = true
		uniq = append(uniq, a)
	}
	ws.Atoms = uniq
	sort.Strings(ws.Atoms)
}

func Add(ws *WorldSet, atom string) {
	if ws == nil {
		return
	}
	atom = strings.TrimSpace(atom)
	if atom == "" {
		return
	}
	for _, a := range ws.Atoms {
		if a == atom {
			return
		}
	}
	ws.Atoms = append(ws.Atoms, atom)
	sort.Strings(ws.Atoms)
}

func Remove(ws *WorldSet, atom string) {
	if ws == nil {
		return
	}
	atom = strings.TrimSpace(atom)
	for i, a := range ws.Atoms {
		if a == atom {
			ws.Atoms = append(ws.Atoms[:i], ws.Atoms[i+1:]...)
			return
		}
	}
}

func (ws *WorldSet) Save(path string) error {
	if ws == nil {
		return fmt.Errorf("world: cannot save nil WorldSet")
	}

	sorted := append([]string(nil), ws.Atoms...)
	sort.Strings(sorted)
	var text strings.Builder
	for _, a := range sorted {
		fmt.Fprintln(&text, a)
	}
	return saveText(path, text.String())
}

// DeselectLocked preserves comments, ordering, whitespace and unrelated
// duplicates. The caller must hold the world lock until after the save.
func DeselectLocked(path string, entries []string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	remove := map[string]bool{}
	for _, entry := range entries {
		if entry == "" || strings.HasPrefix(entry, "#") {
			return fmt.Errorf("invalid world selection %q", entry)
		}
		remove[entry] = false
	}
	var kept strings.Builder
	for line := range strings.SplitAfterSeq(string(raw), "\n") {
		entry := strings.TrimSpace(line)
		if _, ok := remove[entry]; ok {
			remove[entry] = true
		} else {
			kept.WriteString(line)
		}
	}
	for _, entry := range entries {
		if !remove[entry] {
			return fmt.Errorf("missing world selection %q", entry)
		}
	}
	return saveText(path, kept.String())
}

func saveText(path, text string) error {
	directory := filepath.Dir(path)
	mode := os.FileMode(0o644)
	uid, gid := -1, -1
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
		uid, gid = fileOwner(info)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("world: could not inspect file %s: %w", path, err)
	}
	f, err := os.CreateTemp(directory, ".world-arise-*")
	if err != nil {
		return fmt.Errorf("world: could not create temporary file beside %s: %w", path, err)
	}
	temporary := f.Name()
	committed := false
	defer func() {
		f.Close()
		if !committed {
			os.Remove(temporary)
		}
	}()
	if err := f.Chmod(mode); err != nil {
		return fmt.Errorf("world: could not set temporary file mode: %w", err)
	}
	if uid >= 0 && gid >= 0 {
		if err := f.Chown(uid, gid); err != nil {
			return fmt.Errorf("world: could not preserve temporary file ownership: %w", err)
		}
	}

	if _, err := f.WriteString(text); err != nil {
		return fmt.Errorf("world: could not write to file %s: %w", path, err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("world: could not sync temporary file: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("world: could not close temporary file: %w", err)
	}
	if err := os.Rename(temporary, path); err != nil {
		return fmt.Errorf("world: could not atomically replace %s: %w", path, err)
	}
	committed = true
	dir, err := os.Open(directory)
	if err != nil {
		return fmt.Errorf("world: could not open parent directory for sync: %w", err)
	}
	if err := dir.Sync(); err != nil {
		dir.Close()
		return fmt.Errorf("world: could not sync parent directory: %w", err)
	}
	if err := dir.Close(); err != nil {
		return fmt.Errorf("world: could not close parent directory: %w", err)
	}
	return nil
}

func (ws *WorldSet) Contains(atom string) bool {
	for _, a := range ws.Atoms {
		if a == atom {
			return true
		}
	}
	return false
}

func (ws *WorldSet) Len() int {
	return len(ws.Atoms)
}

// Deselect removes an atom from the world set (equivalent to emerge --deselect).
// The atom string must be an exact match to an existing world entry.
func (ws *WorldSet) Deselect(atomStr string) {
	if ws == nil {
		return
	}
	atomStr = strings.TrimSpace(atomStr)
	if atomStr == "" {
		return
	}
	for i, a := range ws.Atoms {
		if a == atomStr {
			ws.Atoms = append(ws.Atoms[:i], ws.Atoms[i+1:]...)
			return
		}
	}
}

// PreservedRebuild returns the list of packages needing rebuild from
// preserved-rebuild, for use with the @preserved-rebuild set.
func PreservedRebuild(root, vdbRoot string) ([]string, error) {
	return preserved.RebuildNeeded(root, vdbRoot)
}

// ExpandSet expands a set name into its atom list.
func ExpandSet(setName, root, vdbRoot string) ([]string, error) {
	return ExpandSetForPrefix(setName, root, vdbRoot, "")
}

// ExpandSetForPrefix keeps ROOT and the normalized Prefix offset separate.
func ExpandSetForPrefix(setName, root, vdbRoot, prefix string) ([]string, error) {
	switch setName {
	case "@module-rebuild":
		return moduleRebuild(vdbRoot, prefix)
	case "@live-rebuild":
		return expandLiveRebuild(vdbRoot)
	case "@x11-module-rebuild":
		return x11ModuleRebuild(vdbRoot, prefix)
	case "@preserved-rebuild":
		return preserved.RebuildNeededForPrefix(root, vdbRoot, prefix)
	default:
		return nil, fmt.Errorf("world: unknown package set %q", setName)
	}
}

// expandModuleRebuild finds installed out-of-tree kernel-module packages from
// VDB ownership and inherited-eclass evidence.
func expandModuleRebuild(vdbRoot string) ([]string, error) {
	return moduleRebuild(vdbRoot, "")
}

func moduleRebuild(vdbRoot, prefix string) ([]string, error) {
	installed, err := gentooling.ReadInstalled(context.Background(), gentooling.SystemPaths{VDB: vdbRoot}, gentooling.InstalledOptions{Integrity: gentooling.RequireComplete, IncludeContents: true})
	if err != nil {
		if len(installed.Issues) > 0 {
			issue := installed.Issues[0]
			return nil, fmt.Errorf("cannot plan @module-rebuild from an incomplete installed database. %s at %q. Run arise doctor vdb before retrying: %w", issue.Message, issue.Path, err)
		}
		return nil, fmt.Errorf("world: could not determine module-rebuild packages: %w", err)
	}
	if prefix != "" {
		for i := range installed.Packages {
			pkg := &installed.Packages[i]
			pkg.Contents, err = contents.InPrefix(pkg.Contents, prefix)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", pkg.ID.CPV(), err)
			}
		}
	}
	inventory := gentooling.ClassifyInstalledKernelModules(installed, "")
	atoms := make([]string, 0, len(inventory.Packages))
	for _, pkg := range inventory.Packages {
		atoms = append(atoms, pkg.Package.CPV())
	}
	sort.Strings(atoms)
	return atoms, nil
}

// Match recorded owners across all categories and slots. The X server
// owns the same directory and must not be included in the driver rebuild.
func expandX11ModuleRebuild(vdbRoot string) ([]string, error) {
	return x11ModuleRebuild(vdbRoot, "")
}

func x11ModuleRebuild(vdbRoot, prefix string) ([]string, error) {
	if _, err := os.Stat(vdbRoot); os.IsNotExist(err) {
		return nil, nil
	}
	return matchingRecords(vdbRoot, func(root *os.Root, cpv, _ string) (bool, error) {
		name := filepath.Join(cpv, "CONTENTS")
		fail := func(err error) (bool, error) {
			return false, fmt.Errorf("cannot plan @x11-module-rebuild with incomplete ownership data in %q. Run arise doctor vdb before retrying: %w", name, err)
		}
		record, err := root.Lstat(name)
		if err != nil {
			return fail(err)
		}
		if !record.Mode().IsRegular() {
			return fail(fmt.Errorf("expected a regular file"))
		}
		f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
		if err != nil {
			return fail(err)
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return fail(err)
		}
		if !os.SameFile(record, info) {
			return fail(fmt.Errorf("ownership record changed while opening it"))
		}
		s := bufio.NewScanner(f)
		s.Buffer(nil, 1024*1024)
		var modules, server bool
		for line := 1; s.Scan(); line++ {
			text := s.Text()
			if strings.TrimSpace(text) == "" {
				continue
			}
			e, ok := contents.ParseLine(text)
			if !ok {
				return fail(fmt.Errorf("invalid record at line %d", line))
			}
			if e.Type != "dir" && e.Type != "obj" && e.Type != "sym" {
				continue
			}
			if e.Path == prefix+"/usr/bin/Xorg" {
				server = true
			}
			if path, ok := strings.CutPrefix(e.Path, prefix+"/usr/"); ok {
				lib, tail, _ := strings.Cut(path, "/")
				switch lib {
				case "lib", "lib32", "lib64", "libx32":
					modules = modules || tail == "xorg/modules" || strings.HasPrefix(tail, "xorg/modules/")
				}
			}
		}
		if err := s.Err(); err != nil {
			return fail(err)
		}
		return modules && !server, nil
	})
}

// VDB directories are PFs. A trailing -rN is part of the version.
func splitVDBPkgName(entryName string) (string, string, bool) {
	name, version, err := atom.SplitPF(entryName)
	if err != nil || version == "" {
		return "", "", false
	}
	return name, version, true
}

// Prefer a recorded live property and recognize conventional 9999
// versions, including revisions, for old VDBs missing PROPERTIES.
func expandLiveRebuild(vdbRoot string) ([]string, error) {
	return matchingRecords(vdbRoot, func(root *os.Root, cpv, version string) (bool, error) {
		properties, err := root.ReadFile(filepath.Join(cpv, "PROPERTIES"))
		if err != nil && !os.IsNotExist(err) {
			return false, err
		}
		base, _, _ := strings.Cut(version, "-r")
		return slices.Contains(strings.Fields(string(properties)), "live") || (base == "9999" && os.IsNotExist(err)), nil
	})
}

func matchingRecords(vdbRoot string, match func(*os.Root, string, string) (bool, error)) ([]string, error) {
	root, err := os.OpenRoot(vdbRoot)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var atoms []string
	categories, err := os.ReadDir(vdbRoot)
	if err != nil {
		return nil, fmt.Errorf("world: read installed packages: %w", err)
	}
	for _, cat := range categories {
		if !cat.IsDir() || !atom.ValidCategoryName(cat.Name()) {
			continue
		}
		dir := filepath.Join(vdbRoot, cat.Name())
		pkgs, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		for _, pkg := range pkgs {
			if !pkg.IsDir() {
				continue
			}
			_, version, ok := splitVDBPkgName(pkg.Name())
			if !ok {
				continue
			}
			cpv := cat.Name() + "/" + pkg.Name()
			found, err := match(root, cpv, version)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", cpv, err)
			}
			if found {
				atoms = append(atoms, cpv)
			}
		}
	}
	return atoms, nil
}
