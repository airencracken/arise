// Package clean plans removal of regenerable downloads and package archives.
// Only positive evidence of an unused artifact permits removal.
package clean

import (
	"compress/bzip2"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/distfiles"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/resumemaint"
	"github.com/airencracken/arise/internal/vdb"
)

var declaresSources = regexp.MustCompile(`(?m)^[ \t]*(?:export[ \t]+)?SRC_URI\+?=.+$`)

type source struct {
	repo, dir string
	digests   *metadata.EclassDigests
}

type inventory struct {
	installed, available, installedCP map[string]bool
	sources                           map[string][]source
	// Only names with positive evidence for every reference may be dropped
	// in deep mode. A protected occurrence wins across all repositories.
	downloads map[string]bool
}

func inventoryFor(ctx context.Context, o Options, local map[string]bool, backup []resumemaint.PortageTask) (*inventory, error) {
	inv := &inventory{installed: map[string]bool{}, available: map[string]bool{}, installedCP: map[string]bool{}, downloads: map[string]bool{}, sources: map[string][]source{}}
	if len(o.Repositories) == 0 {
		return nil, fmt.Errorf("no repositories configured")
	}
	pkgs, issues, err := vdb.ScanWithIssues(ctx, o.VDB, false)
	if err != nil {
		return nil, err
	}
	if len(issues) > 0 {
		return nil, fmt.Errorf("incomplete installed inventory: %w", issues[0])
	}
	for _, p := range pkgs {
		inv.installed[p.CPV()] = true
		inv.installedCP[p.CP()] = true
		if local == nil {
			continue
		}
		path := filepath.Join(o.VDB, p.CPV(), "SRC_URI")
		raw, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		names, err := distfiles.AllSourceNames(string(raw))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		for _, name := range names {
			inv.downloads[name] = true
		}
	}
	for _, task := range backup {
		a, err := atom.Parse(task.CPV)
		if err != nil {
			return nil, err
		}
		inv.installed[task.CPV] = true
		inv.installedCP[a.CP()] = true
	}
	for _, repo := range o.Repositories {
		if err := inv.scanRepo(ctx, repo, o.Deep, local); err != nil {
			return nil, fmt.Errorf("repository %q: %w", repo, err)
		}
	}
	// A replacement ebuild (even at the same CPV) can name different
	// sources. Keep the filenames recorded at installation as well.
	if len(local) > 0 {
		if err := inv.keepSavedDownloads(ctx, o.VDB, pkgs); err != nil {
			return nil, err
		}
	}
	for _, task := range backup {
		if task.Type == "ebuild" && local != nil && !inv.available[task.CPV] {
			return nil, fmt.Errorf("missing ebuild %q from Portage backup queue", task.CPV)
		}
	}
	return inv, nil
}

func (inv *inventory) scanRepo(ctx context.Context, repo string, deep bool, local map[string]bool) error {
	cats, err := os.ReadDir(repo)
	if err != nil {
		return err
	}
	eclasses := metadata.NewEclassDigests(filepath.Join(repo, "eclass"))
	count := 0
	for _, cat := range cats {
		if err := ctx.Err(); err != nil {
			return err
		}
		switch cat.Name() {
		case "metadata", "profiles", "eclass", "licenses", "scripts", "distfiles", "packages":
			continue
		}
		if strings.HasPrefix(cat.Name(), ".") {
			continue
		}
		if cat.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("ambiguous category link %q", cat.Name())
		}
		if !cat.IsDir() {
			continue
		}
		dir := filepath.Join(repo, cat.Name())
		pkgs, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, p := range pkgs {
			if strings.HasPrefix(p.Name(), ".") {
				continue
			}
			if p.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("ambiguous package link %q", p.Name())
			}
			if !p.IsDir() {
				continue
			}
			cp := cat.Name() + "/" + p.Name()
			found, err := inv.scanPackage(repo, cp, deep, local, eclasses)
			if err != nil {
				return fmt.Errorf("%s: %w", cp, err)
			}
			count += found
		}
	}
	if count == 0 {
		return fmt.Errorf("no ebuilds found, refusing cleanup")
	}
	return nil
}

