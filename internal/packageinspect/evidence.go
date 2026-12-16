package packageinspect

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/airencracken/arise/internal/eapi"
	"github.com/airencracken/arise/internal/ebuild"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/arise/internal/vdb"
	"github.com/airencracken/gentooling"
)

// Filter before inspecting USE, reverse dependencies, visibility or kernel
// modules. Use fresh slices so that callers can reuse the original snapshot.
func inspectable(ctx context.Context, s *gentooling.SystemSnapshot, sel querySelector, opts Options) error {
	installed := make([]gentooling.InstalledPackage, 0, len(s.Installed.Packages))
	s.Installed.Issues = slices.Clip(s.Installed.Issues)
	s.Candidates.Issues = slices.Clip(s.Candidates.Issues)
	for _, p := range s.Installed.Packages {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := checkInstalled(opts.VDB, p); err != nil {
			issue := unusable(p.ID, "", err)
			issue.Package.Repository = ""
			if opts.VDB != "" {
				issue.Path = filepath.Join(opts.VDB, p.ID.CPV(), "EAPI")
			}
			if opts.Strict {
				return issue
			}
			s.Installed.Issues = append(s.Installed.Issues, issue)
			continue
		}
		installed = append(installed, p)
	}
	s.Installed.Packages = installed
	var candidates []gentooling.RepositoryCandidate
	for _, c := range s.Candidates.Candidates {
		if err := ctx.Err(); err != nil {
			return err
		}
		// Check the filename before consulting any cache fields. Only selected
		// packages need source and eclass reads.
		if !sel.names(c.ID) {
			continue
		}
		if err := checkCandidate(c, opts); err != nil {
			issue := unusable(c.ID, c.MetadataPath, err)
			if opts.Strict {
				return issue
			}
			s.Candidates.Issues = append(s.Candidates.Issues, issue)
			continue
		}
		candidates = append(candidates, c)
	}
	s.Candidates.Candidates = candidates
	return nil
}

func (s querySelector) names(id gentooling.PackageID) bool {
	if s.atom == nil {
		return s.name == id.Name
	}
	return s.atom.Category == id.Category && s.atom.Package == id.Name
}

func unusable(id gentooling.PackageID, path string, err error) gentooling.Issue {
	id.Slot, id.Subslot = "", ""
	return gentooling.Issue{Path: path, Code: gentooling.IssueInvalidMetadata, Package: &id, Message: err.Error(), Cause: err}
}

func checkInstalled(root string, p gentooling.InstalledPackage) error {
	if !eapi.Lookup(p.EAPI).Known {
		return fmt.Errorf("unsupported installed EAPI %q", p.EAPI)
	}
	if root != "" {
		level, err := vdb.ReadKnownEAPI(filepath.Join(root, p.ID.CPV()))
		if err != nil {
			return err
		}
		if level != p.EAPI {
			return fmt.Errorf("installed EAPI changed during inspection")
		}
	}
	return nil
}

func checkCandidate(c gentooling.RepositoryCandidate, opts Options) error {
	repos := opts.Repositories
	if !eapi.Lookup(c.EAPI).Known {
		return fmt.Errorf("unsupported repository EAPI %q", c.EAPI)
	}
	// In-memory callers can supply evaluated metadata without a cache.
	if c.MetadataPath == "" {
		return nil
	}
	id := c.ID
	entries := make([]portage.RepoEntry, 0, len(repos))
	for _, repo := range repos {
		entries = append(entries, portage.RepoEntry{Name: repo.Name, Location: repo.Location, Masters: repo.Masters})
	}
	roots, err := portage.RepositoryLookupDirectoriesIn(opts.Files, entries, id.Repository)
	if err != nil {
		return err
	}
	if len(roots) == 0 || c.MetadataPath != filepath.Join(roots[0], "metadata", "md5-cache", id.CPV()) {
		return fmt.Errorf("cache path disagrees with repository identity")
	}
	categories, err := opts.Files.Categories(roots...)
	if err != nil {
		return err
	}
	if !categories.AllowsPackage(id.Category, id.Name) {
		return fmt.Errorf("package %q is outside the repository category list", id.CP())
	}
	path := filepath.Join(roots[0], id.CP(), id.Name+"-"+id.Version+".ebuild")
	stat := opts.Files.Lstat
	if opts.FollowRepositoryLinks {
		stat = opts.Files.Stat
	}
	info, err := stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("missing or invalid ebuild %q", path)
	}
	source, err := opts.Files.ReadFile(path)
	if err != nil {
		return err
	}
	level := ebuild.HeaderEAPI(string(source))
	if level == "" {
		level = "0"
	}
	if level != c.EAPI {
		return fmt.Errorf("ebuild EAPI %q differs from cached EAPI %q", level, c.EAPI)
	}
	for i, root := range roots {
		roots[i] = filepath.Join(root, "eclass")
	}
	m := metadata.PackageMetadata{EAPI: level}
	if !metadata.NewEclassDigestsIn(opts.Files, roots...).ReadMD5Cache(c.MetadataPath, source, &m) {
		return fmt.Errorf("invalid or stale repository metadata")
	}
	if !sameEvidence(c, m) {
		return fmt.Errorf("repository metadata changed during inspection")
	}
	return nil
}

// The cache can change after the stabilized snapshot. Verify the actual
// fields that will be reported, even if the source digest is still valid.
func sameEvidence(c gentooling.RepositoryCandidate, m metadata.PackageMetadata) bool {
	deps := gentooling.DependencyMetadata{Depend: m.DEPEND, RDepend: m.RDEPEND, BDepend: m.BDEPEND, IDepend: m.IDEPEND, PDepend: m.PDEPEND}
	if c.ID.Slot != m.SLOT || c.ID.Subslot != m.Subslot || c.RequiredUse != m.REQUIRED_USE || c.Dependencies != deps || !slices.Equal(c.Keywords, strings.Fields(m.KEYWORDS)) {
		return false
	}
	inherited := m.INHERITED
	if m.Unknown["INHERITED"] != "" {
		inherited = m.Unknown["INHERITED"]
	}
	if !slices.Equal(c.Inherited, strings.Fields(inherited)) {
		return false
	}
	flags := strings.Fields(m.IUSE)
	if len(flags) != len(c.DeclaredUse) {
		return false
	}
	for i, f := range c.DeclaredUse {
		if flags[i] != f.String() {
			return false
		}
	}
	return true
}

// CandidateOptions scopes an ordinary inspection to the requested package.
// Strict inspection retains full repository integrity checks. The installed
// inventory stays complete in both modes for reverse dependency analysis.
func CandidateOptions(query string, integrity gentooling.IntegrityMode) (gentooling.CandidateOptions, error) {
	opts := gentooling.CandidateOptions{Integrity: integrity, AcceptEAPI: eapi.Known}
	sel, err := newSelector(query)
	if err != nil {
		return opts, err
	}
	if integrity == gentooling.AllowPartial {
		if sel.atom == nil {
			opts.Package = sel.name
		} else {
			opts.Category, opts.Package = sel.atom.Category, sel.atom.Package
		}
	}
	return opts, nil
}
