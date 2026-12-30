package search

import (
	"fmt"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/installedquery"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/repositoryquery"
	"github.com/airencracken/arise/internal/world"
	"github.com/dgraph-io/badger/v4"
)

// Resolve the same @world union as the solver. Applying both filters
// means their intersection, which is @system.
type selection struct {
	policy   *portage.Config
	rules    map[string][]*atom.Atom
	versions map[string][]*metadata.PackageMetadata
}

func loadSelection(cfg SearchConfig) (*selection, error) {
	if !cfg.System && !cfg.World {
		return nil, nil
	}
	root := cfg.ConfigRoot
	if root == "" {
		root = "/etc/portage"
	}
	policy := cfg.Policy
	if policy == nil {
		var err error
		policy, err = portage.LoadEffectiveConfig(root)
		if err != nil {
			return nil, fmt.Errorf("load system set: %w", err)
		}
	}
	entries := slices.Clone(policy.SystemSet)
	if cfg.World && !cfg.System && cfg.ExpandWorld != nil {
		var err error
		entries, err = cfg.ExpandWorld(policy)
		if err != nil {
			return nil, fmt.Errorf("load world set: %w", err)
		}
	} else if cfg.World && !cfg.System {
		path := cfg.WorldFile
		if path == "" {
			path = "/var/lib/portage/world"
		}
		selected, err := world.LoadWorld(path)
		if err != nil {
			return nil, fmt.Errorf("load world set: %w", err)
		}
		entries = slices.Concat(entries, policy.ProfileSet, selected.Atoms)
	}
	s := &selection{policy: policy, rules: make(map[string][]*atom.Atom), versions: make(map[string][]*metadata.PackageMetadata)}
	for _, raw := range entries {
		a, err := atom.ParsePackageAtom(raw)
		if err != nil {
			return nil, fmt.Errorf("invalid set entry %q: %w", raw, err)
		}
		s.rules[a.CP()] = append(s.rules[a.CP()], a)
	}
	return s, nil
}

func (s *selection) matches(m *metadata.PackageMetadata) bool {
	if !m.Complete() {
		return false
	}
	for _, rule := range s.rules[m.Key()] {
		if repositoryquery.MatchesSource(rule, m, s.policy) {
			return true
		}
	}
	return false
}

// Use the installed slot, origin and built USE for installed-only records.
// A selected slot can disappear from the tree while another remains.
func (s *selection) matchesInstalled(cp, dir string, r InstalledVersion) (bool, error) {
	version, err := atom.ParseVersion(r.Version)
	if err != nil {
		return false, err
	}
	pkg := installedquery.Package{CPV: cp + "-" + r.Version, Version: version, Slot: r.Slot, Repository: r.Repository}
	for _, rule := range s.rules[cp] {
		if ok, err := pkg.Matches(dir, rule, nil); ok || err != nil {
			return ok, err
		}
	}
	return false, nil
}

// Set searches have a bounded list of keys. Look up just those names
// and retain matching records for display without re-reading the tree.
func (s *selection) collect(db *badger.DB, names []string, filter func(*metadata.PackageMetadata) bool, collect func(*metadata.PackageMetadata) error) error {
	for _, cp := range names {
		records, err := ingest.QueryVersions(db, cp)
		if err != nil {
			return err
		}
		byVersion := make(map[string]*metadata.PackageMetadata)
		for _, m := range records {
			if !s.matches(m) || filter != nil && !filter(m) {
				continue
			}
			if old := byVersion[m.Version]; old == nil || ingest.PreferMetadata(m, old) {
				byVersion[m.Version] = m
			}
		}
		if len(byVersion) == 0 {
			continue
		}
		versions := make([]*metadata.PackageMetadata, 0, len(byVersion))
		for _, m := range byVersion {
			versions = append(versions, m)
		}
		slices.SortFunc(versions, func(a, b *metadata.PackageMetadata) int {
			if c := compareVersionStrings(a.Version, b.Version); c != 0 {
				return c
			}
			return strings.Compare(a.Repository, b.Repository)
		})
		s.versions[cp] = versions
		if err := collect(versions[len(versions)-1]); err != nil {
			return err
		}
	}
	return nil
}

func (s *selection) expand(rows []SearchResult, duplicates bool) []SearchResult {
	var expanded []SearchResult
	for _, row := range rows {
		versions := s.versions[row.Category+"/"+row.Package]
		if len(versions) == 0 {
			expanded = append(expanded, row)
			continue
		}
		for _, m := range versions {
			item := toSearchResult(m, row.InstalledVersions)
			if duplicates {
				expanded = append(expanded, item)
				continue
			}
			row.AllVersions = append(row.AllVersions, m.Version)
			row.VersionInfo = append(row.VersionInfo, versionDetails(m, item))
		}
		if !duplicates {
			row.IUSE = collectedVersionIUSE(row.VersionInfo)
			expanded = append(expanded, row)
		}
	}
	return expanded
}
