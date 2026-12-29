package clean

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/arise/internal/binpkg"
	"github.com/airencracken/arise/internal/oplock"
	"golang.org/x/sys/unix"
)

func (p *plan) distfiles(o Options, files []os.DirEntry, inv *inventory, before time.Time) error {
	for _, entry := range files {
		name := entry.Name()
		if strings.HasPrefix(name, "Packages.") || strings.HasSuffix(name, ".gpkg.tar") || strings.HasPrefix(name, ".") || !entry.Type().IsRegular() || strings.ContainsAny(name, "\n\r") {
			continue
		}
		protected, referenced := inv.downloads[name]
		if protected || referenced && !o.Deep {
			continue
		}
		// Leave unknown material, partial downloads, Git mirrors and lock files
		// alone. Manifests can also name downloads without archive suffixes.
		switch strings.ToLower(filepath.Ext(name)) {
		case ".gz", ".tgz", ".xz", ".txz", ".bz2", ".tbz2", ".zip", ".zst", ".lz", ".lzma", ".tar", ".7z", ".jar", ".crate", ".gem", ".rpm", ".deb", ".patch", ".diff", ".asc", ".sig", ".whl":
		default:
			if !referenced {
				continue
			}
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.ModTime().Before(before) {
			continue
		}
		reason := "absent from repository manifests"
		if referenced {
			reason = "uninstalled, fetchable source"
		}
		p.add(filepath.Join(o.Distdir, name), reason, info)
	}
	return nil
}

type archive struct {
	path, cpv string
	version   *atom.Version
	info      os.FileInfo
}

func (p *plan) packages(ctx context.Context, o Options, inv *inventory, before time.Time) error {
	if _, err := os.Lstat(o.Pkgdir); os.IsNotExist(err) {
		return nil
	}
	index, err := binpkg.ReadIndexSet(ctx, o.Pkgdir)
	if err != nil {
		return err
	}
	p.index = index
	groups := map[string][]archive{}
	err = filepath.WalkDir(o.Pkgdir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if path == o.Pkgdir {
			return nil
		}
		if strings.HasPrefix(entry.Name(), ".") {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(o.Pkgdir, path)
		if err != nil {
			return err
		}
		depth := strings.Count(rel, "/")
		if entry.IsDir() {
			if depth >= 2 {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() || depth < 1 || !binpkg.IsGPKG(path) && !slices.Contains([]string{".tbz2", ".txz", ".xpak"}, filepath.Ext(path)) {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Sys().(*syscall.Stat_t).Nlink != 1 {
			return nil
		}
		meta, err := binpkg.ReadInfoWithPolicy(ctx, path, binpkg.GPKGPolicy{})
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return nil
		} // Never infer the identity of an unreadable backup.
		a, err := atom.Parse(meta.CPV())
		if err != nil || a.Version == nil || !strings.HasPrefix(rel, meta.Category+"/") {
			return nil
		}
		if depth == 2 && !strings.HasPrefix(rel, a.CP()+"/") {
			return nil
		}
		if expected := index.CPV(rel); expected != "" && expected != meta.CPV() {
			return fmt.Errorf("Packages identity mismatch for %q", rel)
		}
		key := a.CP() + ":" + meta.Slot + "::" + meta.Repository + " " + meta.CHOST
		groups[key] = append(groups[key], archive{path, meta.CPV(), a.Version, info})
		return nil
	})
	if err != nil {
		return err
	}
	for _, group := range groups {
		slices.SortFunc(group, func(a, b archive) int {
			if c := b.version.Compare(a.version); c != 0 {
				return c
			}
			if c := b.info.ModTime().Compare(a.info.ModTime()); c != 0 {
				return c
			}
			return strings.Compare(a.path, b.path)
		})
		versions := 0
		for i, v := range group {
			if i == 0 || v.version.Compare(group[i-1].version) != 0 {
				versions++
			}
			if i < o.Keep || versions <= o.KeepVersions || !v.info.ModTime().Before(before) || inv.installed[v.cpv] {
				continue
			}
			if inv.available[v.cpv] && (!o.Deep || !inv.canRebuild(v.cpv)) {
				continue
			}
			reason := "version absent from repositories"
			if inv.available[v.cpv] {
				reason = "uninstalled package version"
			}
			p.add(v.path, reason, v.info)
		}
	}
	slices.SortFunc(p.items, func(a, b candidate) int { return strings.Compare(a.item.Path, b.item.Path) })
	return nil
}

func unchanged(a, b os.FileInfo) bool {
	return os.SameFile(a, b) && a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && a.Sys().(*syscall.Stat_t).Ctim == b.Sys().(*syscall.Stat_t).Ctim
}

func (p plan) remove(ctx context.Context, o Options, now time.Time) error {
	dir := o.Distdir
	if p.kind == "binpkgs" {
		dir = o.Pkgdir
	}
	if !filepath.IsAbs(dir) || filepath.Clean(dir) == "/" {
		return fmt.Errorf("unsafe archive directory %q", dir)
	}
	tree, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer tree.Close()
	parent, err := tree.Stat(".")
	if err != nil {
		return err
	}
	if parent.Mode().Perm()&0002 != 0 {
		return fmt.Errorf("world-writable directory %q", dir)
	}
	if p.kind == "binpkgs" {
		// Arise builders and Portage use different lock namespaces.
		publisher, err := tree.OpenFile(".arise-packages.lock", os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0600)
		if err != nil {
			return err
		}
		defer publisher.Close()
		if err := unix.Flock(int(publisher.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
			return fmt.Errorf("package publication in progress: %w", err)
		}
		lock, err := oplock.TryAcquirePath(filepath.Join(dir, "Packages"))
		if err != nil {
			return err
		}
		defer lock.Release()
	}
	check := func(c candidate) (string, error) {
		name, err := filepath.Rel(dir, c.item.Path)
		if err != nil {
			return "", err
		}
		info, err := tree.Lstat(name)
		if err != nil {
			return "", err
		}
		if !unchanged(c.info, info) || info.Sys().(*syscall.Stat_t).Dev != parent.Sys().(*syscall.Stat_t).Dev {
			return "", fmt.Errorf("archive changed: %q", name)
		}
		return name, ctx.Err()
	}
	var paths []string
	for _, c := range p.items {
		path, err := check(c)
		if err != nil {
			return err
		}
		if p.kind == "binpkgs" {
			paths = append(paths, path)
		}
	}
	if p.kind == "binpkgs" {
		if err := p.index.Remove(ctx, tree, paths, now); err != nil {
			return err
		}
	}
	for _, c := range p.items {
		if err := func() error {
			if p.kind == "distfiles" {
				name := filepath.Base(c.item.Path)
				// Share the fetcher's flock and the Portage sibling record lock.
				lock, err := tree.OpenFile("."+name+".arise.lock", os.O_CREATE|os.O_RDWR|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0644)
				if err != nil {
					return err
				}
				defer lock.Close()
				if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
					return fmt.Errorf("active fetch %q: %w", name, err)
				}
				guard, err := oplock.TryAcquirePath(c.item.Path)
				if err != nil {
					return err
				}
				defer guard.Release()
			}
			name, err := check(c)
			if err != nil {
				return err
			}
			return tree.Remove(name)
		}(); err != nil {
			return err
		}
	}
	return nil
}
