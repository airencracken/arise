package walker

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/eapi"
	"github.com/airencracken/arise/internal/ebuild"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/portage"
)

// PackageReader inspects one package directory at a time without sourcing
// ebuilds. Its eclass checksums live only for the current query.
type PackageReader struct {
	root    string
	name    string
	banned  map[string]bool
	digests *metadata.EclassDigests
}

// NewHeaderReader lists source identities without reading any cache. It
// supports inspection when the repository's master chain cannot be resolved.
func NewHeaderReader(root string) (*PackageReader, error) {
	if st, err := os.Stat(root); err != nil {
		return nil, err
	} else if !st.IsDir() {
		return nil, fmt.Errorf("repository %q is not a directory", root)
	}
	return &PackageReader{root: root, name: repositoryName(root)}, nil
}

func NewPackageReader(root string, repositories []portage.RepoEntry) (*PackageReader, error) {
	r, err := NewHeaderReader(root)
	if err != nil {
		return nil, err
	}
	tree := portage.RepoEntry{Name: r.name, Location: root, Masters: readRepositoryMasters(root)}
	dirs, err := portage.EclassLookupDirectories(selectTree(repositories, tree), tree.Name)
	if err != nil {
		return nil, err
	}
	r.banned, _ = readRepositoryEAPIPolicy(root)
	r.digests = metadata.NewEclassDigests(dirs...)
	return r, nil
}

// SourceVersion identifies a file even if its contents cannot establish
// visibility. Only a verified cache entry supplies package metadata.
type SourceVersion struct {
	Version    string
	Repository string
	EAPI       string
	Metadata   *metadata.PackageMetadata
}

func (r *PackageReader) Versions(cp string) ([]SourceVersion, error) {
	a, err := atom.ParsePackageAtom(cp)
	if err != nil || a.CP() != cp {
		return nil, fmt.Errorf("invalid package name %q", cp)
	}
	dir := filepath.Join(r.root, a.Category, a.Package)
	files, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var versions []SourceVersion
	for _, file := range files {
		pf, ok := strings.CutSuffix(file.Name(), ".ebuild")
		if !ok {
			continue
		}
		ver, ok := strings.CutPrefix(pf, a.Package+"-")
		if !ok {
			continue
		}
		if _, err := atom.ParseVersion(ver); err != nil {
			continue
		}
		path := filepath.Join(dir, file.Name())
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("expected regular ebuild %q", path)
		}
		source, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		level := ebuild.HeaderEAPI(string(source))
		if level == "" {
			level = "0"
		}
		v := SourceVersion{Version: ver, Repository: r.name, EAPI: level}
		// PMS 2.1 and 7.3.1. The first physical statement controls whether
		// it is even permissible to look at the cache for this version.
		if eapi.Known(level) && r.digests != nil {
			record := &metadata.PackageMetadata{Category: a.Category, Package: a.Package, Version: ver, Repository: r.name, RepositoryPath: r.root, EAPI: level, EAPIBanned: r.banned[level]}
			if r.digests.ReadMD5Cache(filepath.Join(r.root, "metadata/md5-cache", a.Category, pf), source, record) {
				v.Metadata = record
			}
		}
		versions = append(versions, v)
	}
	return versions, nil
}
