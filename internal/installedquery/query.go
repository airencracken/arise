// Package installedquery evaluates PMS package queries against an installed
// package database without importing Portage or mutating VDB state.
package installedquery

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	eapis "github.com/airencracken/arise/internal/eapi"

	"github.com/airencracken/arise/internal/vdb"
)

type Package struct {
	CPV        string
	Slot       string
	Repository string
	Use        map[string]bool
	IUse       map[string]bool
	Version    *atom.Version
}

func Match(vdbDir, query string, callerUse map[string]bool) (bool, error) {
	matches, err := Matches(vdbDir, query, callerUse)
	return len(matches) != 0, err
}

// Matches returns every installed CPV satisfying a PMS package atom in
// ascending version order. It is the shared primitive for presence, match,
// and best-version queries so their atom semantics cannot drift.
func Matches(vdbDir, query string, callerUse map[string]bool) ([]string, error) {
	rule, err := atom.ParsePackageAtom(query)
	if err != nil {
		return nil, err
	}
	matches, err := matchingCandidates(vdbDir, rule, callerUse)
	if err != nil {
		return nil, err
	}
	sort.Slice(matches, func(i, j int) bool {
		cmp := matches[i].Version.Compare(matches[j].Version)
		if cmp != 0 {
			return cmp < 0
		}
		return matches[i].CPV < matches[j].CPV
	})
	result := make([]string, len(matches))
	for index := range matches {
		result[index] = matches[index].CPV
	}
	return result, nil
}

func Best(vdbDir, query string, callerUse map[string]bool) (string, error) {
	matches, err := Matches(vdbDir, query, callerUse)
	if err != nil {
		return "", err
	}
	if len(matches) == 0 {
		return "", nil
	}
	return matches[len(matches)-1], nil
}

// BestSlot returns the build provider's complete ABI binding (PMS 8.3.3).
// Unlike best_version, binding cannot proceed without a unique best match.
func BestSlot(vdbDir string, rule *atom.Atom, callerUse map[string]bool) (string, string, error) {
	candidates, err := matchingCandidates(vdbDir, rule, callerUse)
	if err != nil {
		return "", "", err
	}
	if len(candidates) == 0 {
		return "", "", fmt.Errorf("cannot bind %s: no matching build provider installed in %s", rule, vdbDir)
	}
	best, tied := candidates[0], false
	for _, candidate := range candidates[1:] {
		switch cmp := candidate.Version.Compare(best.Version); {
		case cmp > 0:
			best, tied = candidate, false
		case cmp == 0:
			tied = true
		}
	}
	if tied {
		return "", "", fmt.Errorf("cannot bind %s: no unique best installed provider in %s", rule, vdbDir)
	}
	// Named slots were read during matching. For := read only the winner.
	if rule.Slot == "" {
		data, err := os.ReadFile(filepath.Join(vdbDir, best.CPV, "SLOT"))
		if err != nil {
			return "", "", fmt.Errorf("cannot bind %s: %w", rule, err)
		}
		best.Slot = strings.TrimSpace(string(data))
	}
	if err := atom.ValidateSlot(best.Slot); err != nil {
		return "", "", fmt.Errorf("cannot bind %s: %s has invalid SLOT %.96q: %w", rule, best.CPV, best.Slot, err)
	}
	slot, subslot, _ := strings.Cut(best.Slot, "/")
	return slot, atom.EffectiveSubslot(slot, subslot), nil
}

func matchingCandidates(vdbDir string, rule *atom.Atom, callerUse map[string]bool) ([]Package, error) {
	categoryDir := filepath.Join(vdbDir, rule.Category)
	entries, err := os.ReadDir(categoryDir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("installed query: read category: %w", err)
	}
	var result []Package
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), rule.Package+"-") {
			continue
		}
		cpv := rule.Category + "/" + entry.Name()
		parsed, parseErr := atom.Parse(cpv)
		if parseErr != nil || parsed.Package != rule.Package || parsed.Version == nil {
			continue
		}
		path := filepath.Join(categoryDir, entry.Name())
		pkg := Package{
			CPV: cpv, Version: parsed.Version,
		}
		ok, err := pkg.matches(path, rule, callerUse, true)
		if err != nil {
			return nil, err
		}
		if ok {
			result = append(result, pkg)
		}
	}
	return result, nil
}

// Matches checks an already located VDB entry without listing its category
// again. The caller supplies the slot and repository when constrained.
func (pkg Package) Matches(path string, rule *atom.Atom, callerUse map[string]bool) (bool, error) {
	return pkg.matches(path, rule, callerUse, false)
}

func (pkg *Package) matches(path string, rule *atom.Atom, callerUse map[string]bool, loadIdentity bool) (bool, error) {
	if pkg.Version == nil || pkg.CPV != rule.CP()+"-"+pkg.Version.Raw {
		return false, nil
	}
	level, err := vdb.ReadEAPI(path)
	if err != nil || !eapis.Lookup(level).Known {
		return false, err
	}
	if loadIdentity {
		if rule.Slot != "" {
			pkg.Slot = strings.TrimSpace(read(path, "SLOT"))
		}
		if rule.Repo != "" {
			pkg.Repository = strings.TrimSpace(read(path, "repository"))
		}
	}
	slot, subslot, _ := strings.Cut(pkg.Slot, "/")
	if !rule.MatchesProvider(pkg.Version, slot, subslot, pkg.Repository) {
		return false, nil
	}
	if len(rule.UseFlags) != 0 {
		pkg.Use = words(read(path, "USE"), false)
		effective, err := vdb.ReadEffectiveIUSE(path)
		if err != nil {
			return false, err
		}
		if effective == nil {
			pkg.IUse = words(read(path, "IUSE"), true)
		} else {
			pkg.IUse = make(map[string]bool, len(effective))
			for _, flag := range effective {
				pkg.IUse[flag] = true
			}
		}
	}
	return atom.UseDependenciesMatch(rule.UseFlags, pkg.Use, pkg.IUse, callerUse), nil
}

func read(directory, name string) string {
	data, _ := os.ReadFile(filepath.Join(directory, name))
	return string(data)
}

func words(value string, stripDefaults bool) map[string]bool {
	result := make(map[string]bool)
	for _, word := range strings.Fields(value) {
		if stripDefaults {
			word = strings.TrimPrefix(strings.TrimPrefix(word, "+"), "-")
		}
		if word != "" {
			result[word] = true
		}
	}
	return result
}
