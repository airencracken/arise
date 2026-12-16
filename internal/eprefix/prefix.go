// Package eprefix validates the installation offset shared by phase workers,
// binary package selection and merge operations.
package eprefix

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Normalize accepts the two spellings of a native installation. Reject
// traversal before cleaning so that an invalid target cannot collapse to /.
func Normalize(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	if !filepath.IsAbs(path) || strings.ContainsAny(path, "\x00\r\n") || strings.Contains(path+"/", "/../") {
		return "", fmt.Errorf("EPREFIX must be an absolute path without parent components, got %q", path)
	}
	return strings.TrimSuffix(filepath.Clean(path), "/"), nil
}

// Check only the ancestors of ED. No sibling outside that tree can be part of
// a Prefix package. A symlink in that chain cannot designate the image root.
func CheckImage(image, prefix string) error {
	prefix, err := Normalize(prefix)
	if err != nil || prefix == "" {
		return err
	}
	for _, component := range strings.Split(strings.TrimPrefix(prefix, "/"), "/") {
		entries, err := os.ReadDir(image)
		if err != nil {
			return err
		}
		if len(entries) == 0 {
			return nil
		}
		if len(entries) != 1 || entries[0].Name() != component || !entries[0].IsDir() {
			return fmt.Errorf("staged image contains files outside EPREFIX %q or a non-directory prefix", prefix)
		}
		image = filepath.Join(image, component)
	}
	return nil
}

// Matches compares archive or installed metadata against a normalized target.
// Never clean metadata into a different path or relocate a binary.
func Matches(recorded, target string) bool {
	return recorded == target || recorded == "/" && target == ""
}

// CheckDirectories refuses existing redirects before creating state or locks.
// The caller supplies paths relative to root.
func CheckDirectories(root string, paths ...string) error {
	for _, path := range paths {
		if !filepath.IsLocal(path) {
			return fmt.Errorf("unsafe EPREFIX directory %q", path)
		}
		dir := root
		for _, part := range strings.Split(filepath.Clean(path), "/") {
			dir = filepath.Join(dir, part)
			info, err := os.Lstat(dir)
			if os.IsNotExist(err) {
				break
			}
			if err != nil {
				return err
			}
			if !info.IsDir() {
				return fmt.Errorf("EPREFIX component %q must be a directory", dir)
			}
		}
	}
	return nil
}

func CheckDatabase(root, prefix, vdb string) error {
	if prefix == "" {
		return nil
	}
	if !filepath.IsAbs(root) || filepath.Clean(vdb) != filepath.Join(root, prefix, "var/db/pkg") {
		return fmt.Errorf("EPREFIX requires the VDB under ROOT plus EPREFIX")
	}
	if filepath.Clean(root) != "/" {
		if err := CheckDirectories("/", strings.TrimPrefix(filepath.Clean(root), "/")); err != nil {
			return err
		}
	}
	return CheckDirectories(root, filepath.Join(strings.TrimPrefix(prefix, "/"), "var/db/pkg"))
}

// CheckRecord runs before a replacement can use the predecessor's saved code.
func CheckRecord(root, prefix, path string) error {
	target, err := Normalize(prefix)
	if err != nil || target == "" {
		return err
	}
	rel, err := filepath.Rel(filepath.Join(root, target, "var/db/pkg"), path)
	if err != nil || !filepath.IsLocal(rel) || strings.Count(rel, "/") != 1 {
		return fmt.Errorf("record %q outside EPREFIX database", path)
	}
	dir, err := filepath.Rel(root, path)
	if err != nil {
		return err
	}
	if err := CheckDirectories(root, dir); err != nil {
		return err
	}
	name := filepath.Join(path, "EPREFIX")
	info, err := os.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("expected a regular EPREFIX file in %q", path)
	}
	data, err := os.ReadFile(name)
	if err != nil {
		return err
	}
	if !Matches(strings.TrimSuffix(string(data), "\n"), target) {
		return fmt.Errorf("installed EPREFIX in %q does not match %q", path, target)
	}
	return nil
}
