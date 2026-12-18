package binpkg

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/contents"
)

// Older records can describe a directory that is now a system layout
// link. Archive the physical payload without adopting the link or changing
// the VDB evidence. Process top-level aliases before nested ones.
func mapLayoutDirectories(root string, entries []contentEntry) ([]contentEntry, error) {
	changed := false
	original := make(map[string]bool)
	for _, e := range entries {
		if e.Type == "dir" {
			if original[e.Path] {
				return nil, fmt.Errorf("binpkg: duplicate installed path %q", e.Path)
			}
			original[e.Path] = true
		}
	}
	for _, alias := range contents.LayoutDirectories() {
		if !original[alias] {
			continue
		}
		link := filepath.Join(root, alias)
		if err := rejectSymlinkParents(root, link); err != nil {
			return nil, err
		}
		info, err := os.Lstat(link)
		if os.IsNotExist(err) || err == nil && info.IsDir() {
			continue
		}
		if err != nil {
			return nil, err
		}
		tree, err := os.OpenRoot(root)
		if err != nil {
			return nil, err
		}
		physical, err := contents.LayoutLink(tree, alias)
		tree.Close()
		if err != nil {
			return nil, fmt.Errorf("binpkg: installed path %s changed type: %w", alias, err)
		}
		for i, e := range entries {
			if e.Path == alias || strings.HasPrefix(e.Path, alias+"/") {
				if filepath.Clean(e.Path) != e.Path || e.Path == alias && e.Type != "dir" {
					return nil, fmt.Errorf("binpkg: ambiguous layout path %q", e.Path)
				}
				entries[i].Path = physical + strings.TrimPrefix(e.Path, alias)
			}
		}
		changed = true
		if alias == "/lib" {
			delete(original, "/lib/systemd")
		}
	}
	if !changed {
		return entries, nil
	}
	// Only directories can share a destination. The caller still rejects
	// duplicate payload paths and file/directory conflicts.
	clear(original)
	out := entries[:0]
	for _, e := range entries {
		if e.Type == "dir" {
			if original[e.Path] {
				continue
			}
			original[e.Path] = true
		}
		out = append(out, e)
	}
	return out, nil
}
