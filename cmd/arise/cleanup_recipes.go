package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/planvalidate"
	"github.com/airencracken/arise/internal/vdb"
)

// An older VDB may have lost eclass dependencies without leaving a parse
// error. Only use a matching cache as a veto. Never source an ebuild or
// require an index, a successful update, or even a surviving recipe.
func guardCleanupRecipes(ctx context.Context, g *planvalidate.CleanupGraph, pkgs []vdb.Package) (int, error) {
	return visitCleanupRecipes(ctx, pkgs, func(p vdb.Package, m metadata.PackageMetadata) {
		g.GuardRecipe(p.CPV(), m.RDEPEND, m.PDEPEND, m.DEPEND, m.BDEPEND, m.IDEPEND)
	})
}

func visitCleanupRecipes(ctx context.Context, pkgs []vdb.Package, visit func(vdb.Package, metadata.PackageMetadata)) (int, error) {
	type cache struct {
		path    string
		digests *metadata.EclassDigests
	}
	repos := map[string]cache{}
	for _, dir := range maintainRepositoryRoots(*repoPath, *portageConfigRoot) {
		if dir == "" {
			continue
		}
		name, err := os.ReadFile(filepath.Join(dir, "profiles/repo_name"))
		if err == nil {
			repos[strings.TrimSpace(string(name))] = cache{dir, metadata.NewEclassDigests(filepath.Join(dir, "eclass"))}
		}
	}
	db, err := os.OpenRoot(*vdbDir)
	if err != nil {
		return 0, err
	}
	defer db.Close()
	matches := 0
	for _, p := range pkgs {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		repo, ok := repos[p.Repository]
		if !ok || p.Repository == "" {
			continue
		}
		name := p.CPV() + "/" + filepath.Base(p.CPV()) + ".ebuild"
		info, err := db.Lstat(name)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 4<<20 {
			continue
		}
		source, err := db.ReadFile(name)
		if err != nil {
			continue
		}
		m := metadata.PackageMetadata{EAPI: p.EAPI}
		if !repo.digests.ReadMD5Cache(filepath.Join(repo.path, "metadata/md5-cache", p.CPV()), source, &m) {
			continue
		}
		slot, subslot, _ := strings.Cut(m.SLOT, "/")
		if slot != p.Slot || subslot != p.Subslot {
			continue
		}
		matches++
		visit(p, m)
	}
	return matches, nil
}
