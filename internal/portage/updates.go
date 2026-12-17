package portage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/airencracken/arise/internal/atom"
	eapis "github.com/airencracken/arise/internal/eapi"
)

// RepositoryUpdate is a validated command from profiles/updates. The raw
// Package field is a qualified name for move and a dependency for slotmove.
type RepositoryUpdate struct {
	Kind, Package, Destination, OldSlot, NewSlot, Source string
	Constraint                                           *atom.Atom
}

// MovedPackage follows name changes once in repository update order.
func MovedPackage(cp string, rules []RepositoryUpdate) string {
	for _, rule := range rules {
		if rule.Kind == "move" && rule.Package == cp {
			cp = rule.Destination
		}
	}
	return cp
}

var updateQuarter = regexp.MustCompile(`^[1-4]Q-[0-9]{4}$`)

// ReadRepositoryUpdates applies the repository EAPI, independently of the
// active profile or the EAPI of any installed package (PMS 4.4.4).
func ReadRepositoryUpdates(root string) ([]RepositoryUpdate, error) {
	profiles := filepath.Join(root, "profiles")
	level, err := repositoryProfileEAPI(profiles)
	if err != nil {
		return nil, err
	}
	allNames := eapis.Lookup(level).ArbitraryUpdateNames
	dir := filepath.Join(profiles, "updates")
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || !allNames && !updateQuarter.MatchString(name) {
			continue
		}
		info, err := os.Stat(filepath.Join(dir, name))
		// A dangling link does not designate an update file. Keep lookup
		// failures for real entries and other link errors visible.
		if entry.Type()&os.ModeSymlink != 0 && (os.IsNotExist(err) || errors.Is(err, syscall.ENOTDIR)) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if info.Mode().IsRegular() {
			names = append(names, name)
		}
	}
	// Files are already in byte order. Use chronology for quarterly trees
	// so a move across the year boundary can follow an earlier rename.
	if !allNames {
		slices.SortStableFunc(names, func(a, b string) int { return strings.Compare(a[3:], b[3:]) })
	}
	var result []RepositoryUpdate
	for _, name := range names {
		path := filepath.Join(dir, name)
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		for i, line := range strings.Split(string(data), "\n") {
			line, _, _ = strings.Cut(line, "#")
			fields := strings.Fields(line)
			if len(fields) == 0 {
				continue
			}
			cmd, err := parseRepositoryUpdate(fields)
			if err != nil {
				return nil, fmt.Errorf("%s:%d: %w", path, i+1, err)
			}
			cmd.Source = name
			result = append(result, cmd)
		}
	}
	return result, nil
}

func parseRepositoryUpdate(fields []string) (RepositoryUpdate, error) {
	var cmd RepositoryUpdate
	switch {
	case len(fields) == 3 && fields[0] == "move":
		for _, name := range fields[1:] {
			if _, _, v, err := atom.SplitCPV(name); err != nil || v != "" {
				return cmd, fmt.Errorf("invalid move package name %q", name)
			}
		}
		cmd.Destination = fields[2]
	case len(fields) == 4 && fields[0] == "slotmove":
		spec, err := atom.ParsePackageAtom(fields[1])
		if err != nil || spec.Repo != "" {
			return cmd, fmt.Errorf("invalid slotmove package %q", fields[1])
		}
		for _, flag := range spec.UseFlags {
			if flag.Equal || flag.Conditional {
				return cmd, fmt.Errorf("slotmove cannot refer to parent USE in %q", fields[1])
			}
		}
		for _, slot := range fields[2:] {
			if strings.Contains(slot, "/") || atom.ValidateSlot(slot) != nil {
				return cmd, fmt.Errorf("invalid slotmove slot %q", slot)
			}
		}
		cmd.Constraint, cmd.OldSlot, cmd.NewSlot = spec, fields[2], fields[3]
	default:
		return cmd, fmt.Errorf("invalid update command %q", strings.Join(fields, " "))
	}
	cmd.Kind, cmd.Package = fields[0], fields[1]
	return cmd, nil
}
