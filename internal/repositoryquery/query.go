// Package repositoryquery provides low-latency, read-only queries over the
// indexed repository snapshot using the same package policy inputs as the
// resolver.
package repositoryquery

import (
	"fmt"
	"runtime"
	"sort"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/depstring"
	eapis "github.com/airencracken/arise/internal/eapi"
	"github.com/airencracken/arise/internal/ingest"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/portage"
	"github.com/dgraph-io/badger/v4"
)

// BestBinary returns the highest binary-package index entry satisfying query
// and current package mask and keyword policy.
func BestBinary(index *binpkg.PackagesIndex, cfg *portage.Config, query string) (binpkg.PackageIndexEntry, error) {
	return bestBinary(index, cfg, query, false)
}

// BestBinaryMetadata also inspects legacy dialects that Arise can read
// but cannot install. Version 0 Packages indexes may omit EAPI entirely.
func BestBinaryMetadata(index *binpkg.PackagesIndex, cfg *portage.Config, query string) (binpkg.PackageIndexEntry, error) {
	return bestBinary(index, cfg, query, true)
}

func bestBinary(index *binpkg.PackagesIndex, cfg *portage.Config, query string, diagnostic bool) (binpkg.PackageIndexEntry, error) {
	rule, err := atom.ParsePackageAtom(query)
	if err != nil {
		return nil, fmt.Errorf("repository query: parse atom: %w", err)
	}
	arch := runtimeArch()
	if cfg != nil && cfg.MakeConf["ARCH"] != "" {
		arch = cfg.MakeConf["ARCH"]
	}
	var best binpkg.PackageIndexEntry
	var version *atom.Version
	prefix := rule.Key() + "-"
	for _, entry := range index.Packages {
		if level := entry["EAPI"]; level != "" {
			f := eapis.Lookup(level)
			if !f.Known || !diagnostic && !f.Executable {
				continue
			}
		}
		cpv := entry["CPV"]
		if !strings.HasPrefix(cpv, prefix) {
			continue
		}
		parsed, parseErr := atom.Parse(cpv)
		if parseErr != nil || parsed.Version == nil || parsed.Key() != rule.Key() {
			continue
		}
		slot, repository := entry["SLOT"], entry["repository"]
		if repository == "" {
			repository = entry["REPOSITORY"]
		}
		mainSlot, subslot, _ := strings.Cut(slot, "/")
		if !rule.MatchesProvider(parsed.Version, mainSlot, subslot, repository) || !binaryUseMatches(rule.UseFlags, entry, diagnostic) {
			continue
		}
		if cfg != nil {
			if cfg.PackageMaskStatus(cpv, slot, repository).Masked {
				continue
			}
			if keywords, present := entry["KEYWORDS"]; present &&
				!cfg.KeywordAcceptedFor(cpv, slot, repository, keywords, arch) {
				continue
			}
		}
		if version != nil {
			cmp := parsed.Version.Compare(version)
			if cmp < 0 || cmp == 0 && entry.BuildID() <= best.BuildID() {
				continue
			}
		}
		best, version = entry, parsed.Version
	}
	return best, nil
}

func binaryUseMatches(requirements []atom.UseFlag, entry binpkg.PackageIndexEntry, diagnostic bool) bool {
	required := entry["REQUIRED_USE"]
	if diagnostic {
		required = ""
	}
	if len(requirements) == 0 && required == "" {
		return true
	}
	enabled, declared := make(map[string]bool), make(map[string]bool)
	for _, flag := range strings.Fields(entry["IUSE"] + " " + entry["IUSE_EFFECTIVE"]) {
		declared[strings.TrimLeft(flag, "+-")] = true
	}
	use, recorded := entry["USE"]
	for flag := range strings.FieldsSeq(use) {
		enabled[strings.TrimLeft(flag, "+-")] = !strings.HasPrefix(flag, "-")
	}
	// Validate the build against its declarations before inferring any
	// flags from signed USE tokens for legacy atom matching.
	if required != "" && (!recorded || depstring.ValidateDeclarations(entry["IUSE"], "") != nil || !requiredUseMatches(required, declared, enabled)) {
		return false
	}
	if len(requirements) == 0 {
		return true
	}
	for name := range enabled {
		declared[name] = true
	}
	return atom.UseDependenciesMatch(requirements, enabled, declared, nil)
}

func requiredUseMatches(expr string, declared, enabled map[string]bool) bool {
	if expr == "" {
		return true
	}
	parsed, err := depstring.ParseRequiredUseFor(expr, declared)
	return err == nil && depstring.RequiredUseSatisfied(parsed, enabled)
}

