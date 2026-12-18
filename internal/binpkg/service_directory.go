package binpkg

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// On split-usr systems systemd-utils can replace /lib/systemd with a
// compatibility link while older packages still record it as a directory.
// Archive those packages at the physical paths. Only the package recording
// a symlink owns the link itself. Keep the original VDB bytes as evidence.
func mapServiceDirectory(root string, entries []contentEntry) error {
	const alias = "/lib/systemd"
	const physical = "/usr/lib/systemd"
	for _, entry := range entries {
		if entry.Type != "dir" || entry.Path != alias {
			continue
		}
		link := filepath.Join(root, alias)
		if err := rejectSymlinkParents(root, link); err != nil {
			return err
		}
		info, err := os.Lstat(link)
		if os.IsNotExist(err) || err == nil && info.IsDir() {
			return nil
		}
		if err != nil {
			return err
		}
		target, err := os.Readlink(link)
		if err != nil || target != "../usr/lib/systemd" {
			return fmt.Errorf("binpkg: installed path %s changed type: expected a directory or the split-usr compatibility link", alias)
		}
		// Never follow an arbitrary link in a mounted root. Require the exact
		// relative target and the same real-parent checks as ordinary payloads.
		dir := filepath.Join(root, physical)
		if err := rejectSymlinkParents(root, dir); err != nil {
			return err
		}
		info, err = os.Lstat(dir)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("binpkg: expected directory at %s", dir)
		}
		for i, e := range entries {
			if e.Path == alias || strings.HasPrefix(e.Path, alias+"/") {
				if filepath.Clean(e.Path) != e.Path || e.Path == alias && e.Type != "dir" {
					return fmt.Errorf("binpkg: ambiguous service path %q", e.Path)
				}
				entries[i].Path = physical + strings.TrimPrefix(e.Path, alias)
			}
		}
		return nil
	}
	return nil
}
