package search

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/eapi"
	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/nameindex"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/repositoryquery"
	"github.com/airencracken/arise/internal/vdb"
	"github.com/airencracken/arise/internal/walker"

	"github.com/dgraph-io/badger/v4"
)

type SearchResult struct {
	InstalledOnly bool `json:",omitempty"`
	Category      string
	Package       string
	Version       string
	Slot          string
	Subslot       string
	Description   string
	Homepage      string
	Keywords      string
	IUSE          string
	License       string
	Maintainers   []string
	Orphaned      bool
	Installed     bool
	Stable        bool
	Testing       bool

	AllVersions        []string           `json:",omitempty"`
	IsMasked           bool               `json:",omitempty"`
	IsOverflow         bool               `json:",omitempty"`
	DependsOn          []string           `json:",omitempty"`
	RequiredBy         []string           `json:",omitempty"`
	BestVersion        string             `json:",omitempty"`
	BestVisibleVersion string             `json:",omitempty"`
	InstalledVer       string             `json:",omitempty"`
	VersionInfo        []VersionInfo      `json:",omitempty"`
	Repository         string             `json:",omitempty"`
	RepoPath           string             `json:",omitempty"`
	OverlayIndex       int                `json:",omitempty"`
	InstalledVersions  []InstalledVersion `json:",omitempty"`
}

type VersionInfo struct {
	Repository  string `json:"-"`
	RequiredUse string `json:"-"`
	EAPI        string `json:"-"`
	EAPIBanned  bool   `json:"-"`
	Version     string
	Slot        string
	Subslot     string `json:",omitempty"`
	Keywords    string
	IUSE        string
	Stable      bool
	Testing     bool
	Masked      bool
	Restrict    string
	Properties  string
}

func versionDetails(m *metadata.PackageMetadata, status SearchResult) VersionInfo {
	return VersionInfo{
		Repository: m.Repository, Version: m.Version, Slot: m.SLOT, Subslot: m.Subslot,
		Keywords: m.KEYWORDS, IUSE: m.IUSE, RequiredUse: m.REQUIRED_USE, EAPI: m.EAPI,
		EAPIBanned: m.EAPIBanned, Stable: status.Stable, Testing: status.Testing,
		Masked: status.IsMasked, Restrict: m.RESTRICT, Properties: m.PROPERTIES,
	}
}

type InstalledVersion struct {
	Version     string
	Slot        string
	Repository  string
	BuildTime   int64
	EnabledUSE  []string
	DisabledUSE []string
	Restrict    string
}

type SortField int

const (
	SortByCategory SortField = iota
	SortByPackage
	SortByVersion
	SortBySlot
)

type SearchConfig struct {
	Policy               *portage.Config
	SkipVisibility       bool // Permit metadata inspection when host policy is unreadable.
	IncludeInstalledOnly bool
	Query                string
	Regex                bool
	Category             string
	Name                 string
	Description          bool
	Slot                 string
	Use                  string
	Keywords             string
	License              string
	Maintainer           string
	Orphaned             bool
	Installed            bool
	Stable               bool
	Testing              bool
	Exact                bool
	Limit                int
	Sort                 SortField
	Compact              bool
	Versions             bool
	ConfigRoot           string
	WorldFile            string
	ExpandWorld          func(*portage.Config) ([]string, error)
	VDBPath              string
	RepoPath             string

	Format    string
	Print     []string
	JSON      bool
	Brief     bool
	OnlyNames bool
	CountOnly bool

	And bool
	Not string

	World  bool
	System bool

	DependsOn  string
	RequiredBy string

	HasUse     string
	HasVersion string

	Care       bool
	Overflow   bool
	Masked     bool
	Duplicates bool

	Dump bool
}

type rxPair struct {
	catRx     *regexp.Regexp
	pkgRx     *regexp.Regexp
	queryRx   *regexp.Regexp
	slotRx    *regexp.Regexp
	kwRx      *regexp.Regexp
	licRx     *regexp.Regexp
	notRx     *regexp.Regexp
	dependsRx *regexp.Regexp
}

