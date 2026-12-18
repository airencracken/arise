package merge

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/airencracken/arise/internal/journal"
)

// removeRecordedPath removes only the object recorded at installation time.
// Modified payloads and objects that changed type belong to the user now.
// This rule applies to uninstall and to obsolete files during replacement.
func removeRecordedPath(operation *journal.Journal, path string, entry contentsEntry) error {
	_, err := removeRecordedObject(operation, path, entry)
	return err
}

func removeRecordedObject(operation *journal.Journal, path string, entry contentsEntry) (bool, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	matches, err := recordedObjectMatches(path, entry, info)
	if err != nil || !matches {
		return false, err
	}
	if info.IsDir() && !isEmptyDir(path) {
		return false, nil
	}
	if err := operation.Capture(path); err != nil {
		return false, err
	}
	if err := os.Remove(path); os.IsNotExist(err) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return true, nil
}

func recordedObjectMatches(path string, entry contentsEntry, info os.FileInfo) (bool, error) {
	switch entry.Type {
	case "dir":
		return info.IsDir(), nil
	case "obj":
		if !info.Mode().IsRegular() || info.ModTime().Unix() != entry.Mtime {
			return false, nil
		}
		digest, err := md5File(path)
		return strings.EqualFold(digest, entry.MD5), err
	case "sym":
		if info.Mode()&os.ModeSymlink == 0 || info.ModTime().Unix() != entry.Mtime {
			return false, nil
		}
		target, err := os.Readlink(path)
		return target == entry.LinkTarget, err
	default:
		// Named pipes and device nodes can retain runtime state; leave them alone.
		return false, nil
	}
}

func recordedPaths(entries []contentsEntry) []string {
	paths := make([]string, len(entries))
	for i, e := range entries {
		paths[i] = e.Path
	}
	return paths
}

// Cache the resolved directory once per scan. The last component always
// identifies the object itself, even for a symlink to another package's file.
func liveEntryKeys(root string) func(string) string {
	parents := make(map[string]string)
	return func(path string) string {
		dir, name := filepath.Split(path)
		parent, ok := parents[dir]
		if !ok {
			resolved, err := canonicalLiveOwnershipPath(root, dir)
			if err != nil {
				resolved = dir
			}
			parent = resolved
			parents[dir] = parent
		}
		return filepath.Join(parent, name)
	}
}

// Unlike install collisions, removal must account for other owners of
// directories as well. Keep only matches for the outgoing inventory.
func ownershipExcluding(root, vdbRoot string, paths []string, excluded ...string) (map[string]bool, error) {
	exclude := make(map[string]bool, len(excluded))
	for _, pkg := range excluded {
		exclude[filepath.Clean(pkg)] = true
	}
	key := liveEntryKeys(root)
	names := make(map[string]bool)
	targets := make(map[string]bool, len(paths))
	for _, path := range paths {
		names[filepath.Base(path)] = true
		targets[key(path)] = true
	}
	owned := make(map[string]bool)
	err := walkVDBOwners(vdbRoot, func(pkg string, e contentsEntry) {
		if exclude[pkg] || !names[filepath.Base(e.Path)] {
			return
		}
		if target := key(e.Path); targets[target] {
			owned[target] = true
		}
	})
	if err != nil {
		return nil, err
	}
	for _, path := range paths {
		if owned[key(path)] {
			canonical, _, err := replacementPath(root, path)
			if err != nil {
				return nil, err
			}
			owned[canonical] = true
		}
	}
	return owned, nil
}

// Match the VDB reader's handling of damaged metadata. A FIFO must not
// block a transaction, and a symlink must not supply a different inventory.
func readInstalledFile(path string) ([]byte, error) {
	f, info, err := openRegular(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var data bytes.Buffer
	// Leave space for the EOF probe. Only cap the initial allocation.
	data.Grow(int(min(info.Size(), 1<<20)) + bytes.MinRead)
	if _, err := data.ReadFrom(f); err != nil {
		return nil, err
	}
	return data.Bytes(), nil
}

// Open before inspecting the type so a changed final component cannot
// redirect reads or block the transaction on a FIFO.
func openRegular(path string) (*os.File, os.FileInfo, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = fmt.Errorf("merge: expected regular file %q", path)
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, info, nil
}
