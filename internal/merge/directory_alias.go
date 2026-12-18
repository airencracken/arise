package merge

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// Map image paths traversing existing directory symlinks to paths under ROOT.
// The image walk visits each parent before its children. Never dereference
// the last component for incoming regular files or symlinks.
type directoryAliases map[string]string

func (a directoryAliases) target(rel string) string {
	if resolved, ok := a[rel]; ok {
		return resolved
	}
	return rel
}

// An existing directory link belongs to the system layout. Neither the
// link nor its pre-existing target should be removed on unmerge. Children
// that merely inherited the parent's redirection still belong to the image.
func (a directoryAliases) linkTargets() map[string]bool {
	if len(a) == 0 {
		return nil
	}
	targets := make(map[string]bool)
	for rel, target := range a {
		if target != filepath.Join(a.target(filepath.Dir(rel)), filepath.Base(rel)) {
			targets[target] = true
		}
	}
	return targets
}

func (a directoryAliases) inspect(root, rel string, directory bool) error {
	target := rel
	if len(a) != 0 {
		if parent, ok := a[filepath.Dir(rel)]; ok {
			target = filepath.Join(parent, filepath.Base(rel))
			a[rel] = target
		}
	}
	if !directory {
		return nil
	}
	path := filepath.Join(root, target)
	info, err := os.Lstat(path)
	if os.IsNotExist(err) || errors.Is(err, syscall.ENOTDIR) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return nil
	}
	resolved, err := resolveDirectoryLink(root, path)
	if err != nil {
		return err
	}
	a[rel] = resolved
	return nil
}

func resolveDirectoryLink(root, path string) (string, error) {
	// A mounted installation must never traverse an absolute link into
	// the host, even if a later component leads back into the installation.
	if filepath.Clean(root) != "/" {
		r, err := os.OpenRoot(root)
		if err != nil {
			return "", err
		}
		defer r.Close()
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return "", err
		}
		if _, err := r.Stat(rel); err != nil {
			return "", fmt.Errorf("unsafe directory link %s: %w", path, err)
		}
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(root, resolved)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("unsafe directory link %s -> %s", path, resolved)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("directory link %s does not point to a directory", path)
	}
	return rel, nil
}

func (a directoryAliases) protected(rel string, protect, mask []string) bool {
	return protectedPath(rel, protect, mask) || a[rel] != "" && protectedPath(a[rel], protect, mask)
}

// Two source directories can contribute different files to one real
// directory. Coalesce that directory for ownership checks only.
func (a directoryAliases) collisionPaths(paths []string, imageDirs map[string]bool) ([]string, error) {
	if len(a) == 0 {
		return paths, nil
	}
	files := make(map[string]bool)
	dirs := make(map[string]bool)
	result := paths[:0]
	for _, path := range paths {
		rel := path[1:]
		target := filepath.Join("/", a.target(rel))
		if imageDirs[rel] {
			if dirs[target] {
				continue
			}
			dirs[target] = true
		} else {
			if files[target] {
				return nil, fmt.Errorf("multiple image paths would install %s", target)
			}
			files[target] = true
		}
		result = append(result, target)
	}
	// A second image path must not turn an alias destination or one of
	// its ancestors into a symlink during the mutation pass.
	for dir := range dirs {
		for parent := dir; parent != "/"; parent = filepath.Dir(parent) {
			if files[parent] {
				return nil, fmt.Errorf("file conflicts with directory alias at %s", parent)
			}
		}
	}
	return result, nil
}

// Older CONTENTS can name the same object under another spelling, e.g.
// /lib/foo while the image installs /usr/lib/foo. Resolve the parent only,
// once per candidate directory. A final symlink owns its link, not its target.
func ownershipFilter(root string, paths []string) func(string) string {
	names := make(map[string]bool)
	targets := make(map[string]bool, len(paths))
	for _, path := range paths {
		names[filepath.Base(path)] = true
		targets[path] = true
	}
	parents := make(map[string]string)
	return func(path string) string {
		parent, name := filepath.Split(path)
		if !names[name] {
			return ""
		}
		if targets[path] {
			return path
		}
		if root == "" {
			return ""
		}
		resolved, ok := parents[parent]
		if !ok {
			resolved, _ = canonicalLiveOwnershipPath(root, parent)
			parents[parent] = resolved
		}
		if resolved == "" || resolved == filepath.Clean(parent) {
			return ""
		}
		if target := filepath.Join(resolved, name); targets[target] {
			return target
		}
		return ""
	}
}

func protectedLivePath(root, relative string, protect, mask []string) bool {
	if protectedPath(relative, protect, mask) {
		return true
	}
	if len(protect) == 0 {
		return false
	}
	parent, err := canonicalLiveOwnershipPath(root, filepath.Join("/", filepath.Dir(relative)))
	return err == nil && protectedPath(filepath.Join(parent, filepath.Base(relative)), protect, mask)
}

// A package may have contributed to both lib/ and usr/lib/. Removing the
// empty real directory would leave the pre-existing lib link dangling.
func retainLinkedDirectories(root string, entries []contentsEntry, retained map[string]bool) {
	for _, entry := range entries {
		if entry.Type != "dir" {
			continue
		}
		_, target, err := replacementPath(root, entry.Path)
		if err != nil {
			continue
		}
		info, err := os.Lstat(target)
		if err != nil || info.Mode()&os.ModeSymlink == 0 {
			continue
		}
		if rel, err := resolveDirectoryLink(root, target); err == nil {
			retained[filepath.Join("/", rel)] = true
		}
	}
}