func compileRegex(cfg SearchConfig) (*rxPair, error) {
	var rp rxPair
	var err error

	cf := func(pat string, target **regexp.Regexp) {
		if err != nil || pat == "" {
			return
		}
		if cfg.Regex {
			*target, err = regexp.Compile(pat)
		} else {
			*target, err = regexp.Compile(`(?i)` + regexp.QuoteMeta(pat))
		}
	}

	if cfg.Category != "" {
		cf(cfg.Category, &rp.catRx)
	}
	if cfg.Name != "" {
		cf(cfg.Name, &rp.pkgRx)
	}
	if cfg.Query != "" && cfg.Regex {
		cf(cfg.Query, &rp.queryRx)
	}
	if cfg.Slot != "" {
		cf(cfg.Slot, &rp.slotRx)
	}
	if cfg.Keywords != "" {
		cf(cfg.Keywords, &rp.kwRx)
	}
	if cfg.License != "" {
		cf(cfg.License, &rp.licRx)
	}
	if cfg.Not != "" {
		cf(cfg.Not, &rp.notRx)
	}
	if cfg.DependsOn != "" {
		cf(cfg.DependsOn, &rp.dependsRx)
	}

	return &rp, err
}

func Search(db *badger.DB, cfg SearchConfig) ([]SearchResult, error) {
	vdbPath := cfg.VDBPath
	if vdbPath == "" {
		vdbPath = "/var/db/pkg"
	}
	set, err := loadSelection(cfg)
	if err != nil {
		return nil, err
	}
	if set != nil && len(set.rules) == 0 {
		return []SearchResult{}, nil
	}
	if cfg.RequiredBy != "" {
		return searchRequiredBy(db, cfg, vdbPath, set)
	}

	rx, err := compileRegex(cfg)
	if err != nil {
		return nil, err
	}

	var maintainerPattern *regexp.Regexp
	if cfg.Maintainer != "" && cfg.Regex {
		maintainerPattern, err = regexp.Compile(cfg.Maintainer)
		if err != nil {
			return nil, fmt.Errorf("invalid maintainer regex %q: %w", cfg.Maintainer, err)
		}
	}

	queryLower := strings.ToLower(cfg.Query)
	queryGlob := !cfg.Regex && hasGlobMeta(cfg.Query)
	if queryGlob {
		if _, err := path.Match(queryLower, ""); err != nil {
			return nil, fmt.Errorf("invalid search glob %q: %w", cfg.Query, err)
		}
	}
	if cfg.HasVersion != "" {
		if _, err := path.Match(cfg.HasVersion, ""); err != nil {
			return nil, fmt.Errorf("invalid version glob %q: %w", cfg.HasVersion, err)
		}
	}
	parsedUse := parseUseFilter(cfg.Use)
	queryTokens := parseQueryTokens(cfg.Query, cfg.And)

	byName := cfg.Query != "" && !cfg.Description && !cfg.And
	var candidates []string
	if set != nil {
		for cp := range set.rules {
			if !byName || nameMatches(cp, cfg, queryLower, queryGlob, rx.queryRx) {
				candidates = append(candidates, cp)
			}
		}
		if len(candidates) == 0 {
			return []SearchResult{}, nil
		}
	} else if byName {
		candidates, err = matchingNames(db, cfg, queryLower, queryGlob, rx.queryRx)
		if err != nil {
			return nil, err
		}
		if len(candidates) == 0 && !cfg.IncludeInstalledOnly {
			return []SearchResult{}, nil
		}
	}
	var installed map[string][]InstalledVersion
	var missing map[string][]installedRecord
	if cfg.IncludeInstalledOnly {
		indexed := candidates
		if set != nil {
			indexed = nil
		}
		installed, missing, err = installedIndex(vdbPath, indexed, func(cp string) bool {
			if set != nil && len(set.rules[cp]) == 0 {
				return false
			}
			return !byName || nameMatches(cp, cfg, queryLower, queryGlob, rx.queryRx)
		}, set)
	} else if !(cfg.OnlyNames || cfg.CountOnly) || cfg.Installed || cfg.JSON {
		installed, _, err = installedIndex(vdbPath, candidates, nil, set)
	}
	if err != nil {
		return nil, err
	}
	var results []SearchResult
	seen := make(map[string]bool)
	var versionFilter func(*metadata.PackageMetadata) bool
	if cfg.HasVersion != "" || cfg.DependsOn != "" || set != nil && cfg.Slot != "" {
		versionFilter = func(m *metadata.PackageMetadata) bool {
			return (set == nil || rx.slotRx == nil || rx.slotRx.MatchString(m.SLOT)) && (cfg.HasVersion == "" || matchVersionGlob(m.Version, cfg.HasVersion)) && matchesDependency(m, rx.dependsRx)
		}
	}
	includeDeps := cfg.JSON || !(cfg.OnlyNames || cfg.CountOnly || cfg.Brief)
	preferred := make(map[string]*metadata.PackageMetadata, len(candidates))
	fromVDB := false
	collect := func(m *metadata.PackageMetadata) error {
		cp := m.Key()
		if !fromVDB {
			delete(missing, cp)
		}
		if !byName && versionFilter != nil && !versionFilter(m) {
			return nil
		}
		if includeDeps && (preferred[cp] == nil || ingest.PreferMetadata(m, preferred[cp])) {
			preferred[cp] = m
		}
		if seen[cp] {
			return nil
		}
		res := toSearchResult(m, installed[cp])
		if fromVDB {
			res.InstalledOnly = true
			res.IsMasked = false
			res.BestVersion = ""
		}

		if cfg.Orphaned && !m.MaintainerNeeded {
			return nil
		}
		if cfg.Maintainer != "" {
			matched := false
			for _, email := range m.Maintainers {
				if maintainerPattern != nil {
					matched = maintainerPattern.MatchString(email)
				} else {
					matched = strings.EqualFold(email, cfg.Maintainer) ||
						strings.Contains(strings.ToLower(email), strings.ToLower(cfg.Maintainer))
				}
				if matched {
					break
				}
			}
			if !matched {
				return nil
			}
		}
		if !matchesSearchResult(res, cfg, rx, parsedUse) {
			return nil
		}

		if cfg.HasUse != "" && !hasUseFlag(m.IUSE, cfg.HasUse) {
			return nil
		}

		if !byName && cfg.Query != "" {
			nameMatch := false
			descMatch := false

			if rx.queryRx != nil {
				nameMatch = regexNameMatch(rx.queryRx, m.Category, m.Package)
				descMatch = cfg.Description && rx.queryRx.MatchString(m.DESCRIPTION)
			} else if queryGlob {
				nameMatch = matchPackageGlob(queryLower, strings.ToLower(m.Category), strings.ToLower(m.Package))
			} else if cfg.And {
				nameMatch = matchAllTokens(strings.ToLower(m.Category), strings.ToLower(m.Package), queryTokens, cfg.Exact)
				descMatch = matchAllTokens(strings.ToLower(m.DESCRIPTION), "", queryTokens, cfg.Exact)
			} else if !cfg.Exact {
				nameMatch = strings.Contains(strings.ToLower(m.Category), queryLower) ||
					strings.Contains(strings.ToLower(m.Package), queryLower) ||
					strings.Contains(strings.ToLower(m.Category+"/"+m.Package), queryLower)
				descMatch = cfg.Description && strings.Contains(strings.ToLower(m.DESCRIPTION), queryLower)
			} else {
				nameMatch = strings.EqualFold(m.Category, cfg.Query) ||
					strings.EqualFold(m.Package, cfg.Query) || strings.EqualFold(m.Category+"/"+m.Package, cfg.Query)
				descMatch = cfg.Description && strings.EqualFold(m.DESCRIPTION, cfg.Query)
			}

			if !nameMatch && !descMatch {
				return nil
			}
		}

		seen[cp] = true
		results = append(results, res)
		return nil
	}

	if set != nil {
		err = set.collect(db, candidates, versionFilter, collect)
	} else if byName {
		err = collectPreferred(db, candidates, versionFilter, collect)
	} else {
		err = ingest.ScanRangeParallel(db, "pkg:", min(8, runtime.GOMAXPROCS(0)), collect)
	}
	if err != nil {
		return nil, err
	}

	fromVDB = true
	if err := collectInstalledOnly(missing, versionFilter, collect); err != nil {
		return nil, err
	}

	if cfg.Not != "" {
		results = filterByNot(results, rx.notRx)
	}

	if cfg.Installed {
		results = postFilter(results, cfg)
	}

	results = applyStatusFilters(results, cfg)

	if cfg.Versions || cfg.Duplicates {
		if set != nil {
			results = set.expand(results, cfg.Duplicates)
		} else {
			results, err = expandAllVersions(results, cfg)
			if err != nil {
				return nil, err
			}
		}
	}

	sortResults(results, cfg.Sort)

	if cfg.Limit > 0 && len(results) > cfg.Limit {
		results = results[:cfg.Limit]
	}

	if results == nil {
		results = []SearchResult{}
	}

	if cfg.Versions && !cfg.SkipVisibility && !cfg.Duplicates && len(results) != 0 {
		policy := cfg.Policy
		if set != nil {
			policy = set.policy
		} else if policy == nil && cfg.ConfigRoot != "" {
			policy, err = portage.LoadEffectiveConfig(cfg.ConfigRoot)
			if err != nil {
				return nil, err
			}
		}
		for i := range results {
			row := &results[i]
			for j := len(row.VersionInfo) - 1; j >= 0; j-- {
				if row.VersionVisible(row.VersionInfo[j], policy) {
					row.BestVisibleVersion = row.VersionInfo[j].Version
					break
				}
			}
		}
	}

	if includeDeps {
		populateDepFields(db, results, preferred)
	}

	return results, nil
}

