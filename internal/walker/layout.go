package walker

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/atom"
)

// PMS 4.4. An overlay may supply additional categories. An absent category
// list is different from an explicitly empty one.
func repositoryCategories(dirs []string) (map[string]bool, error) {
	var categories map[string]bool
	for _, dir := range dirs {
		path := filepath.Join(dir, "profiles", "categories")
		info, err := os.Stat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("invalid categories file %q", path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		if categories == nil {
			categories = make(map[string]bool)
		}
		for raw := range strings.SplitSeq(string(data), "\n") {
			name := strings.TrimSpace(raw)
			if name == "" || strings.HasPrefix(name, "#") {
				continue
			}
			if !atom.ValidCategoryName(name) {
				return nil, fmt.Errorf("invalid category %q in %s", name, path)
			}
			categories[name] = true
		}
	}
	return categories, nil
}

type sourceFile struct {
	path, category, pn, version string
}

// PMS 4.1–3. Read exactly three levels, following links at each level.
// A recursive walk either misses linked directories or has to detect
// cycles and avoid unrelated trees such as files/ inside a package.
func walkSources(ctx context.Context, repo string, dirs []string, visit func(sourceFile) error) error {
	categories, err := repositoryCategories(dirs)
	if err != nil {
		return err
	}
	return visitDirectories(ctx, repo, func(name string) bool {
		if categories != nil {
			return categories[name]
		}
		switch name {
		case "profiles", "licenses", "metadata", "eclass", "scripts":
			return false
		}
		return atom.ValidCategoryName(name)
	}, func(category string) error {
		dir := filepath.Join(repo, category)
		return visitDirectories(ctx, dir, func(name string) bool {
			_, version, err := atom.SplitPF(name)
			return err == nil && version == ""
		}, func(pn string) error {
			return visitRecipes(ctx, dir, category, pn, visit)
		})
	})
}

func visitDirectories(ctx context.Context, dir string, accept func(string) bool, visit func(string) error) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := entry.Name()
		if name == "CVS" || strings.HasPrefix(name, ".") || !accept(name) {
			continue
		}
		mode, err := sourceMode(dir, entry)
		if err != nil {
			return err
		}
		if mode.IsDir() {
			if err := visit(name); err != nil {
				return err
			}
		}
	}
	return nil
}

func visitRecipes(ctx context.Context, dir, category, pn string, visit func(sourceFile) error) error {
	path := filepath.Join(dir, pn)
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		stem, ok := strings.CutSuffix(entry.Name(), ".ebuild")
		if !ok || !strings.HasPrefix(stem, pn+"-") {
			continue
		}
		name, version, parseErr := atom.SplitPF(stem)
		if parseErr != nil || name != pn || version == "" {
			continue
		}
		mode, err := sourceMode(path, entry)
		if err != nil {
			return err
		}
		if mode.IsRegular() {
			if err := visit(sourceFile{filepath.Join(path, entry.Name()), category, pn, version}); err != nil {
				return err
			}
		}
	}
	return nil
}

// A dangling link supplies no file. Surface other lookup failures so an
// unreadable tree cannot replace the active index with a partial snapshot.
func sourceMode(dir string, entry fs.DirEntry) (fs.FileMode, error) {
	if entry.Type()&fs.ModeSymlink == 0 {
		return entry.Type(), nil
	}
	info, err := os.Stat(filepath.Join(dir, entry.Name()))
	if os.IsNotExist(err) {
		return fs.ModeIrregular, nil
	}
	if err != nil {
		return 0, err
	}
	return info.Mode(), nil
}
