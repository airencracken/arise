package search

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/nameindex"
)

// Match the same keys in the VDB and repository even when the index returned
// zero matches. Do not treat version strings as part of a name query.
func nameMatches(cp string, cfg SearchConfig, lower string, glob bool, rx *regexp.Regexp) bool {
	category, pkg, ok := strings.Cut(cp, "/")
	if !ok {
		return false
	}
	switch {
	case rx != nil:
		return regexNameMatch(rx, category, pkg)
	case glob:
		return matchPackageGlob(lower, strings.ToLower(category), strings.ToLower(pkg))
	case cfg.Exact:
		return strings.EqualFold(category, cfg.Query) || strings.EqualFold(pkg, cfg.Query) || strings.EqualFold(cp, cfg.Query)
	default:
		return strings.Contains(strings.ToLower(cp), lower)
	}
}

// IndexedNames reads the repository sidecar and VDB directory names
// concurrently. Neither path opens individual package metadata.
func IndexedNames(db, vdb, query string, exact, repoOnly bool) ([]string, error) {
	index := nameindex.Path(db)
	if repoOnly {
		return nameindex.Search(index, query, exact)
	}
	result := make(chan []string, 1)
	go func() {
		var extra []string
		lower := strings.ToLower(query)
		cfg := SearchConfig{Query: query, Exact: exact}
		walkInstalled(vdb, nil, lower, func(cp, version, dir string) {
			if version != "" && nameMatches(cp, cfg, lower, false, nil) {
				extra = append(extra, cp)
			}
		})
		result <- extra
	}()
	names, err := nameindex.Search(index, query, exact)
	extra := <-result
	if err != nil || len(extra) == 0 {
		return names, err
	}
	names = append(names, extra...)
	slices.Sort(names)
	return slices.Compact(names), nil
}

type installedRecord struct{ version, dir string }

func walkInstalled(vdb string, categoriesWanted map[string]bool, needle string, visit func(cp, version, dir string)) {
	categories, _ := os.ReadDir(vdb)
	for _, category := range categories {
		cat := category.Name()
		if !category.IsDir() || strings.HasPrefix(cat, ".") || categoriesWanted != nil && !categoriesWanted[cat] {
			continue
		}
		base := filepath.Join(vdb, cat)
		entries, _ := os.ReadDir(base)
		for _, entry := range entries {
			if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
				continue
			}
			raw := cat + "/" + entry.Name()
			// A CP is a prefix of every canonical CPV. Filter before
			// parsing, then check again without the version in the visitor.
			if needle != "" && !strings.Contains(strings.ToLower(raw), needle) {
				continue
			}
			cpv, err := atom.Parse(raw)
			if err != nil || cpv.CPV() != raw {
				continue
			}
			dir := filepath.Join(base, entry.Name())
			if cpv.Version != nil {
				visit(cpv.CP(), cpv.Version.Raw, dir)
				continue
			}
			walkLegacy(raw, cat, dir, visit)
		}
	}
}

// Older fixtures and some external producers use category/package/package-version.
func walkLegacy(cp, cat, dir string, visit func(string, string, string)) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	found := false
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		raw := cat + "/" + entry.Name()
		cpv, err := atom.Parse(raw)
		if err != nil || cpv.Version == nil || cpv.CP() != cp || cpv.CPV() != raw {
			continue
		}
		visit(cp, cpv.Version.Raw, filepath.Join(dir, entry.Name()))
		found = true
	}
	// A versionless marker can mark an indexed key installed, but must
	// never create a synthetic package.
	if !found {
		visit(cp, "", dir)
	}
}

func installedIndex(vdb string, candidates []string, match func(string) bool, set *selection) (map[string][]InstalledVersion, map[string][]installedRecord, error) {
	var matchErr error
	var categories map[string]bool
	wanted := make(map[string]bool, len(candidates))
	if candidates != nil && match == nil {
		categories = map[string]bool{}
	}
	for _, cp := range candidates {
		wanted[cp] = true
		if categories != nil {
			cat, _, _ := strings.Cut(cp, "/")
			categories[cat] = true
		}
	}
	installed := map[string][]InstalledVersion{}
	records := map[string][]installedRecord{}
	walkInstalled(vdb, categories, "", func(cp, version, dir string) {
		if matchErr != nil || match != nil && !match(cp) || match == nil && candidates != nil && !wanted[cp] {
			return
		}
		if version == "" {
			if set != nil {
				return
			}
			installed[cp] = []InstalledVersion{{}}
			return
		}
		if v, ok := readInstalledVersion(dir, version); ok {
			if set != nil {
				selected, err := set.matchesInstalled(cp, dir, v)
				if err != nil || !selected {
					matchErr = err
					return
				}
			}
			installed[cp] = append(installed[cp], v)
			if match != nil && !wanted[cp] {
				records[cp] = append(records[cp], installedRecord{version, dir})
			}
		}
	})
	for _, versions := range installed {
		slices.SortFunc(versions, func(a, b InstalledVersion) int { return compareVersionStrings(a.Version, b.Version) })
	}
	return installed, records, matchErr
}

func installedMetadata(cp string, r installedRecord) *metadata.PackageMetadata {
	read := func(field string) string {
		data, _ := os.ReadFile(filepath.Join(r.dir, field))
		return strings.TrimSpace(string(data))
	}
	cat, pkg, _ := strings.Cut(cp, "/")
	slot, sub, _ := strings.Cut(read("SLOT"), "/")
	return &metadata.PackageMetadata{
		Category: cat, Package: pkg, Version: r.version, SLOT: slot, Subslot: sub, Repository: read("repository"),
		DESCRIPTION: read("DESCRIPTION"), HOMEPAGE: read("HOMEPAGE"), IUSE: read("IUSE"), LICENSE: read("LICENSE"),
		DEPEND: read("DEPEND"), RDEPEND: read("RDEPEND"), BDEPEND: read("BDEPEND"), PDEPEND: read("PDEPEND"), IDEPEND: read("IDEPEND"),
	}
}

func collectInstalledOnly(records map[string][]installedRecord, filter func(*metadata.PackageMetadata) bool, collect func(*metadata.PackageMetadata) error) error {
	for cp, versions := range records {
		slices.SortFunc(versions, func(a, b installedRecord) int { return compareVersionStrings(b.version, a.version) })
		for _, v := range versions {
			m := installedMetadata(cp, v)
			if filter != nil && !filter(m) {
				continue
			}
			if err := collect(m); err != nil {
				return err
			}
		}
	}
	return nil
}
