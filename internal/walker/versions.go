package walker

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/eapi"
	"github.com/airencracken/arise/internal/ebuild"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/portage"
	"github.com/airencracken/gentooling"
)

// PackageReader inspects one package directory at a time without sourcing
// ebuilds. Its eclass checksums live only for the current query.
type PackageReader struct {
	categories gentooling.RepositoryCategories
	root       string
	name       string
	banned     map[string]bool
	digests    *metadata.EclassDigests
}

// NewHeaderReader lists source identities without reading any cache. It
// supports inspection when the repository's master chain cannot be resolved.
func NewHeaderReader(root string) (*PackageReader, error) {
	if st, err := os.Stat(root); err != nil {
		return nil, err
	} else if !st.IsDir() {
		return nil, fmt.Errorf("repository %q is not a directory", root)
	}
	if err := portage.ValidateRepositoryProfiles(root); err != nil {
		return nil, err
	}
	categories, err := gentooling.ReadRepositoryCategories(root)
	if err != nil {
		return nil, err
	}
	return &PackageReader{root: root, name: repositoryName(root), categories: categories}, nil
}

func NewPackageReader(root string, repositories []portage.RepoEntry) (*PackageReader, error) {
	return newPackageReader(root, repositories, true)
}

// NewSourceReader resolves the master chain and category policy without
// opening cache entries. A repair planner only needs executable versions.
func NewSourceReader(root string, repositories []portage.RepoEntry) (*PackageReader, error) {
	return newPackageReader(root, repositories, false)
}

func newPackageReader(root string, repositories []portage.RepoEntry, cache bool) (*PackageReader, error) {
	if st, err := os.Stat(root); err != nil {
		return nil, err
	} else if !st.IsDir() {
		return nil, fmt.Errorf("repository %q is not a directory", root)
	}
	tree := portage.RepoEntry{Name: repositoryName(root), Location: root, Masters: readRepositoryMasters(root)}
	dirs, err := portage.RepositoryLookupDirectories(selectTree(repositories, tree), tree.Name)
	if err != nil {
		return nil, err
	}
	categories, err := gentooling.ReadRepositoryCategories(dirs...)
	if err != nil {
		return nil, err
	}
	r := &PackageReader{root: root, name: tree.Name, categories: categories}
	r.banned, _ = readRepositoryEAPIPolicy(root)
	if cache {
		for i, dir := range dirs {
			dirs[i] = filepath.Join(dir, "eclass")
		}
		r.digests = metadata.NewEclassDigests(dirs...)
	}
	return r, nil
}

// SourceVersion identifies a file even if its contents cannot establish
// visibility. Only a verified cache entry supplies package metadata.
type SourceVersion struct {
	Version    string
	Repository string
	EAPI       string
	EAPIBanned bool
	Metadata   *metadata.PackageMetadata
}

func (r *PackageReader) Versions(cp string) ([]SourceVersion, error) {
	a, err := atom.ParsePackageAtom(cp)
	if err != nil || a.CP() != cp {
		return nil, fmt.Errorf("invalid package name %q", cp)
	}
	if !r.categories.AllowsPackage(a.Category, a.Package) {
		return nil, nil
	}
	dir := filepath.Join(r.root, a.Category)
	var versions []SourceVersion
	err = visitRecipes(context.Background(), dir, a.Category, a.Package, func(file sourceFile) error {
		path, ver := file.path, file.version
		pf := a.Package + "-" + ver
		source, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		level := ebuild.HeaderEAPI(string(source))
		if level == "" {
			level = "0"
		}
		v := SourceVersion{Version: ver, Repository: r.name, EAPI: level, EAPIBanned: r.banned[level]}
		// PMS 2.1 and 7.3.1. The first physical statement controls whether
		// it is even permissible to look at the cache for this version.
		if eapi.Known(level) && r.digests != nil {
			record := &metadata.PackageMetadata{Category: a.Category, Package: a.Package, Version: ver, Repository: r.name, RepositoryPath: r.root, EAPI: level, EAPIBanned: r.banned[level]}
			if r.digests.ReadMD5Cache(filepath.Join(r.root, "metadata/md5-cache", a.Category, pf), source, record) {
				v.Metadata = record
			}
		}
		versions = append(versions, v)
		return nil
	})
	if pe, ok := err.(*os.PathError); ok && pe.Path == filepath.Join(dir, a.Package) && (os.IsNotExist(err) || errors.Is(err, syscall.ENOTDIR)) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return versions, nil
}