func sourceUseMatches(requirements []atom.UseFlag, record *metadata.PackageMetadata, cfg *portage.Config, slot, arch string, checkRequired bool) bool {
	if len(requirements) == 0 && (!checkRequired || record.REQUIRED_USE == "") {
		return true
	}
	stable := cfg.StableKeywordFor(record.CPV(), slot, record.Repository, record.KEYWORDS, arch)
	enabled, declared := sourceFlags(record, cfg, slot, stable)
	return atom.UseDependenciesMatch(requirements, enabled, declared, nil) && (!checkRequired || requiredUseMatches(record.REQUIRED_USE, declared, enabled))
}

// SourceUseAllowed applies a known stability decision when the caller has
// keyword status but no architecture to recalculate it from.
func SourceUseAllowed(record *metadata.PackageMetadata, cfg *portage.Config, stable bool) bool {
	if record.REQUIRED_USE == "" {
		return true
	}
	enabled, declared := sourceFlags(record, cfg, sourceSlot(record), stable)
	return requiredUseMatches(record.REQUIRED_USE, declared, enabled)
}

func sourceFlags(record *metadata.PackageMetadata, cfg *portage.Config, slot string, stable bool) (map[string]bool, map[string]bool) {
	enabled := cfg.EffectiveUseForStability(record.CPV(), slot, record.Repository, stable)
	declared := depstring.IUSEDefaults(record.IUSE)
	for name, on := range declared {
		declared[name] = true
		if _, set := enabled[name]; !set {
			enabled[name] = on
		}
	}
	for _, name := range cfg.ImplicitIUSE() {
		declared[name] = true
	}
	return enabled, declared
}

// SourceVisible applies profile masks, keyword policy and PMS 7.3.4.
// Diagnostic lookups deliberately retain records with unsatisfied constraints.
func SourceVisible(record *metadata.PackageMetadata, cfg *portage.Config, arch string) bool {
	if record.EAPIBanned || !record.Complete() {
		return false
	}
	slot := sourceSlot(record)
	if cfg.PackageMaskStatus(record.CPV(), slot, record.Repository).Masked || !cfg.KeywordAcceptedFor(record.CPV(), slot, record.Repository, record.KEYWORDS, arch) {
		return false
	}
	return sourceUseMatches(nil, record, cfg, slot, arch, true)
}

func sourceSlot(m *metadata.PackageMetadata) string {
	if m.Subslot != "" {
		return m.SLOT + "/" + m.Subslot
	}
	return m.SLOT
}

// MatchesSource checks package set constraints independently of keyword
// visibility. The same USE defaults apply to selected and visible queries.
func MatchesSource(rule *atom.Atom, m *metadata.PackageMetadata, cfg *portage.Config) bool {
	if rule.CP() != m.Key() {
		return false
	}
	var version *atom.Version
	if rule.Version != nil {
		v, err := atom.ParseVersion(m.Version)
		if err != nil {
			return false
		}
		version = v
	}
	if !rule.MatchesProvider(version, m.SLOT, m.Subslot, m.Repository) {
		return false
	}
	if len(rule.UseFlags) == 0 {
		return true
	}
	arch := runtimeArch()
	if cfg != nil && cfg.MakeConf["ARCH"] != "" {
		arch = cfg.MakeConf["ARCH"]
	}
	return sourceUseMatches(rule.UseFlags, m, cfg, sourceSlot(m), arch, false)
}

// Visible returns all visible repository records satisfying query, ordered
// from lowest to highest Gentoo version and then repository priority.
func Visible(db *badger.DB, cfg *portage.Config, query string) ([]*metadata.PackageMetadata, error) {
	return matchingRecords(db, cfg, query, false)
}

func matchingRecords(db *badger.DB, cfg *portage.Config, query string, diagnostic bool) ([]*metadata.PackageMetadata, error) {
	rule, err := atom.ParsePackageAtom(query)
	if err != nil {
		return nil, fmt.Errorf("repository query: parse atom: %w", err)
	}
	records, err := ingest.QueryVersions(db, rule.Key())
	if err != nil {
		return nil, err
	}
	arch := runtimeArch()
	if cfg != nil && cfg.MakeConf["ARCH"] != "" {
		arch = cfg.MakeConf["ARCH"]
	}

	var result []*metadata.PackageMetadata
	for _, record := range records {
		if !MatchesSource(rule, record, cfg) || (!diagnostic && !SourceVisible(record, cfg, arch)) {
			continue
		}
		result = append(result, record)
	}
	if diagnostic && len(result) == 0 && rule.Op == atom.OpEq && rule.Slot == "" && rule.SlotOp == atom.SlotOpNone && len(rule.UseFlags) == 0 {
		id, err := ingest.UnknownIdentity(db, rule.Key(), rule.Version.Raw, rule.Repo)
		if err != nil {
			return nil, err
		}
		if id != nil {
			return []*metadata.PackageMetadata{id}, nil
		}
	}
	sort.Slice(result, func(i, j int) bool { return lessCandidate(result[i], result[j]) })
	return result, nil
}

