package merge

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/airencracken/arise/internal/contents"
	"github.com/airencracken/arise/internal/diagnostic"
	"github.com/airencracken/arise/internal/metadata"
	"github.com/airencracken/arise/internal/vdb"
)

// Exclusions name exact VDB directories replaced by this transaction.
func CheckCollisions(destDir, vdbRoot string, replacedVDBPaths []string) ([]string, error) {
	return checkCollisions(destDir, vdbRoot, replacedVDBPaths, "", nil)
}

func checkCollisions(destDir, vdbRoot string, replacedVDBPaths []string, root string, aliases directoryAliases) ([]string, error) {
	exclude := make(map[string]bool, len(replacedVDBPaths))
	for _, path := range replacedVDBPaths {
		exclude[filepath.Clean(path)] = true
	}

	dirs := make(map[string]bool)
	destFiles, err := scanDestFiles(destDir, root, aliases, dirs)
	if err != nil {
		return nil, fmt.Errorf("collision: could not scan %s for file conflicts: %w", destDir, err)
	}

	destFiles, err = aliases.collisionPaths(destFiles, dirs)
	if err != nil {
		return nil, err
	}
	// A shared directory may accept files from another package. Replacing
	// the directory itself with a file or link would destroy that ownership.
	shared := make(map[string]bool, len(dirs))
	for rel := range dirs {
		shared[filepath.Join("/", aliases.target(rel))] = true
	}
	vdbOwners, err := readVDBOwners(vdbRoot, ownershipFilter(root, destFiles), shared)
	if err != nil {
		return nil, fmt.Errorf("collision: could not read installed package database: %w", err)
	}

	var collisions []string

	for _, df := range destFiles {
		for _, ownerPkg := range vdbOwners[df] {
			if exclude[filepath.Clean(ownerPkg)] {
				continue
			}
			collisions = append(collisions, fmt.Sprintf(
				"file %s already owned by package %s", df, pkgDirToCP(vdbRoot, ownerPkg),
			))
		}
	}

	crossCols := detectCrossCollisions(destFiles, vdbOwners)
	collisions = append(collisions, crossCols...)

	return collisions, nil
}

func DetectFileCollision(targetPath, vdbRoot, owner string) (string, bool) {
	vdbOwners, err := buildVDBOwners(vdbRoot)
	if err != nil {
		return fmt.Sprintf("could not inspect file ownership: %v", err), true
	}
	for _, owningPkg := range vdbOwners[filepath.Clean(targetPath)] {
		if filepath.Clean(owningPkg) != filepath.Join(vdbRoot, filepath.FromSlash(owner)) {
			return fmt.Sprintf("file %s already owned by package %s", targetPath, pkgDirToCP(vdbRoot, owningPkg)), true
		}
	}
	return "", false
}

func gatherDestFiles(destDir string) ([]string, error) {
	return scanDestFiles(destDir, "", nil, nil)
}

func scanDestFiles(destDir, root string, aliases directoryAliases, dirs map[string]bool) ([]string, error) {
	var files []string
	err := filepath.WalkDir(destDir, func(srcPath string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(destDir, srcPath)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		if err := validateImageType(rel, d.Type()); err != nil {
			return err
		}
		if dirs != nil && d.IsDir() {
			dirs[rel] = true
		}
		if aliases != nil {
			if err := aliases.inspect(root, rel, d.IsDir()); err != nil {
				return err
			}
		}
		files = append(files, filepath.Join("/", rel))
		return nil
	})
	return files, err
}

// Reject special files before any target is touched. Opening a staged
// FIFO as a regular file can block the transaction indefinitely.
func validateImageType(path string, mode os.FileMode) error {
	if mode.IsRegular() || mode.IsDir() || mode&os.ModeSymlink != 0 {
		return nil
	}
	return fmt.Errorf("unsupported image entry %q (%s)", path, mode.Type())
}

func buildVDBOwners(vdbRoot string) (map[string][]string, error) {
	return readVDBOwners(vdbRoot, nil, nil)
}

