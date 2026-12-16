// Package configprotect evaluates Portage CONFIG_PROTECT path policy without
// importing Portage or mutating protected files.
package configprotect

import (
	"fmt"
	"path/filepath"
	"strings"
)

// Protected reports whether an absolute path beneath root is protected after
// applying CONFIG_PROTECT_MASK.
func Protected(root, path string, protect, mask []string) (bool, error) {
	root = filepath.Clean(root)
	path = filepath.Clean(path)
	if !filepath.IsAbs(path) {
		return false, fmt.Errorf("config protect: path must be absolute: %q", path)
	}
	relative, err := filepath.Rel(root, path)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return false, fmt.Errorf("config protect: path %q is outside root %q", path, root)
	}
	return Matches(relative, protect, mask), nil
}

// Matches applies PMS 13.3.3 to a path relative to the installation root.
// Path boundaries matter, and "/" covers the whole installation.
func Matches(relative string, protect, mask []string) bool {
	if len(protect) == 0 {
		return false
	}
	canonical := filepath.Join(string(filepath.Separator), relative)
	matches := func(entries []string) bool {
		for _, entry := range entries {
			entry = strings.TrimSpace(entry)
			if entry == "" {
				continue
			}
			entry = filepath.Join(string(filepath.Separator), entry)
			if entry == string(filepath.Separator) || canonical == entry || strings.HasPrefix(canonical, entry+string(filepath.Separator)) {
				return true
			}
		}
		return false
	}
	return matches(protect) && !matches(mask)
}

// Paths keeps an explicit empty policy (including a resolved "-*" reset)
// distinct from an absent setting. Only the latter takes Prefix defaults.
func Paths(conf map[string]string) []string {
	raw, set := conf["CONFIG_PROTECT"]
	if !set {
		return nil
	}
	if paths := strings.Fields(raw); len(paths) != 0 {
		return paths
	}
	return []string{}
}

// PrefixPaths supplies Prefix's default protection when no policy was set.
// Entries remain relative to EROOT until the installer offsets them for ROOT.
func PrefixPaths(protect []string) []string {
	if protect == nil {
		return []string{"/etc"}
	}
	return protect
}