func (inv *inventory) scanPackage(repo, cp string, deep bool, local map[string]bool, eclasses *metadata.EclassDigests) (int, error) {
	dir := filepath.Join(repo, cp)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	var versions []string
	manifest := false
	for _, e := range entries {
		if e.Name() == "Manifest" {
			if !e.Type().IsRegular() {
				return 0, fmt.Errorf("expected regular Manifest")
			}
			manifest = true
			continue
		}
		pf, ok := strings.CutSuffix(e.Name(), ".ebuild")
		if !ok {
			continue
		}
		cpv := filepath.Dir(cp) + "/" + pf
		a, err := atom.Parse(cpv)
		if err != nil || a.Version == nil || a.CP() != cp {
			return 0, fmt.Errorf("invalid ebuild %q", e.Name())
		}
		versions = append(versions, cpv)
		inv.available[cpv] = true
		if deep {
			inv.sources[cpv] = append(inv.sources[cpv], source{repo, dir, eclasses})
		}
	}
	if len(versions) == 0 && !manifest {
		return 0, nil
	}
	// Thin repositories omit Manifest for packages without distfiles.
	// Fail closed if cached metadata or the source declares downloads.
	if local != nil && !manifest {
		for _, cpv := range versions {
			path := filepath.Join(repo, "metadata/md5-cache", cpv)
			raw, err := os.ReadFile(path)
			if os.IsNotExist(err) {
				path = filepath.Join(dir, filepath.Base(cpv)+".ebuild")
				raw, err = os.ReadFile(path)
			}
			if err != nil {
				return 0, err
			}
			if declaresSources.Match(raw) {
				return 0, fmt.Errorf("missing Manifest for %s", cpv)
			}
		}
	}
	var names []string
	if local != nil && manifest {
		f, err := os.Open(filepath.Join(dir, "Manifest"))
		if err != nil {
			return 0, err
		}
		records, err := distfiles.ParseManifest(f)
		f.Close()
		if err != nil {
			return 0, err
		}
		for name := range records {
			if local[name] {
				names = append(names, name)
			}
		}
	}
	keep := !deep || inv.installedCP[cp] || len(versions) == 0
	if deep && !keep && len(names) > 0 {
		known := map[string]bool{}
		for _, cpv := range versions {
			refs, ok := refetchableSources(source{repo, dir, eclasses}, cpv)
			if !ok {
				keep = true
				break
			}
			for _, ref := range refs {
				known[ref] = true
			}
		}
		for _, name := range names {
			if !known[name] {
				inv.downloads[name] = true
			}
		}
	}
	for _, name := range names {
		inv.downloads[name] = inv.downloads[name] || keep
	}
	return len(versions), nil
}

// Missing, stale or incomplete metadata cannot establish fetchability.
// Never source an ebuild to decide whether its downloads can be deleted.
func refetchableSources(src source, cpv string) ([]string, bool) {
	raw, err := os.ReadFile(filepath.Join(src.repo, "metadata/md5-cache", cpv))
	if err != nil {
		return nil, false
	}
	fields, err := metadata.ParseMD5Dict(string(raw))
	if err != nil || fields["EAPI"] == "" || fields["SLOT"] == "" || src.digests.Verify(fields) != nil {
		return nil, false
	}
	source, err := os.ReadFile(filepath.Join(src.dir, filepath.Base(cpv)+".ebuild"))
	if err != nil || fields["_md5_"] != metadata.SourceDigest(source) {
		return nil, false
	}
	for _, word := range strings.Fields(fields["RESTRICT"]) {
		if word == "fetch" {
			return nil, false
		}
	}
	names, err := distfiles.AllSourceNames(fields["SRC_URI"])
	return names, err == nil && len(names) > 0 && metadata.ValidateSourceExpressions(fields) == nil
}

func (inv *inventory) canRebuild(cpv string) bool {
	for _, src := range inv.sources[cpv] {
		if _, ok := refetchableSources(src, cpv); !ok {
			return false
		}
	}
	return len(inv.sources[cpv]) > 0
}

// Decompression is CPU intensive. Bound simultaneous environments and
// merge in VDB order so errors are deterministic and the map has one writer.
func (inv *inventory) keepSavedDownloads(ctx context.Context, root string, pkgs []vdb.Package) error {
	type result struct {
		names []string
		err   error
	}
	results := make([]result, len(pkgs))
	workers := min(len(pkgs), runtime.GOMAXPROCS(0), 6)
	var wg sync.WaitGroup
	for worker := range workers {
		wg.Go(func() {
			for i := worker; i < len(pkgs) && ctx.Err() == nil; i += workers {
				path := filepath.Join(root, pkgs[i].CPV(), "environment.bz2")
				names, err := savedDownloads(path)
				if err != nil {
					results[i].err = fmt.Errorf("%s: %w", path, err)
					return
				}
				results[i].names = names
			}
		})
	}
	wg.Wait()
	for _, r := range results {
		if r.err != nil {
			return r.err
		}
		for _, name := range r.names {
			inv.downloads[name] = true
		}
	}
	return ctx.Err()
}

// Portage often omits SRC_URI from the VDB. A and AA in the saved
// environment carry the actual filenames, including renamed downloads.
// Never source package code or evaluate shell expansions during cleanup.
var archiveList = regexp.MustCompile(`(?m)^(?:declare -[a-zA-Z-]+ |export )?AA?=([^\n]*)$`)

func savedDownloads(path string) ([]string, error) {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	const limit = 16 << 20
	data, err := io.ReadAll(io.LimitReader(bzip2.NewReader(f), limit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, fmt.Errorf("saved environment exceeds 16 MiB")
	}
	var names []string
	for _, match := range archiveList.FindAllSubmatch(data, -1) {
		value := strings.TrimSpace(string(match[1]))
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[0] == value[len(value)-1] {
			value = value[1 : len(value)-1]
		}
		if strings.ContainsAny(value, "$`\\\"'") {
			return nil, fmt.Errorf("cannot safely read saved archive names")
		}
		names = append(names, strings.Fields(value)...)
	}
	return names, nil
}