// Always parse the entire database so a broken record still blocks mutation.
// Collision preflight only retains owners that can affect the image.
func readVDBOwners(vdbRoot string, filter func(string) string, shared map[string]bool) (map[string][]string, error) {
	owners := make(map[string][]string)
	err := walkVDBOwners(vdbRoot, func(pkg string, e contentsEntry) {
		if e.Type == "dir" && shared == nil {
			return
		}
		path := filepath.Clean(e.Path)
		if filter != nil {
			path = filter(path)
			if path == "" || e.Type == "dir" && shared[path] {
				return
			}
		}
		owners[path] = append(owners[path], pkg)
	})
	if err != nil {
		return nil, err
	}
	return owners, nil
}

func walkVDBOwners(vdbRoot string, visit func(string, contentsEntry)) error {
	return walkVDBPackages(vdbRoot, func(pkgDir string) error {
		contentsPath := filepath.Join(pkgDir, "CONTENTS")
		data, err := readInstalledFile(contentsPath)
		if err != nil {
			return fmt.Errorf("read ownership %s: %w", contentsPath, err)
		}
		err = contents.Walk(string(data), func(e contentsEntry) { visit(pkgDir, e) })
		if err != nil {
			return fmt.Errorf("parse ownership %s: %w", contentsPath, err)
		}
		return nil
	})
}

func walkVDBPackages(vdbRoot string, visit func(string) error) error {
	categories, err := os.ReadDir(vdbRoot)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}

	for _, catEntry := range categories {
		if !catEntry.IsDir() {
			continue
		}
		catPath := filepath.Join(vdbRoot, catEntry.Name())
		pkgs, err := os.ReadDir(catPath)
		if err != nil {
			return fmt.Errorf("read category %s: %w", catPath, err)
		}
		for _, pkgEntry := range pkgs {
			if !pkgEntry.IsDir() {
				continue
			}
			pkgDir := filepath.Join(catPath, pkgEntry.Name())
			// Skipping an unknown owner or consumer would make an
			// incomplete ownership or linkage scan authorize removals.
			if err := vdb.RequireKnownEAPI(pkgDir); err != nil {
				return err
			}
			if err := visit(pkgDir); err != nil {
				return err
			}
		}
	}
	return nil
}

func detectCrossCollisions(destFiles []string, vdbOwners map[string][]string) []string {
	counts := make(map[string]int)
	for _, f := range destFiles {
		if _, ok := vdbOwners[f]; ok {
			continue
		}
		counts[f]++
	}

	var collisions []string
	for f, count := range counts {
		if count > 1 {
			collisions = append(collisions, fmt.Sprintf(
				"file %s would be installed by multiple packages", f,
			))
		}
	}
	return collisions
}

func pkgDirToCP(vdbRoot, pkgDir string) string {
	rel, err := filepath.Rel(vdbRoot, pkgDir)
	if err == nil {
		category, pkg, _, parseErr := metadata.ParseCPV(filepath.ToSlash(rel))
		if parseErr == nil {
			return category + "/" + pkg
		}
	}

	// Keep malformed or non-relative paths diagnosable. Valid VDB CPVs always
	// take the parser path above, including revisions and hyphenated package
	// names that cannot be split correctly at the final hyphen.
	dirname := filepath.Dir(pkgDir)
	base := filepath.Base(pkgDir)
	category := filepath.Base(dirname)
	if category == "." || category == string(filepath.Separator) {
		return strings.ReplaceAll(rel, string(os.PathSeparator), "/")
	}
	return category + "/" + base
}

// ownershipConflict is returned before merging a conflicting image. The live
// target checks can also find locally created files with no VDB owner.
type ownershipConflict struct {
	reason  string
	details []string
}

func (e *ownershipConflict) Error() string { return e.reason + ": " + strings.Join(e.details, "; ") }

func (e *ownershipConflict) UserDiagnostic() diagnostic.Message {
	return diagnostic.Message{
		Summary:   "Conflicting paths prevent this package from merging.",
		Details:   e.details,
		NextSteps: []string{"Use 'arise installed --owner PATH' for the listed paths. If another package owns a path, check whether the packages can coexist. For a local file, inspect its contents before deciding how to preserve it."},
	}
}