// VersionVisible is shared by the JSON best version and the upgrade
// marker. A set can combine versions from different repositories.
func (r *SearchResult) VersionVisible(v VersionInfo, cfg *portage.Config) bool {
	repo := v.Repository
	if repo == "" {
		repo = r.Repository
	}
	slot := v.Slot
	if slot == "" {
		slot = "0"
	}
	record := metadata.PackageMetadata{Category: r.Category, Package: r.Package, Repository: repo, Version: v.Version,
		SLOT: slot, Subslot: v.Subslot, KEYWORDS: v.Keywords, IUSE: v.IUSE, REQUIRED_USE: v.RequiredUse, EAPI: v.EAPI, EAPIBanned: v.EAPIBanned}
	if cfg == nil || cfg.MakeConf["ARCH"] == "" {
		return v.Stable && !v.Masked && !v.EAPIBanned && record.Complete() && repositoryquery.SourceUseAllowed(&record, cfg, v.Stable)
	}
	return repositoryquery.SourceVisible(&record, cfg, cfg.MakeConf["ARCH"])
}

func regexNameMatch(rx *regexp.Regexp, category, pkg string) bool {
	return rx.MatchString(category) || rx.MatchString(pkg) || rx.MatchString(category+"/"+pkg)
}

func matchingNames(db *badger.DB, cfg SearchConfig, lower string, glob bool, rx *regexp.Regexp) ([]string, error) {
	// The sidecar belongs to the published read-only snapshot. Mutable databases
	// can acquire new keys independently, so always scan those directly.
	var names []string
	visit := func(cp string) error {
		if nameMatches(cp, cfg, lower, glob, rx) {
			names = append(names, cp)
		}
		return nil
	}
	if db.Opts().ReadOnly && db.Opts().Dir != "" {
		file := nameindex.Path(db.Opts().Dir)
		if !glob && rx == nil {
			if matches, err := nameindex.Search(file, cfg.Query, cfg.Exact); err == nil {
				return matches, nil
			}
		} else if all, err := nameindex.Search(file, "", false); err == nil {
			for _, cp := range all {
				visit(cp)
			}
			return names, nil
		}
	}
	err := ingest.QueryKeys(db, "pkg:", visit)
	return names, err
}

