package walker

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/atom"
	"github.com/airencracken/gentooling"
)

type sourceFile struct {
	path, category, pn, version string
}

// PMS 4.1–3. Read exactly three levels, following links at each level.
// A recursive walk either misses linked directories or has to detect
// cycles and avoid unrelated trees such as files/ inside a package.
func walkSources(ctx context.Context, repo string, dirs []string, visit func(sourceFile) error) error {
	categories, err := gentooling.ReadRepositoryCategories(dirs...)
	if err != nil {
		return err
	}
	return visitDirectories(ctx, repo, categories.Contains, func(category string) error {
		dir := filepath.Join(repo, category)
		return visitDirectories(ctx, dir, func(name string) bool {
			return categories.AllowsPackage(category, name)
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
