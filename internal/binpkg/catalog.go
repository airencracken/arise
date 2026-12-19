package binpkg

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/airencracken/arise/internal/atom"
)

// NewLocalLookup shares archive reads across branches of one plan. The
// returned candidates are read-only. Start a fresh lookup for each plan and
// revalidate the selected archive before installation.
func NewLocalLookup(ctx context.Context, root string) func(string) ([]*BinPkgInfo, error) {
	return NewLocalLookupWithPolicy(ctx, root, SignaturePolicy(false, ""))
}

// NewLocalLookupWithPolicy uses the same lazy catalog for signature-aware
// previews. Never follow a package symlink outside the selected cache.
func NewLocalLookupWithPolicy(ctx context.Context, root string, policy GPKGPolicy) func(string) ([]*BinPkgInfo, error) {
	return newLocalLookup(ctx, root, policy, nil)
}

// NewLocalLookupForPlan leaves paths claimed by a binhost to remote selection.
// An older build at that path may have identical metadata but a different image.
func NewLocalLookupForPlan(ctx context.Context, root string, remote []*BinPkgInfo) func(string) ([]*BinPkgInfo, error) {
	advertised := make(map[string]bool, len(remote))
	for _, info := range remote {
		if info != nil {
			advertised[info.Path] = true
		}
	}
	return newLocalLookup(ctx, root, SignaturePolicy(false, ""), advertised)
}

func newLocalLookup(ctx context.Context, root string, policy GPKGPolicy, advertised map[string]bool) func(string) ([]*BinPkgInfo, error) {
	type bucket func() ([]*BinPkgInfo, error)
	index := sync.OnceValues(func() (map[string]bucket, error) {
		paths := make(map[string][]string)
		err := walkPackageFiles(ctx, root, func(path string) {
			if advertised[path] {
				return
			}
			cp := archiveGroup(root, path)
			paths[cp] = append(paths[cp], path)
		})
		if err != nil {
			return nil, err
		}
		groups := make(map[string]bucket, len(paths))
		for cp, files := range paths {
			groups[cp] = sync.OnceValues(func() ([]*BinPkgInfo, error) {
				var infos []*BinPkgInfo
				for _, path := range files {
					if err := ctx.Err(); err != nil {
						return nil, err
					}
					st, err := os.Lstat(path)
					if err != nil || !st.Mode().IsRegular() {
						continue
					}
					info, err := ReadInfoWithPolicy(ctx, path, policy)
					if err == nil {
						infos = append(infos, info)
					}
				}
				return infos, ctx.Err()
			})
		}
		return groups, nil
	})
	return func(cp string) ([]*BinPkgInfo, error) {
		groups, err := index()
		if err != nil {
			return nil, err
		}
		var matches []*BinPkgInfo
		for _, key := range []string{cp, ""} {
			if load := groups[key]; load != nil {
				infos, err := load()
				if err != nil {
					return nil, err
				}
				for _, pkg := range infos {
					if pkg.CP() == cp {
						matches = append(matches, pkg)
					}
				}
			}
		}
		return matches, ctx.Err()
	}
}

// Multi-instance archives live in category/package/package-version-buildID.
// Flat XPAKs use category/package-version. Custom layouts share a fallback
// bucket. Archive metadata determines package identity and compatibility.
func archiveGroup(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return ""
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) == 2 {
		switch ext := filepath.Ext(rel); ext {
		case ".tbz2", ".txz":
			if pkg, err := atom.Parse(strings.TrimSuffix(filepath.ToSlash(rel), ext)); err == nil && pkg.Version != nil {
				return pkg.CP()
			}
		}
		return ""
	}
	if len(parts) != 3 {
		return ""
	}
	name := strings.TrimSuffix(parts[2], ".gpkg.tar")
	name = strings.TrimSuffix(name, filepath.Ext(parts[2]))
	version, ok := strings.CutPrefix(name, parts[1]+"-")
	if !ok {
		return ""
	}
	if i := strings.LastIndexByte(version, '-'); i > 0 {
		if _, err := strconv.ParseUint(version[i+1:], 10, 64); err == nil {
			version = version[:i]
		}
	}
	if _, err := atom.ParseVersion(version); err != nil {
		return ""
	}
	return parts[0] + "/" + parts[1]
}

// RescueInventory skips unusable archives, but always reports the number
// rejected. A source-free repair must not silently read outside PKGDIR.
func RescueInventory(ctx context.Context, root string, policy GPKGPolicy) ([]*BinPkgInfo, int, error) {
	var items []*BinPkgInfo
	skipped := 0
	err := walkPackageFiles(ctx, root, func(path string) {
		st, err := os.Lstat(path)
		if err != nil || !st.Mode().IsRegular() {
			skipped++
			return
		}
		info, err := ReadInfoWithPolicy(ctx, path, policy)
		if err != nil {
			skipped++
			return
		}
		items = append(items, info)
	})
	return items, skipped, err
}