// Decode independent package records in parallel, then apply stateful filters in index order.
func collectPreferred(db *badger.DB, names []string, match func(*metadata.PackageMetadata) bool, collect func(*metadata.PackageMetadata) error) error {
	type lookup struct {
		m   *metadata.PackageMetadata
		err error
	}
	records := make([]lookup, len(names))
	workers := min(8, runtime.GOMAXPROCS(0), 1+len(names)/32)
	var wait sync.WaitGroup
	for start := range workers {
		wait.Go(func() {
			for i := start; i < len(names); i += workers {
				records[i].m, records[i].err = ingest.QueryMatching(db, names[i], match)
			}
		})
	}
	wait.Wait()
	for _, record := range records {
		if record.err != nil {
			return record.err
		}
		if record.m != nil {
			if err := collect(record.m); err != nil {
				return err
			}
		}
	}
	return nil
}

func hasGlobMeta(query string) bool {
	return strings.ContainsAny(query, "*?[")
}

func matchPackageGlob(pattern, category, pkg string) bool {
	if strings.Contains(pattern, "/") {
		matched, _ := path.Match(pattern, category+"/"+pkg)
		return matched
	}
	categoryMatch, _ := path.Match(pattern, category)
	packageMatch, _ := path.Match(pattern, pkg)
	return categoryMatch || packageMatch
}