// BestVisible returns the highest visible record satisfying query.
func BestVisible(db *badger.DB, cfg *portage.Config, query string) (*metadata.PackageMetadata, error) {
	records, err := Visible(db, cfg, query)
	if err != nil || len(records) == 0 {
		return nil, err
	}
	return records[len(records)-1], nil
}

// BestMatching returns the highest indexed repository record satisfying query
// without applying mask or keyword policy. Exact diagnostic queries use this
// to inspect candidates whose invisibility is itself the fact under review.
func BestMatching(db *badger.DB, query string) (*metadata.PackageMetadata, error) {
	result, err := matchingRecords(db, nil, query, true)
	if err != nil {
		return nil, err
	}
	if len(result) == 0 {
		return nil, nil
	}
	return result[len(result)-1], nil
}

func lessCandidate(a, b *metadata.PackageMetadata) bool {
	left, leftErr := atom.ParseVersion(a.Version)
	right, rightErr := atom.ParseVersion(b.Version)
	if leftErr == nil && rightErr == nil {
		if comparison := left.Compare(right); comparison != 0 {
			return comparison < 0
		}
	}
	if a.RepositoryPriority != b.RepositoryPriority {
		return a.RepositoryPriority < b.RepositoryPriority
	}
	if a.OverlayIndex != b.OverlayIndex {
		return a.OverlayIndex < b.OverlayIndex
	}
	return a.Repository < b.Repository
}

type requiredUseFilter func(record *metadata.PackageMetadata, cp, cpv, slot string, stable bool) bool

// Project only declared flags. Membership includes disabled declarations,
// so the same map can check the expression's domain and its truth value.
func scanRequiredUse(cfg *portage.Config) requiredUseFilter {
	implicit := cfg.ImplicitIUSE()
	var index *portage.UseIndex
	if cfg != nil {
		index = cfg.NewUseIndex()
	}
	return func(m *metadata.PackageMetadata, cp, cpv, slot string, stable bool) bool {
		if m.REQUIRED_USE == "" {
			return true
		}
		use := depstring.IUSEDefaults(m.IUSE)
		for _, flag := range implicit {
			if _, exists := use[flag]; !exists {
				use[flag] = false
			}
		}
		if index != nil {
			index.Apply(cp, cpv, slot, m.Repository, stable, func(flag string, on bool) {
				if _, declared := use[flag]; declared {
					use[flag] = on
				}
			})
		}
		return requiredUseMatches(m.REQUIRED_USE, use, use)
	}
}

// AllBestVisible selects one record per CP in a single ordered scan. A second
// round of per-package lookups would decode every record twice.
func AllBestVisible(db *badger.DB, cfg *portage.Config) ([]*metadata.PackageMetadata, error) {
	arch := runtimeArch()
	if cfg != nil && cfg.MakeConf["ARCH"] != "" {
		arch = cfg.MakeConf["ARCH"]
	}
	visibility := cfg.VisibilityStatusFilter(arch)
	useMatches := scanRequiredUse(cfg)
	var result []*metadata.PackageMetadata
	err := ingest.ScanRangeParallel(db, "pkg:", min(8, runtime.GOMAXPROCS(0)), func(record *metadata.PackageMetadata) error {
		if record.EAPIBanned || !record.Complete() {
			return nil
		}
		slot := sourceSlot(record)
		cp, cpv := record.Key(), record.CPV()
		status := visibility(cp, cpv, slot, record.Repository, record.KEYWORDS)
		if !status.Accepted || !useMatches(record, cp, cpv, slot, status.Stable) {
			return nil
		}
		last := len(result) - 1
		if last < 0 || result[last].Key() != cp {
			result = append(result, record)
		} else if lessCandidate(result[last], record) {
			result[last] = record
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func runtimeArch() string {
	switch runtime.GOARCH {
	case "386":
		return "x86"
	case "arm":
		return "arm"
	case "arm64":
		return "arm64"
	case "ppc":
		return "ppc"
	case "ppc64":
		return "ppc64"
	case "riscv64":
		return "riscv"
	case "s390x":
		return "s390"
	default:
		return strings.TrimSpace(runtime.GOARCH)
	}
}

// SourceFlags returns the same enabled and declared flags as visibility queries.
func SourceFlags(record *metadata.PackageMetadata, cfg *portage.Config) (map[string]bool, map[string]bool) {
	slot := sourceSlot(record)
	return sourceFlags(record, cfg, slot, cfg.StableKeywordFor(record.CPV(), slot, record.Repository, record.KEYWORDS, cfg.MakeConf["ARCH"]))
}
