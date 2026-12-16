package portage

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/depstring"
)

// UseDescription records the actual declaration, including a global
// fallback when a package has no local meaning for the requested flag.
type UseDescription struct {
	Query       string `json:"query"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Path        string `json:"path"`
	Line        int    `json:"line"`
}

func ValidUseQuery(query string) bool {
	cp, flag, local := strings.Cut(query, ":")
	if !local {
		return depstring.ValidUseName(query)
	}
	a, err := atom.ParsePackageAtom(cp)
	return err == nil && a.Category != "" && a.CP() == cp && depstring.ValidUseName(flag)
}

// UseDescriptions reads each relevant file at most once per batch. Prefer a
// package-specific definition anywhere in the selected master chain over a
// global one. An absent description leaves only Query set in the result.
func UseDescriptions(repos []RepoEntry, repo string, queries []string) ([]UseDescription, error) {
	dirs, err := RepositoryLookupDirectories(repos, repo)
	if err != nil {
		return nil, err
	}
	local := make(map[string]bool)
	global := make(map[string]bool)
	for _, key := range queries {
		if !ValidUseQuery(key) {
			return nil, fmt.Errorf("invalid USE description query %q", key)
		}
		if strings.Contains(key, ":") {
			local[key] = true
		} else {
			global[key] = true
		}
	}
	found := make(map[string]UseDescription)
	if err := lookupUseFile(dirs, "use.local.desc", "", local, found); err != nil {
		return nil, err
	}
	for key := range local {
		_, flag, _ := strings.Cut(key, ":")
		global[flag] = true
	}
	if err := lookupUseFile(dirs, "use.desc", "", global, found); err != nil {
		return nil, err
	}
	if err := lookupExpandedUse(dirs, global, found); err != nil {
		return nil, err
	}
	rows := make([]UseDescription, len(queries))
	for i, key := range queries {
		row, ok := found[key]
		if !ok {
			if _, flag, local := strings.Cut(key, ":"); local {
				row = found[flag]
			}
		}
		row.Query = key
		rows[i] = row
	}
	return rows, nil
}

// Gentoo's profiles/desc files use the unprefixed value as the key.
// Search longer group names first (python_targets before python).
func lookupExpandedUse(dirs []string, pending map[string]bool, found map[string]UseDescription) error {
	if len(pending) == 0 {
		return nil
	}
	groups := make(map[string]bool)
	for _, dir := range dirs {
		entries, err := os.ReadDir(filepath.Join(dir, "profiles", "desc"))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		for _, entry := range entries {
			group, ok := strings.CutSuffix(entry.Name(), ".desc")
			if ok && depstring.ValidUseName(group) {
				groups[group] = true
			}
		}
	}
	for _, group := range slices.Backward(slices.Sorted(maps.Keys(groups))) {
		if len(pending) == 0 {
			break
		}
		prefix := group + "_"
		if !hasUseGroup(pending, prefix) {
			continue
		}
		if err := lookupUseFile(dirs, filepath.Join("desc", group+".desc"), prefix, pending, found); err != nil {
			return err
		}
	}
	return nil
}

func hasUseGroup(pending map[string]bool, prefix string) bool {
	for key := range pending {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}

func lookupUseFile(dirs []string, name, prefix string, pending map[string]bool, found map[string]UseDescription) error {
	for _, dir := range dirs {
		if len(pending) == 0 {
			break
		}
		path := filepath.Join(dir, "profiles", name)
		fi, err := configInputStat(path)
		if os.IsNotExist(err) {
			// A description file is optional. An absent checkout could
			// hide a local override, so do not silently use its master.
			if _, err := os.Stat(dir); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if !fi.Mode().IsRegular() {
			return fmt.Errorf("invalid USE description file %q", path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		line := 0
		for raw := range strings.SplitSeq(string(data), "\n") {
			line++
			raw = strings.TrimSpace(raw)
			if raw == "" || raw[0] == '#' {
				continue
			}
			key, rest := parseAtomConfig(raw)
			key = prefix + key
			if !pending[key] {
				continue
			}
			sep, desc := parseAtomConfig(rest)
			if sep != "-" || desc == "" {
				return fmt.Errorf("%s:%d: invalid description for %q", path, line, key)
			}
			found[key] = UseDescription{Name: key, Description: desc, Path: path, Line: line}
			delete(pending, key)
			if len(pending) == 0 {
				break
			}
		}
	}
	return nil
}