func searchRequiredBy(db *badger.DB, cfg SearchConfig, vdbPath string, set *selection) ([]SearchResult, error) {
	filter := SearchConfig{Query: cfg.RequiredBy, Exact: strings.Contains(cfg.RequiredBy, "/")}
	names, err := matchingNames(db, filter, strings.ToLower(cfg.RequiredBy), false, nil)
	if err != nil || len(names) == 0 {
		return nil, err
	}
	target, err := ingest.Query(db, names[0])
	if err != nil || target == nil {
		return nil, err
	}
	seen := make(map[string]bool)
	var deps []string
	for _, raw := range append(target.DependAtoms(), target.RDependAtoms()...) {
		cp := extractCP(raw)
		if cp != "" && !seen[cp] {
			seen[cp] = true
			deps = append(deps, cp)
		}
	}
	if len(deps) == 0 {
		return []SearchResult{}, nil
	}
	installed, _, err := installedIndex(vdbPath, deps, nil, set)
	if err != nil {
		return nil, err
	}
	var results []SearchResult
	var match func(*metadata.PackageMetadata) bool
	if set != nil {
		match = set.matches
	}
	err = collectPreferred(db, deps, match, func(m *metadata.PackageMetadata) error {
		results = append(results, toSearchResult(m, installed[m.Key()]))
		return nil
	})
	if err != nil {
		return nil, err
	}
	sortResults(results, cfg.Sort)
	if cfg.Limit > 0 && len(results) > cfg.Limit {
		results = results[:cfg.Limit]
	}
	if results == nil {
		results = []SearchResult{}
	}
	return results, nil
}

func parseQueryTokens(query string, and bool) []string {
	if query == "" || !and {
		return nil
	}
	return strings.Fields(query)
}

func matchAllTokens(category, pkg string, tokens []string, exact bool) bool {
	if len(tokens) == 0 {
		return true
	}
	for _, token := range tokens {
		tokenLower := strings.ToLower(token)
		match := false
		if exact {
			if strings.EqualFold(category, token) || strings.EqualFold(pkg, token) {
				match = true
			}
		} else {
			if strings.Contains(category, tokenLower) || strings.Contains(pkg, tokenLower) {
				match = true
			}
		}
		if !match {
			return false
		}
	}
	return true
}

func matchesSearchResult(r SearchResult, cfg SearchConfig, rx *rxPair, parsedUse []useFilter) bool {
	if cfg.Category != "" {
		if rx.catRx != nil && !rx.catRx.MatchString(r.Category) {
			return false
		}
	}
	if cfg.Name != "" {
		if rx.pkgRx != nil && !rx.pkgRx.MatchString(r.Package) {
			return false
		}
	}
	if cfg.Slot != "" {
		if rx.slotRx != nil && !rx.slotRx.MatchString(r.Slot) {
			return false
		}
	}
	if cfg.Keywords != "" {
		if rx.kwRx != nil && !rx.kwRx.MatchString(r.Keywords) {
			return false
		}
	}
	if cfg.License != "" {
		if rx.licRx != nil && !rx.licRx.MatchString(r.License) {
			return false
		}
	}
	if cfg.Stable && !r.Stable {
		return false
	}
	if cfg.Testing && !r.Testing {
		return false
	}
	if cfg.Use != "" && !matchUseFilter(r.IUSE, parsedUse) {
		return false
	}
	return true
}

type useFilter struct {
	name     string
	required bool
}

func parseUseFilter(useStr string) []useFilter {
	var filters []useFilter
	for _, token := range strings.Fields(useStr) {
		if token == "" {
			continue
		}
		if strings.HasPrefix(token, "-") {
			filters = append(filters, useFilter{name: token[1:], required: false})
		} else if strings.HasPrefix(token, "+") {
			filters = append(filters, useFilter{name: token[1:], required: true})
		} else {
			filters = append(filters, useFilter{name: token, required: true})
		}
	}
	return filters
}

func matchUseFilter(iuse string, filters []useFilter) bool {
	if len(filters) == 0 {
		return true
	}
	flags := make(map[string]bool)
	for _, f := range strings.Fields(iuse) {
		if f == "" {
			continue
		}
		flags[strings.TrimLeft(f, "+-")] = true
	}
	for _, f := range filters {
		if f.required && !flags[f.name] {
			return false
		}
		if !f.required && flags[f.name] {
			return false
		}
	}
	return true
}

func hasUseFlag(iuse, flag string) bool {
	for _, f := range strings.Fields(iuse) {
		if f == flag || f == "+"+flag || f == "-"+flag {
			return true
		}
	}
	return false
}

