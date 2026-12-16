package portage

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/airencracken/gentooling"
)

// A dangling policy link must not silently remove masks or reset an EAPI.
func configInputStat(path string) (os.FileInfo, error) {
	return configInputStatIn(gentooling.RepositoryFiles{}, path)
}

func configInputStatIn(files gentooling.RepositoryFiles, path string) (os.FileInfo, error) {
	fi, err := files.Lstat(path)
	if err != nil || fi.Mode()&os.ModeSymlink == 0 {
		return fi, err
	}
	target, err := files.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("resolve configuration link %q: %w", path, err)
	}
	return target, nil
}

// PMS 4.4 and 5.2.5 use filename order, ignoring hidden entries and
// subdirectories. Preserve the logical name of each source for reports.
func configInputFiles(path string) (files []string, directory bool, err error) {
	info, err := configInputStat(path)
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if info.Mode().IsRegular() {
		return []string{path}, false, nil
	}
	if !info.IsDir() {
		return nil, false, fmt.Errorf("invalid configuration file %q", path)
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, false, err
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		file := filepath.Join(path, entry.Name())
		mode := entry.Type()
		if mode&os.ModeSymlink != 0 {
			target, err := os.Stat(file)
			if err != nil {
				return nil, false, err
			}
			mode = target.Mode()
		}
		if mode.IsDir() {
			continue
		}
		if !mode.IsRegular() {
			return nil, false, fmt.Errorf("invalid configuration file %q", file)
		}
		files = append(files, file)
	}
	return files, true, nil
}
