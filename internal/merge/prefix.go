package merge

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/airencracken/arise/internal/configprotect"
	"github.com/airencracken/arise/internal/eprefix"
)

// CONTENTS uses ROOT-relative names including EPREFIX. Portage's mutable
// state and its CONFIG_PROTECT rules, on the other hand, start at EROOT.
func (cfg MergeConfig) effectiveRoot() string {
	if cfg.EPrefix == "" {
		return cfg.RootDir
	}
	return filepath.Join(cfg.RootDir, cfg.EPrefix)
}

func (cfg *MergeConfig) preparePrefix(image string) error {
	prefix, err := eprefix.Normalize(cfg.EPrefix)
	if err != nil {
		return err
	}
	cfg.EPrefix = prefix
	if prefix == "" {
		return nil
	}
	if err := eprefix.CheckDatabase(cfg.RootDir, prefix, cfg.VdbDir); err != nil {
		return err
	}
	if !eprefix.Matches(cfg.VDBMetadata["EPREFIX"], prefix) {
		return fmt.Errorf("merge: EPREFIX metadata does not match %q", prefix)
	}
	if err := eprefix.CheckImage(image, prefix); err != nil {
		return err
	}
	cfg.ConfigProtect = configprotect.PrefixPaths(cfg.ConfigProtect)
	offset := func(paths []string) []string {
		result := make([]string, 0, len(paths))
		for _, path := range paths {
			path = strings.TrimSpace(path)
			if path == "" {
				continue
			}
			result = append(result, filepath.Join(prefix, filepath.Join("/", path)))
		}
		return result
	}
	cfg.ConfigProtect = offset(cfg.ConfigProtect)
	cfg.ConfigProtectMask = offset(cfg.ConfigProtectMask)
	return nil
}

// ED's ancestors are staging scaffolding. They must never change ownership
// or mode of a shared parent like /opt, or appear in this package's CONTENTS.
func (cfg MergeConfig) prefixParent(rel string) bool {
	return cfg.EPrefix != "" && (cfg.EPrefix == "/"+rel || strings.HasPrefix(cfg.EPrefix, "/"+rel+"/"))
}

func (cfg MergeConfig) checkPrefixTargets(aliases directoryAliases) error {
	if cfg.EPrefix == "" {
		return nil
	}
	for rel, target := range aliases {
		if !strings.HasPrefix("/"+target, cfg.EPrefix+"/") {
			return fmt.Errorf("merge: directory alias %q leads outside EPREFIX %q", rel, cfg.EPrefix)
		}
	}
	if err := eprefix.CheckDirectories(cfg.RootDir, strings.TrimPrefix(cfg.EPrefix, "/")+"/var/db/pkg/"+cfg.Category); err != nil {
		return err
	}
	for _, path := range []string{cfg.vdbPath(), cfg.ReplacedVDBPath} {
		if path == "" {
			continue
		}
		if _, err := os.Lstat(path); os.IsNotExist(err) {
			continue
		}
		if err := eprefix.CheckRecord(cfg.RootDir, cfg.EPrefix, path); err != nil {
			return err
		}
	}
	return nil
}

func (cfg MergeConfig) checkStateFile(path string) error {
	if cfg.EPrefix == "" {
		return nil
	}
	if err := eprefix.CheckDirectories(cfg.effectiveRoot(), filepath.Dir(path)); err != nil {
		return err
	}
	info, err := os.Lstat(filepath.Join(cfg.effectiveRoot(), path))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || !ok || stat.Nlink != 1 {
		return fmt.Errorf("merge: expected regular EPREFIX state file %q", path)
	}
	return nil
}

// Treat old CONTENTS and registry paths as untrusted. Check the parent of
// each object, leaving the final symlink itself available for removal.
func (cfg MergeConfig) checkRecordedPath(path string) error {
	if cfg.EPrefix == "" {
		return nil
	}
	canonical, _, err := replacementPath(cfg.RootDir, path)
	if err != nil || !strings.HasPrefix(canonical, cfg.EPrefix+"/") {
		return fmt.Errorf("merge: recorded path %q outside EPREFIX %q", path, cfg.EPrefix)
	}
	parent := filepath.Dir(strings.TrimPrefix(canonical, cfg.EPrefix+"/"))
	return eprefix.CheckDirectories(cfg.effectiveRoot(), parent)
}

// CheckPrefixRemoval checks the installed record and its payload before
// preview and recovery capture. Unmerge checks them again under lock.
func CheckPrefixRemoval(root, prefix, path string) error {
	if err := eprefix.CheckRecord(root, prefix, path); err != nil {
		return err
	}
	scope := MergeConfig{RootDir: root, EPrefix: prefix}
	_, err := scope.removalEntries(path)
	return err
}

func (scope MergeConfig) removalEntries(pkgPath string) ([]contentsEntry, error) {
	contentsPath := filepath.Join(pkgPath, "CONTENTS")
	data, err := readInstalledFile(contentsPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("unmerge: no file list found for package at %s — it may already be removed", pkgPath)
		}
		return nil, fmt.Errorf("unmerge: could not read the file list for removal: %w", err)
	}

	entries, err := parseContents(string(data))
	if err != nil {
		return nil, fmt.Errorf("unmerge: could not parse the file list for removal: %w", err)
	}
	for _, entry := range entries {
		if err := scope.checkRecordedPath(entry.Path); err != nil {
			return nil, err
		}
	}
	return entries, nil
}