func matchVersionGlob(version, pattern string) bool {
	matched, err := path.Match(pattern, version)
	return err == nil && matched
}

func postFilter(results []SearchResult, cfg SearchConfig) []SearchResult {
	if cfg.Installed {
		var filtered []SearchResult
		for _, r := range results {
			if r.Installed {
				filtered = append(filtered, r)
			}
		}
		return filtered
	}
	return results
}

func matchesDependency(m *metadata.PackageMetadata, rx *regexp.Regexp) bool {
	if rx == nil {
		return true
	}
	for _, field := range []string{m.DEPEND, m.RDEPEND} {
		for raw := range strings.FieldsSeq(field) {
			if cp := extractCP(raw); cp != "" && (rx.MatchString(cp) || rx.MatchString(raw)) {
				return true
			}
		}
	}
	return false
}

func extractCP(atomStr string) string {
	if !strings.Contains(atomStr, "/") {
		return ""
	}
	parsed, err := atom.Parse(strings.TrimSpace(atomStr))
	if err != nil {
		return ""
	}
	return parsed.CP()
}

func filterByNot(results []SearchResult, pattern *regexp.Regexp) []SearchResult {
	var filtered []SearchResult
	for _, r := range results {
		if !regexNameMatch(pattern, r.Category, r.Package) && !pattern.MatchString(r.Description) {
			filtered = append(filtered, r)
		}
	}
	return filtered
}

func applyStatusFilters(results []SearchResult, cfg SearchConfig) []SearchResult {
	if !cfg.Care && !cfg.Masked && !cfg.Overflow {
		return results
	}
	var filtered []SearchResult
	for _, r := range results {
		if cfg.Masked && !r.IsMasked {
			continue
		}
		if cfg.Overflow && !r.IsOverflow {
			continue
		}
		if cfg.Care {
			if !r.IsMasked && !r.IsOverflow {
				continue
			}
		}
		filtered = append(filtered, r)
	}
	return filtered
}

func expandAllVersions(results []SearchResult, cfg SearchConfig) ([]SearchResult, error) {
	if cfg.RepoPath == "" || len(results) == 0 {
		return results, nil
	}
	var repos []portage.RepoEntry
	if cfg.ConfigRoot != "" {
		var err error
		if cfg.SkipVisibility {
			// Resolve the selected master chain even when an unrelated
			// profile is unusable. Never erase an unsupported master EAPI.
			entries, readErr := portage.ReadEffectiveReposConf(cfg.ConfigRoot)
			if readErr != nil {
				// Metadata-only searches can run without a configuration
				// directory. Keep errors from an existing directory visible.
				if info, statErr := os.Stat(cfg.ConfigRoot); statErr != nil || info.IsDir() {
					return nil, readErr
				}
			}
			repos = walker.RepositoryEntries(nil, entries)
		} else {
			repos, err = portage.EffectiveRepositoryPolicyOrder(cfg.ConfigRoot)
			if err != nil {
				return nil, err
			}
		}
	}
	readers := make(map[string]*walker.PackageReader)
	var expanded []SearchResult
	for _, r := range results {
		if r.InstalledOnly {
			expanded = append(expanded, r)
			continue
		}
		root := r.RepoPath
		if root == "" {
			root = cfg.RepoPath
		}
		reader := readers[root]
		if reader == nil {
			var err error
			reader, err = walker.NewPackageReader(root, repos)
			if cfg.SkipVisibility && errors.Is(err, portage.ErrRepositoryLocation) {
				reader, err = walker.NewHeaderReader(root)
			}
			if err != nil {
				return nil, err
			}
			readers[root] = reader
		}
		versions, err := reader.Versions(r.Category + "/" + r.Package)
		if err != nil {
			return nil, err
		}
		expanded = appendExpanded(expanded, r, versions, cfg.Duplicates)
	}
	return expanded, nil
}

func appendExpanded(rows []SearchResult, original SearchResult, versions []walker.SourceVersion, duplicates bool) []SearchResult {
	sort.Slice(versions, func(i, j int) bool { return compareVersionStrings(versions[i].Version, versions[j].Version) < 0 })
	var names []string
	var details []VersionInfo
	var best SearchResult
	for _, v := range versions {
		if !eapi.Known(v.EAPI) {
			continue
		}
		m := v.Metadata
		if m == nil {
			// The source can establish a version but cannot inherit the
			// slot, flags or visibility of another indexed version.
			m = &metadata.PackageMetadata{Category: original.Category, Package: original.Package, Version: v.Version, EAPI: v.EAPI}
		}
		item := toSearchResult(m, original.InstalledVersions)
		item.Repository, item.RepoPath, item.OverlayIndex = original.Repository, original.RepoPath, original.OverlayIndex
		item.Maintainers, item.Orphaned = original.Maintainers, original.Orphaned
		if duplicates {
			rows = append(rows, item)
			continue
		}
		names = append(names, v.Version)
		if v.Metadata != nil {
			detail := versionDetails(m, item)
			detail.Repository = original.Repository
			details = append(details, detail)
		}
		best = item
	}
	if len(names) > 0 {
		best.AllVersions = names
		best.VersionInfo = details
		best.IUSE = collectedVersionIUSE(details)
		rows = append(rows, best)
	}
	return rows
}

func collectedVersionIUSE(versions []VersionInfo) string {
	seen := make(map[string]bool)
	var flags []string
	for _, version := range versions {
		for _, flag := range strings.Fields(version.IUSE) {
			if !seen[flag] {
				seen[flag] = true
				flags = append(flags, flag)
			}
		}
	}
	sort.SliceStable(flags, func(i, j int) bool {
		return strings.TrimLeft(flags[i], "+-") < strings.TrimLeft(flags[j], "+-")
	})
	return strings.Join(flags, " ")
}

func compareVersionStrings(a, b string) int {
	av, _ := atom.ParseVersion(a)
	bv, _ := atom.ParseVersion(b)
	if av == nil || bv == nil {
		return strings.Compare(a, b)
	}
	return av.Compare(bv)
}

func bestVersionString(versions []string) string {
	if len(versions) == 0 {
		return ""
	}
	best := versions[0]
	bestV, _ := atom.ParseVersion(best)
	for _, v := range versions[1:] {
		pv, _ := atom.ParseVersion(v)
		if bestV == nil && pv != nil {
			best, bestV = v, pv
			continue
		}
		if bestV != nil && pv != nil && pv.Compare(bestV) > 0 {
			best, bestV = v, pv
		}
	}
	return best
}

func populateDepFields(db *badger.DB, results []SearchResult, preferred map[string]*metadata.PackageMetadata) {
	// Filters, sorting, version expansion, and limits determine which rows
	// participate in reverse dependencies and the order in which they appear.
	rows := make(map[string][]int, len(results))
	for i := range results {
		cp := results[i].Category + "/" + results[i].Package
		rows[cp] = append(rows[cp], i)
	}

	for cp, indices := range rows {
		m := preferred[cp]
		if m == nil {
			// A range scan may have matched a non-preferred version. Dependency
			// fields have always described the preferred record in the index.
			var err error
			m, err = ingest.Query(db, cp)
			if err != nil || m == nil {
				continue
			}
		}
		var deps []string
		for _, dep := range append(m.DependAtoms(), m.RDependAtoms()...) {
			if target := extractCP(dep); target != "" {
				deps = append(deps, target)
			}
		}
		deps = uniqueStrings(deps)
		for _, i := range indices {
			results[i].DependsOn = deps
		}
	}
	for i := range results {
		cp := results[i].Category + "/" + results[i].Package
		for _, dep := range results[i].DependsOn {
			for _, target := range rows[dep] {
				if target != i {
					results[target].RequiredBy = append(results[target].RequiredBy, cp)
				}
			}
		}
	}
	for i := range results {
		results[i].RequiredBy = uniqueStrings(results[i].RequiredBy)
	}
}

func toSearchResult(m *metadata.PackageMetadata, installedVersions []InstalledVersion) SearchResult {
	installed := len(installedVersions) > 0
	installedVer := ""
	for _, installedVersion := range installedVersions {
		if installedVer == "" || compareVersionStrings(installedVersion.Version, installedVer) > 0 {
			installedVer = installedVersion.Version
		}
	}

	stable := false
	testing := false
	allTesting := true
	hasKeywords := false
	keywords := strings.Fields(m.KEYWORDS)
	for _, kw := range keywords {
		kw = strings.TrimSpace(kw)
		if kw == "" || kw == "-*" {
			continue
		}
		hasKeywords = true
		if strings.HasPrefix(kw, "~") {
			testing = true
		} else {
			stable = true
			allTesting = false
		}
	}

	isMasked := !hasKeywords || (!stable && !testing) || m.KEYWORDS == ""
	isOverflow := hasKeywords && allTesting && !stable

	return SearchResult{
		Category:          m.Category,
		Package:           m.Package,
		Version:           m.Version,
		Slot:              m.SLOT,
		Subslot:           m.Subslot,
		Description:       m.DESCRIPTION,
		Homepage:          m.HOMEPAGE,
		Keywords:          m.KEYWORDS,
		IUSE:              m.IUSE,
		License:           m.LICENSE,
		Maintainers:       append([]string(nil), m.Maintainers...),
		Orphaned:          m.MaintainerNeeded,
		Installed:         installed,
		Stable:            stable,
		Testing:           testing,
		IsMasked:          isMasked,
		IsOverflow:        isOverflow,
		BestVersion:       m.Version,
		InstalledVer:      installedVer,
		InstalledVersions: installedVersions,
		Repository:        m.Repository,
		RepoPath:          m.RepositoryPath,
		OverlayIndex:      m.OverlayIndex,
	}
}

func loadInstalledVersions(vdbPath, category, pkg string) []InstalledVersion {
	return loadInstalledIndex(vdbPath, []string{category + "/" + pkg})[category+"/"+pkg]
}

func loadInstalledIndex(vdbPath string, candidates []string) map[string][]InstalledVersion {
	installed, _, _ := installedIndex(vdbPath, candidates, nil, nil)
	return installed
}

func readInstalledVersion(dir, version string) (InstalledVersion, bool) {
	if atomVersion, _ := atom.ParseVersion(version); atomVersion == nil || vdb.RequireKnownEAPI(dir) != nil {
		return InstalledVersion{}, false
	}
	read := func(name string) string {
		data, _ := os.ReadFile(filepath.Join(dir, name))
		return strings.TrimSpace(string(data))
	}
	enabledSet := make(map[string]bool)
	for _, flag := range strings.Fields(read("USE")) {
		enabledSet[flag] = true
	}
	var enabled, disabled []string
	for _, raw := range strings.Fields(read("IUSE")) {
		flag := strings.TrimLeft(raw, "+-")
		if enabledSet[flag] {
			enabled = append(enabled, flag)
		} else {
			disabled = append(disabled, "-"+flag)
		}
	}
	buildTime, _ := strconv.ParseInt(read("BUILD_TIME"), 10, 64)
	return InstalledVersion{
		Version: version, Slot: read("SLOT"), Repository: read("repository"),
		BuildTime: buildTime, EnabledUSE: enabled, DisabledUSE: disabled,
		Restrict: read("RESTRICT"),
	}, true
}

func findInstalledVersion(vdbCPPath, pkg string) string {
	entries, err := os.ReadDir(vdbCPPath)
	if err != nil {
		return ""
	}
	best := ""
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasPrefix(name, pkg+"-") {
			ver := name[len(pkg)+1:]
			if ver != "" && (best == "" || compareVersionStrings(ver, best) > 0) {
				best = ver
			}
		}
	}
	return best
}

func sortResults(results []SearchResult, s SortField) {
	sort.Slice(results, func(i, j int) bool {
		switch s {
		case SortByVersion:
			a, _ := atom.ParseVersion(results[i].Version)
			b, _ := atom.ParseVersion(results[j].Version)
			if a != nil && b != nil {
				cmp := a.Compare(b)
				if cmp != 0 {
					return cmp > 0
				}
			}
		case SortBySlot:
			if results[i].Slot != results[j].Slot {
				return results[i].Slot < results[j].Slot
			}
		}
		if results[i].Category != results[j].Category {
			return results[i].Category < results[j].Category
		}
		if results[i].Package != results[j].Package {
			return results[i].Package < results[j].Package
		}
		vi, _ := atom.ParseVersion(results[i].Version)
		vj, _ := atom.ParseVersion(results[j].Version)
		if vi != nil && vj != nil {
			return vi.Compare(vj) > 0
		}
		return results[i].Version > results[j].Version
	})
}

func matchField(field, query, queryLower string, exact bool) bool {
	if query == "" {
		return true
	}
	if exact {
		return strings.EqualFold(field, query)
	}
	return strings.Contains(strings.ToLower(field), queryLower)
}

func uniqueStrings(in []string) []string {
	seen := make(map[string]bool)
	var out []string
	for _, s := range in {
		if s == "" {
			continue
		}
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
